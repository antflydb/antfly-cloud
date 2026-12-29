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

	"github.com/antflydb/antfly-cloud/go/pkg/sdk/oapi"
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

func parseSourceInstanceIDs(org, instance string) (uuid.UUID, uuid.UUID, error) {
	orgID, err := uuid.Parse(org)
	if err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("source operations require organization and instance UUIDs")
	}
	instanceID, err := uuid.Parse(instance)
	if err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("source operations require organization and instance UUIDs")
	}
	return orgID, instanceID, nil
}

func parseSourceID(id string) (uuid.UUID, error) {
	result, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("source connection ID must be a UUID")
	}
	return result, nil
}

func parseSourceIDs(org, instance, id string) (uuid.UUID, uuid.UUID, uuid.UUID, error) {
	orgID, instanceID, err := parseSourceInstanceIDs(org, instance)
	if err != nil {
		return uuid.Nil, uuid.Nil, uuid.Nil, err
	}
	sourceID, err := parseSourceID(id)
	return orgID, instanceID, sourceID, err
}

type sourceHTTPClient struct {
	httpClient *http.Client
	token      TokenSource
}

func (s sourceHTTPClient) Do(req *http.Request) (*http.Response, error) {
	if err := authorizeRequest(req, s.token, true); err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	client := *s.httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client.Do(req)
}

// Decode into SDK types rather than generated models to retain provider-specific
// fields and accept responses independently of their declared Content-Type.
func decodeSource[T any](resp *http.Response, err error) (T, error) {
	var result T
	err = readSourceResponse(resp, err, &result)
	return result, err
}

func readSourceResponse(resp *http.Response, err error, out any) error {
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

type sourceList[T any] struct {
	Data []T `json:"data"`
}

func (c *Client) SourceConnections(ctx context.Context, org, instance, provider string) ([]SourceConnection, error) {
	orgID, instanceID, err := parseSourceInstanceIDs(org, instance)
	if err != nil {
		return nil, err
	}
	var params *oapi.ListSourceConnectionsParams
	if provider != "" {
		params = &oapi.ListSourceConnectionsParams{Provider: provider}
	}
	result, err := decodeSource[sourceList[SourceConnection]](c.source.ListSourceConnections(ctx, orgID, instanceID, params))
	return result.Data, err
}

// ResolveSourceConnection loads the connection's source selection for a writable table.
func (c *Client) ResolveSourceConnection(ctx context.Context, org, instance, id, table string) (SourceConnection, error) {
	orgID, instanceID, authID, err := parseSourceIDs(org, instance, id)
	if err != nil {
		return SourceConnection{}, err
	}
	return decodeSource[SourceConnection](c.source.ResolveSourceConnection(ctx, orgID, instanceID, authID, &oapi.ResolveSourceConnectionParams{TargetTable: table}))
}

// CreateGCSWorkloadConnection registers a scoped keyless connection.
func (c *Client) CreateGCSWorkloadConnection(ctx context.Context, org, instance, name, bucket, prefix string) (SourceConnection, error) {
	orgID, instanceID, err := parseSourceInstanceIDs(org, instance)
	if err != nil {
		return SourceConnection{}, err
	}
	body, err := json.Marshal(map[string]any{
		"provider": "gcs", "display_name": name, "enabled": true,
		"secret": `{"type":"workload_identity"}`,
		"config": map[string]any{"bucket": bucket, "prefix": prefix, "access_mode": "read_only"},
	})
	if err != nil {
		return SourceConnection{}, err
	}
	// The OpenAPI contract lists connections here but does not define their creation.
	path := "organizations/" + orgID.String() + "/cloud/instances/" + instanceID.String() + "/provider-auths"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.source.Server+path, bytes.NewReader(body))
	if err != nil {
		return SourceConnection{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	return decodeSource[SourceConnection](c.source.Client.Do(req))
}

func validInstallationProvider(provider string) bool {
	switch provider {
	case "google_workspace", "slack", "discord", "microsoft_365":
		return true
	default:
		return false
	}
}

// StartSourceInstallation starts the default installation for a provider.
// New Slack grants default to live. Reconnect preserves the existing strategy.
func (c *Client) StartSourceInstallation(ctx context.Context, org, instance, provider, reconnect string, services []string) (SourceInstallation, error) {
	return c.StartSourceInstallationWithStrategy(ctx, org, instance, provider, reconnect, services, "")
}

// StartSourceInstallationWithStrategy selects "live" or "indexed" for Slack.
// For other providers strategy must be empty.
func (c *Client) StartSourceInstallationWithStrategy(ctx context.Context, org, instance, provider, reconnect string, services []string, strategy string) (SourceInstallation, error) {
	orgID, instanceID, err := parseSourceInstanceIDs(org, instance)
	if err != nil {
		return SourceInstallation{}, err
	}
	if !validInstallationProvider(provider) {
		return SourceInstallation{}, fmt.Errorf("unsupported source provider")
	}
	if reconnect != "" {
		if _, err := parseSourceID(reconnect); err != nil {
			return SourceInstallation{}, err
		}
	}
	var params *oapi.StartSourceInstallationParams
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
			params = &oapi.StartSourceInstallationParams{Strategy: oapi.StartSourceInstallationParamsStrategy(strategy)}
		}
	} else if strategy != "" {
		return SourceInstallation{}, fmt.Errorf("installation strategy is only supported for Slack")
	}
	body, err := json.Marshal(struct {
		Services []string `json:"services,omitempty"`
		AuthID   string   `json:"auth_id,omitempty"`
	}{Services: services, AuthID: reconnect})
	if err != nil {
		return SourceInstallation{}, err
	}
	return decodeSource[SourceInstallation](c.source.StartSourceInstallationWithBody(ctx, orgID, instanceID, oapi.StartSourceInstallationParamsProvider(provider), params, "application/json", bytes.NewReader(body)))
}

func (c *Client) SourceInstallationStatus(ctx context.Context, org, instance, provider, flow string) (SourceInstallationStatus, error) {
	orgID, instanceID, err := parseSourceInstanceIDs(org, instance)
	if err != nil {
		return SourceInstallationStatus{}, err
	}
	if len(flow) != 64 || strings.ContainsAny(flow, "/\\?#") {
		return SourceInstallationStatus{}, fmt.Errorf("invalid installation flow")
	}
	if provider == "." || provider == ".." || strings.ContainsAny(provider, "/\\") {
		return SourceInstallationStatus{}, fmt.Errorf("invalid installation provider")
	}
	return decodeSource[SourceInstallationStatus](c.source.GetSourceInstallationStatus(ctx, orgID, instanceID, oapi.GetSourceInstallationStatusParamsProvider(provider), flow))
}

func (c *Client) SourceResources(ctx context.Context, org, instance, id, resource, parent, cursor string) (SourceResourcePage, error) {
	orgID, instanceID, authID, err := parseSourceIDs(org, instance, id)
	if err != nil {
		return SourceResourcePage{}, err
	}
	return decodeSource[SourceResourcePage](c.source.ListSourceResources(ctx, orgID, instanceID, authID, &oapi.ListSourceResourcesParams{
		Resource: resource, ParentId: parent, Cursor: cursor,
	}))
}

func (c *Client) PreviewSource(ctx context.Context, org, instance, id string, config map[string]any) (SourcePreview, error) {
	orgID, instanceID, authID, err := parseSourceIDs(org, instance, id)
	if err != nil {
		return SourcePreview{}, err
	}
	// The generated selection model lacks some provider-specific keys.
	body, err := json.Marshal(config)
	if err != nil {
		return SourcePreview{}, err
	}
	return decodeSource[SourcePreview](c.source.PreviewConnectedSourceWithBody(ctx, orgID, instanceID, authID, "application/json", bytes.NewReader(body)))
}

type GCSSourceSelection struct {
	Prefix         string `json:"prefix,omitempty"`
	PageProvenance bool   `json:"page_provenance,omitempty"`
	TargetTable    string `json:"target_table,omitempty"`
}

// PreviewGCSSource checks access and samples one object through the GCS importer.
func (c *Client) PreviewGCSSource(ctx context.Context, org, instance, id string, config GCSSourceSelection) (SourcePreview, error) {
	orgID, instanceID, authID, err := parseSourceIDs(org, instance, id)
	if err != nil {
		return SourcePreview{}, err
	}
	return decodeSource[SourcePreview](c.source.PreviewGCSSource(ctx, orgID, instanceID, authID, oapi.PreviewGCSSourceJSONRequestBody{
		Prefix: config.Prefix, PageProvenance: config.PageProvenance, TargetTable: config.TargetTable,
	}))
}

func (c *Client) CreateSource(ctx context.Context, org, instance string, input CreateSourceRequest) (SourceJob, error) {
	orgID, instanceID, err := parseSourceInstanceIDs(org, instance)
	if err != nil {
		return SourceJob{}, err
	}
	input.Mode = "source"
	// Use the SDK request type to retain the entire source_config map.
	body, err := json.Marshal(input)
	if err != nil {
		return SourceJob{}, err
	}
	return decodeSource[SourceJob](c.source.CreateConnectedSourceWithBody(ctx, orgID, instanceID, "application/json", bytes.NewReader(body)))
}

func (c *Client) SourceJobs(ctx context.Context, org, instance string) ([]SourceJob, error) {
	orgID, instanceID, err := parseSourceInstanceIDs(org, instance)
	if err != nil {
		return nil, err
	}
	result, err := decodeSource[sourceList[SourceJob]](c.source.ListConnectedSourceJobs(ctx, orgID, instanceID))
	if err != nil {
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
	orgID, instanceID, jobID, err := parseSourceIDs(org, instance, id)
	if err != nil {
		return err
	}
	resp, err := c.source.SyncConnectedSource(ctx, orgID, instanceID, jobID)
	return readSourceResponse(resp, err, nil)
}

// PauseSource pauses the hosted schedule of a connected source.
func (c *Client) PauseSource(ctx context.Context, orgID, instanceID, id string) (map[string]any, error) {
	return c.sourceJobAction(ctx, orgID, instanceID, id, c.source.PauseImportJob)
}

// ResumeSource resumes the hosted schedule of a connected source.
func (c *Client) ResumeSource(ctx context.Context, orgID, instanceID, id string) (map[string]any, error) {
	return c.sourceJobAction(ctx, orgID, instanceID, id, c.source.ResumeImportJob)
}

func (c *Client) sourceJobAction(ctx context.Context, org, instance, id string, action func(context.Context, oapi.OrgId, oapi.InstanceId, oapi.JobId, ...oapi.RequestEditorFn) (*http.Response, error)) (map[string]any, error) {
	orgID, instanceID, jobID, err := parseSourceIDs(org, instance, id)
	if err != nil {
		return nil, err
	}
	return decodeSource[map[string]any](action(ctx, orgID, instanceID, jobID))
}

func (c *Client) ValidateSourceConnection(ctx context.Context, org, instance, id string) (SourceConnection, error) {
	orgID, instanceID, authID, err := parseSourceIDs(org, instance, id)
	if err != nil {
		return SourceConnection{}, err
	}
	return decodeSource[SourceConnection](c.source.ValidateSourceConnection(ctx, orgID, instanceID, authID))
}

func (c *Client) RenameSourceConnection(ctx context.Context, org, instance, id, displayName string) (SourceConnection, error) {
	orgID, instanceID, authID, err := parseSourceIDs(org, instance, id)
	if err != nil {
		return SourceConnection{}, err
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" || utf8.RuneCountInString(displayName) > 200 || strings.ContainsFunc(displayName, unicode.IsControl) {
		return SourceConnection{}, fmt.Errorf("display name must contain 1 to 200 characters and no control characters")
	}
	return decodeSource[SourceConnection](c.source.RenameSourceConnection(ctx, orgID, instanceID, authID, oapi.RenameSourceConnectionJSONRequestBody{DisplayName: displayName}))
}

// ValidateSourceInstallationURL allows only the Antfly management API bootstrap.
// Provider consent URLs are issued after browser sign-in, never opened directly by the CLI.
func (c *Client) ValidateSourceInstallationURL(raw, provider, flow string) error {
	if _, err := hex.DecodeString(flow); err != nil || len(flow) != 64 {
		return fmt.Errorf("invalid installation flow")
	}
	if !validInstallationProvider(provider) {
		return fmt.Errorf("invalid installation provider")
	}
	target, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid installation URL")
	}
	base, err := url.Parse(c.source.Server)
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
