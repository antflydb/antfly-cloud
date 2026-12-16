package sdk

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// UserAgent identifies requests made by the Antfly Cloud SDK and CLI.
const UserAgent = "antfly-cloud"

type SourceConnection struct {
	ID          string         `json:"id"`
	Provider    string         `json:"provider"`
	DisplayName string         `json:"display_name"`
	Status      string         `json:"status"`
	Enabled     bool           `json:"enabled"`
	Config      map[string]any `json:"config"`
}
type SourceInstallation struct {
	AuthorizationURL string `json:"authorization_url"`
	FlowID           string `json:"flow_id"`
}
type SourceInstallationStatus struct {
	Status         string `json:"status"`
	ProviderAuthID string `json:"provider_auth_id"`
}
type SourceResource struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ParentID string `json:"parent_id,omitempty"`
	Readable bool   `json:"readable"`
	Folder   bool   `json:"folder,omitempty"`
}
type SourceResourcePage struct {
	Data       []SourceResource `json:"data"`
	NextCursor string           `json:"next_cursor,omitempty"`
}
type SourcePreview struct {
	VerifiedBy  string                    `json:"verified_by,omitempty"`
	Selection   *MicrosoftSourceSelection `json:"selection,omitempty"`
	Diagnostics json.RawMessage           `json:"diagnostics,omitempty"`
	Data        []struct {
		Path     string         `json:"path"`
		URI      string         `json:"uri"`
		Text     string         `json:"text"`
		Metadata map[string]any `json:"metadata,omitempty"`
	} `json:"data"`
}

// MicrosoftSourceSelection contains the canonical configuration returned by preview.
type MicrosoftSourceSelection struct {
	Config       map[string]any `json:"config"`
	Name         string         `json:"name"`
	NeedsLibrary bool           `json:"needs_library,omitempty"`
	Libraries    []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		WebURL string `json:"webUrl"`
	} `json:"libraries,omitempty"`
}
type SourceJob struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Mode         string         `json:"mode"`
	Status       string         `json:"status"`
	SourceConfig map[string]any `json:"source_config"`
}
type CreateSourceRequest struct {
	Name            string         `json:"name"`
	ProviderAuthID  string         `json:"provider_auth_id"`
	TargetTable     string         `json:"target_table"`
	Mode            string         `json:"mode"`
	SourceConfig    map[string]any `json:"source_config"`
	RunPolicy       string         `json:"run_policy"`
	ScheduleSeconds int            `json:"schedule_interval_seconds"`
}

func sourceInstancePath(org, instance string) (string, error) {
	for _, id := range []string{org, instance} {
		if _, err := uuid.Parse(id); err != nil {
			return "", fmt.Errorf("source operations require organization and instance UUIDs")
		}
	}
	return "/organizations/" + url.PathEscape(org) + "/cloud/instances/" + url.PathEscape(instance), nil
}
func sourceID(id string) error {
	_, err := uuid.Parse(id)
	if err != nil {
		return fmt.Errorf("source connection ID must be a UUID")
	}
	return nil
}
func (c *Client) sourceDo(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.sourceBase+path, reader)
	if err != nil {
		return err
	}
	token, err := c.token(ctx)
	if err != nil {
		return err
	}
	if strings.ContainsAny(token, "\r\n") {
		return fmt.Errorf("invalid bearer token")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", UserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := *c.sourceHTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20+1))
	if err != nil {
		return err
	}
	if len(data) > 8<<20 {
		return fmt.Errorf("source response exceeded budget")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return apiError(resp.StatusCode, data)
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}
func (c *Client) SourceConnections(ctx context.Context, org, instance, provider string) ([]SourceConnection, error) {
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return nil, err
	}
	var result struct {
		Data []SourceConnection `json:"data"`
	}
	path := base + "/provider-auths"
	if provider != "" {
		path += "?provider=" + url.QueryEscape(provider)
	}
	err = c.sourceDo(ctx, "GET", path, nil, &result)
	return result.Data, err
}

// ResolveSourceConnection loads the connection's source selection for a writable table.
func (c *Client) ResolveSourceConnection(ctx context.Context, org, instance, id, table string) (SourceConnection, error) {
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return SourceConnection{}, err
	}
	if err := sourceID(id); err != nil {
		return SourceConnection{}, err
	}
	var result SourceConnection
	err = c.sourceDo(ctx, "GET", base+"/provider-auths/"+id+"/source-selection?target_table="+url.QueryEscape(table), nil, &result)
	return result, err
}

// CreateGCSWorkloadConnection registers a scoped keyless connection.
func (c *Client) CreateGCSWorkloadConnection(ctx context.Context, org, instance, name, bucket, prefix string) (SourceConnection, error) {
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return SourceConnection{}, err
	}
	var result SourceConnection
	err = c.sourceDo(ctx, "POST", base+"/provider-auths", map[string]any{
		"provider": "gcs", "display_name": name, "enabled": true,
		"secret": `{"type":"workload_identity"}`,
		"config": map[string]any{"bucket": bucket, "prefix": prefix, "access_mode": "read_only"},
	}, &result)
	return result, err
}

// StartSourceInstallation starts the default installation for a provider.
// New Slack grants default to live. Reconnect preserves the existing strategy.
func (c *Client) StartSourceInstallation(ctx context.Context, org, instance, provider, reconnect string, services []string) (SourceInstallation, error) {
	return c.StartSourceInstallationWithStrategy(ctx, org, instance, provider, reconnect, services, "")
}

// StartSourceInstallationWithStrategy selects "live" or "indexed" for Slack.
// For other providers strategy must be empty.
func (c *Client) StartSourceInstallationWithStrategy(ctx context.Context, org, instance, provider, reconnect string, services []string, strategy string) (SourceInstallation, error) {
	return c.startSourceInstallation(ctx, org, instance, provider, reconnect, services, strategy, false)
}

// StartPersonalSourceInstallation binds a Google or Microsoft grant to the
// signed-in employee. Never retry this as an organization connection.
func (c *Client) StartPersonalSourceInstallation(ctx context.Context, org, instance, provider, reconnect string, services []string) (SourceInstallation, error) {
	if provider != "google_workspace" && provider != "microsoft_365" {
		return SourceInstallation{}, fmt.Errorf("personal ownership requires Google Workspace or Microsoft 365")
	}
	return c.startSourceInstallation(ctx, org, instance, provider, reconnect, services, "", true)
}

func (c *Client) startSourceInstallation(ctx context.Context, org, instance, provider, reconnect string, services []string, strategy string, personal bool) (SourceInstallation, error) {
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return SourceInstallation{}, err
	}
	switch provider {
	case "google_workspace", "slack", "discord", "microsoft_365":
	default:
		return SourceInstallation{}, fmt.Errorf("unsupported source provider")
	}
	if reconnect != "" {
		if err := sourceID(reconnect); err != nil {
			return SourceInstallation{}, err
		}
	}
	path := base + "/provider-auths/" + provider + "/install"
	if personal {
		path += "?ownership=personal"
	}
	if provider == "slack" {
		switch strategy {
		case "", "live":
			if strategy == "" && reconnect == "" {
				strategy = "live"
			}
			if strategy == "" && len(services) == 0 {
				break // Let the server resolve the binding, including legacy history grants.
			}
			if !slices.Contains(services, "live_search") {
				services = append([]string{"live_search"}, services...)
			}
		case "indexed":
			if len(services) != 0 {
				return SourceInstallation{}, fmt.Errorf("indexed Slack requires public and private channel history and files; service selection is only available for live search")
			}
		default:
			return SourceInstallation{}, fmt.Errorf("Slack installation strategy must be live or indexed")
		}
		if strategy != "" {
			path += "?strategy=" + strategy
		}
	} else if strategy != "" {
		return SourceInstallation{}, fmt.Errorf("installation strategy is only supported for Slack")
	}
	body := struct {
		Services []string `json:"services,omitempty"`
		AuthID   string   `json:"auth_id,omitempty"`
	}{Services: services, AuthID: reconnect}
	var result SourceInstallation
	err = c.sourceDo(ctx, http.MethodPost, path, body, &result)
	return result, err
}
func (c *Client) SourceInstallationStatus(ctx context.Context, org, instance, provider, flow string) (SourceInstallationStatus, error) {
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return SourceInstallationStatus{}, err
	}
	if len(flow) != 64 || strings.ContainsAny(flow, "/\\?#") {
		return SourceInstallationStatus{}, fmt.Errorf("invalid installation flow")
	}
	var result SourceInstallationStatus
	err = c.sourceDo(ctx, "GET", base+"/provider-auths/"+url.PathEscape(provider)+"/install/"+flow, nil, &result)
	return result, err
}
func (c *Client) SourceResources(ctx context.Context, org, instance, id, resource, parent, cursor string) (SourceResourcePage, error) {
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return SourceResourcePage{}, err
	}
	if err := sourceID(id); err != nil {
		return SourceResourcePage{}, err
	}
	q := url.Values{"resource": {resource}, "parent_id": {parent}, "cursor": {cursor}}
	var result SourceResourcePage
	err = c.sourceDo(ctx, "GET", base+"/provider-auths/"+id+"/resources?"+q.Encode(), nil, &result)
	return result, err
}
func (c *Client) PreviewSource(ctx context.Context, org, instance, id string, config map[string]any) (SourcePreview, error) {
	return c.previewSource(ctx, org, instance, id, "preview-source", config)
}

type GCSSourceSelection struct {
	Prefix         string `json:"prefix,omitempty"`
	PageProvenance bool   `json:"page_provenance,omitempty"`
	TargetTable    string `json:"target_table,omitempty"`
}

// PreviewGCSSource checks access and samples one object through the GCS importer.
func (c *Client) PreviewGCSSource(ctx context.Context, org, instance, id string, config GCSSourceSelection) (SourcePreview, error) {
	return c.previewSource(ctx, org, instance, id, "preview-gcs-source", config)
}

func (c *Client) previewSource(ctx context.Context, org, instance, id, action string, config any) (SourcePreview, error) {
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return SourcePreview{}, err
	}
	if err := sourceID(id); err != nil {
		return SourcePreview{}, err
	}
	var result SourcePreview
	err = c.sourceDo(ctx, "POST", base+"/provider-auths/"+id+"/"+action, config, &result)
	return result, err
}
func (c *Client) CreateSource(ctx context.Context, org, instance string, input CreateSourceRequest) (SourceJob, error) {
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return SourceJob{}, err
	}
	input.Mode = "source"
	var result SourceJob
	err = c.sourceDo(ctx, "POST", base+"/import-jobs", input, &result)
	return result, err
}
func (c *Client) SourceJobs(ctx context.Context, org, instance string) ([]SourceJob, error) {
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return nil, err
	}
	var result struct {
		Data []SourceJob `json:"data"`
	}
	if err := c.sourceDo(ctx, "GET", base+"/import-jobs", nil, &result); err != nil {
		return nil, err
	}
	jobs := []SourceJob{}
	for _, job := range result.Data {
		if job.Mode == "source" {
			jobs = append(jobs, job)
		}
	}
	return jobs, nil
}
func (c *Client) SyncSource(ctx context.Context, org, instance, id string) error {
	base, err := sourceInstancePath(org, instance)
	if err != nil {
		return err
	}
	if err := sourceID(id); err != nil {
		return err
	}
	return c.sourceDo(ctx, "POST", base+"/import-jobs/"+id+"/run", nil, nil)
}

// PauseSource pauses the hosted schedule of a connected source.
func (c *Client) PauseSource(ctx context.Context, orgID, instanceID, id string) (map[string]any, error) {
	return c.sourceJobAction(ctx, orgID, instanceID, id, "pause")
}

// ResumeSource resumes the hosted schedule of a connected source.
func (c *Client) ResumeSource(ctx context.Context, orgID, instanceID, id string) (map[string]any, error) {
	return c.sourceJobAction(ctx, orgID, instanceID, id, "resume")
}

// sourceJobAction posts an action to a connected source's import job.
func (c *Client) sourceJobAction(ctx context.Context, orgID, instanceID, id, action string) (map[string]any, error) {
	base, err := sourceInstancePath(orgID, instanceID)
	if err != nil {
		return nil, err
	}
	if err := sourceID(id); err != nil {
		return nil, err
	}
	var result map[string]any
	err = c.sourceDo(ctx, "POST", base+"/import-jobs/"+url.PathEscape(id)+"/"+action, nil, &result)
	return result, err
}

// sourceConnectionPath validates the instance and connection IDs and returns
// the connection's provider-auth path.
func sourceConnectionPath(orgID, instanceID, authID string) (string, error) {
	base, err := sourceInstancePath(orgID, instanceID)
	if err != nil {
		return "", err
	}
	if err := sourceID(authID); err != nil {
		return "", err
	}
	return base + "/provider-auths/" + url.PathEscape(authID), nil
}

func (c *Client) ValidateSourceConnection(ctx context.Context, orgID, instanceID, authID string) (SourceConnection, error) {
	path, err := sourceConnectionPath(orgID, instanceID, authID)
	if err != nil {
		return SourceConnection{}, err
	}
	var result SourceConnection
	err = c.sourceDo(ctx, http.MethodPost, path+"/validate", nil, &result)
	return result, err
}

func (c *Client) RenameSourceConnection(ctx context.Context, orgID, instanceID, authID, displayName string) (SourceConnection, error) {
	path, err := sourceConnectionPath(orgID, instanceID, authID)
	if err != nil {
		return SourceConnection{}, err
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" || utf8.RuneCountInString(displayName) > 200 || strings.ContainsFunc(displayName, unicode.IsControl) {
		return SourceConnection{}, fmt.Errorf("display name must contain 1 to 200 characters and no control characters")
	}
	var result SourceConnection
	err = c.sourceDo(ctx, http.MethodPatch, path, map[string]string{"display_name": displayName}, &result)
	return result, err
}

// ValidateSourceInstallationURL allows only the Antfly management API bootstrap.
// Provider consent URLs are issued after browser sign-in, never opened directly by the CLI.
func (c *Client) ValidateSourceInstallationURL(raw, provider, flow string) error {
	if _, err := hex.DecodeString(flow); err != nil || len(flow) != 64 {
		return fmt.Errorf("invalid installation flow")
	}
	if provider != "google_workspace" && provider != "slack" && provider != "discord" && provider != "microsoft_365" {
		return fmt.Errorf("invalid installation provider")
	}
	target, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid installation URL")
	}
	base, err := url.Parse(c.sourceBase)
	if err != nil {
		return err
	}
	local := base.Scheme == "http" && (base.Hostname() == "localhost" || base.Hostname() == "127.0.0.1" || base.Hostname() == "::1")
	expected := strings.TrimRight(base.Path, "/") + "/source-oauth/" + url.PathEscape(provider) + "/install/" + url.PathEscape(flow)
	if (target.Scheme != "https" && !local) || target.Scheme != base.Scheme || target.Host != base.Host || target.User != nil || target.Path != expected || target.RawQuery != "" || target.Fragment != "" {
		return fmt.Errorf("unexpected installation URL; expected Antfly management origin")
	}
	return nil
}
