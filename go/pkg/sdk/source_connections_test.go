package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSourceInstallationAndResourceClientContract(t *testing.T) {
	org := "9a17e518-6274-4f79-8dff-80eb53e6d86c"
	instance := "3bf7206e-c22c-47df-8126-366d4f53752d"
	auth := "631cd87b-035c-4e05-ae2e-421eae4c0f96"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer management-token" {
			t.Error("management authentication missing")
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/google_workspace/install"):
			var body struct {
				Services []string `json:"services"`
				AuthID   string   `json:"auth_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if strings.Join(body.Services, ",") != "drive,gmail" || body.AuthID != auth {
				t.Errorf("unexpected request: %+v", body)
			}
			json.NewEncoder(w).Encode(SourceInstallation{AuthorizationURL: "https://accounts.google.com/o/oauth2/v2/auth?state=opaque", FlowID: strings.Repeat("a", 64)})
		case strings.HasSuffix(r.URL.Path, "/resources"):
			if r.URL.Query().Get("resource") != "gmail" {
				t.Error("resource selection missing")
			}
			json.NewEncoder(w).Encode(SourceResourcePage{Data: []SourceResource{{ID: "INBOX", Name: "Inbox", Readable: true}}})
		default:
			http.Error(w, "unexpected path", 404)
		}
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/api/v1", "management-token", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	installation, err := client.StartSourceInstallation(context.Background(), org, instance, "google_workspace", auth, []string{"drive", "gmail"})
	if err != nil || installation.FlowID == "" {
		t.Fatalf("installation: %+v %v", installation, err)
	}
	page, err := client.SourceResources(context.Background(), org, instance, auth, "gmail", "", "")
	if err != nil || len(page.Data) != 1 || !page.Data[0].Readable {
		t.Fatalf("resources: %+v %v", page, err)
	}
	if _, err := client.SourceResources(context.Background(), org, instance, "../token", "gmail", "", ""); err == nil {
		t.Fatal("invalid connection ID accepted")
	}
}

func TestSourceInstallationSlackDefaultsToLive(t *testing.T) {
	const (
		org      = "9a17e518-6274-4f79-8dff-80eb53e6d86c"
		instance = "3bf7206e-c22c-47df-8126-366d4f53752d"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.RequestURI() != "/api/v1/organizations/"+org+"/cloud/instances/"+instance+"/provider-auths/slack/install?strategy=live" {
			t.Errorf("unexpected Slack request: %s %s", r.Method, r.URL.RequestURI())
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if want := map[string]any{"services": []any{"live_search", "files"}}; !reflect.DeepEqual(body, want) {
			t.Errorf("request body = %v, want %v", body, want)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(SourceInstallation{FlowID: strings.Repeat("a", 64)})
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/api/v1", "management", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	installation, err := client.StartSourceInstallation(t.Context(), org, instance, "slack", "", []string{"files"})
	if err != nil || installation.FlowID != strings.Repeat("a", 64) {
		t.Fatalf("installation = %+v, err = %v", installation, err)
	}
	if _, err := client.StartSourceInstallationWithStrategy(t.Context(), org, instance, "slack", "", []string{"files"}, "indexed"); err == nil {
		t.Fatal("a files-only selection must not start a broader history grant")
	}
}

func TestSourceInstallationRejectsUntrustedRedirects(t *testing.T) {
	client, err := NewClient("https://platform.antfly.io/api/v1", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	flow := strings.Repeat("a", 64)
	path := "/api/v1/source-oauth/google_workspace/install/" + flow
	for _, raw := range []string{"https://accounts.google.com/authorize", "https://evil.test" + path, "http://platform.antfly.io" + path, "https://user@platform.antfly.io" + path, "https://platform.antfly.io" + path + "?next=https://evil.test", "https://platform.antfly.io/api/v1/other"} {
		if client.ValidateSourceInstallationURL(raw, "google_workspace", flow) == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if err := client.ValidateSourceInstallationURL("https://platform.antfly.io"+path, "google_workspace", flow); err != nil {
		t.Fatal(err)
	}
}

func TestSourcePreviewPreservesRelationshipMetadata(t *testing.T) {
	config := map[string]any{
		"resource": "calendar", "acquisition_mode": "direct", "attachments": false,
		"permissions": map[string]any{"mode": "provider", "public": false, "readers": []any{}},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/preview-source") {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || !reflect.DeepEqual(got, config) {
			t.Errorf("preview config = %#v, %v; want %#v", got, err, config)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[{"path":"calendar/cal/event/attachments/file","uri":"https://drive.google.com/file/d/file/view","text":"sample","metadata":{"parent_identity":"workspace://parent","attachment_id":"file","related_resources":[{"kind":"drive","id":"file"}],"calendar_invitation":true}}]}`))
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/api/v1", "fixture", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	preview, err := client.PreviewSource(t.Context(), testOrgID, testInstanceID, "631cd87b-035c-4e05-ae2e-421eae4c0f96", config)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Data) != 1 {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	metadata := preview.Data[0].Metadata
	if metadata["parent_identity"] != "workspace://parent" || metadata["attachment_id"] != "file" || metadata["calendar_invitation"] != true {
		t.Fatalf("lost relationship metadata: %+v", metadata)
	}
	links, ok := metadata["related_resources"].([]any)
	if !ok || len(links) != 1 || links[0].(map[string]any)["id"] != "file" {
		t.Fatalf("lost Drive relationship: %+v", metadata)
	}
	encoded, err := json.Marshal(preview)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"parent_identity":"workspace://parent"`) || !strings.Contains(string(encoded), `"related_resources"`) {
		t.Fatalf("JSON output lost metadata: %s", encoded)
	}
}

func TestCreateSourcePreservesProviderConfig(t *testing.T) {
	const auth = "631cd87b-035c-4e05-ae2e-421eae4c0f96"
	const path = "/api/v1/organizations/" + testOrgID + "/cloud/instances/" + testInstanceID + "/import-jobs"
	config := map[string]any{
		"acquisition_mode": "direct",
		"permissions":      map[string]any{"mode": "provider", "public": false, "readers": []any{}},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.RequestURI() != path {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
		want := map[string]any{
			"name": "inbox", "provider_auth_id": auth, "target_table": "docs", "mode": "source",
			"source_config": config, "run_policy": "run_once", "schedule_interval_seconds": float64(0),
		}
		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("create request = %#v, %v; want %#v", got, err, want)
		}
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"id":"job-1","mode":"source","source_config":{"acquisition_mode":"direct","permissions":{"mode":"provider","public":false,"readers":[]}}}`)
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/api/v1", "fixture", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	job, err := client.CreateSource(t.Context(), testOrgID, testInstanceID, CreateSourceRequest{
		Name: "inbox", ProviderAuthID: auth, TargetTable: "docs", Mode: "file", SourceConfig: config, RunPolicy: "run_once",
	})
	if err != nil || job.ID != "job-1" || !reflect.DeepEqual(job.SourceConfig, config) {
		t.Fatalf("created job = %+v, %v", job, err)
	}
}

func TestSourceQueriesPreserveParameterValues(t *testing.T) {
	const auth = "631cd87b-035c-4e05-ae2e-421eae4c0f96"
	const base = "/api/v1/organizations/" + testOrgID + "/cloud/instances/" + testInstanceID + "/provider-auths"
	const value = "docs +%2F&cursor=wrong?view=#"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var want url.Values
		switch r.URL.Path {
		case base:
			want = url.Values{"provider": {value}}
			io.WriteString(w, `{"data":[]}`)
		case base + "/" + auth + "/source-selection":
			want = url.Values{"target_table": {value}}
			io.WriteString(w, `{"display_name":"Workspace"}`)
		case base + "/" + auth + "/resources":
			want = url.Values{"resource": {"drive"}, "parent_id": {""}, "cursor": {value}}
			io.WriteString(w, `{"next_cursor":"cursor-for-page-2","data":[]}`)
		default:
			t.Errorf("unexpected request path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if got := r.URL.Query(); !reflect.DeepEqual(got, want) {
			t.Errorf("query for %s = %#v; want %#v", r.URL.Path, got, want)
		}
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/api/v1/", "fixture", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.SourceConnections(t.Context(), testOrgID, testInstanceID, value); err != nil {
		t.Fatal(err)
	}
	if conn, err := client.ResolveSourceConnection(t.Context(), testOrgID, testInstanceID, auth, value); err != nil || conn.DisplayName != "Workspace" {
		t.Fatalf("resolved connection = %+v, %v", conn, err)
	}
	if page, err := client.SourceResources(t.Context(), testOrgID, testInstanceID, auth, "drive", "", value); err != nil || page.NextCursor != "cursor-for-page-2" {
		t.Fatalf("resource page = %+v, %v", page, err)
	}
}

func TestSourceRequestsRefuseRedirects(t *testing.T) {
	var redirected atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirected" {
			redirected.Store(true)
			io.WriteString(w, `{}`)
			return
		}
		if got := r.UserAgent(); got != UserAgent {
			t.Errorf("user agent = %q, want %q", got, UserAgent)
		}
		w.Header().Set("Location", "/redirected")
		w.WriteHeader(http.StatusTemporaryRedirect)
		io.WriteString(w, "request redirected")
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/api/v1", "fixture", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, listErr := client.SourceConnections(t.Context(), testOrgID, testInstanceID, "")
	_, createErr := client.CreateGCSWorkloadConnection(t.Context(), testOrgID, testInstanceID, "docs", "bucket", "")
	for _, err := range []error{listErr, createErr} {
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTemporaryRedirect || apiErr.Body != "request redirected" {
			t.Errorf("source request error = %v; want 307 APIError with original body", err)
		}
	}
	if redirected.Load() {
		t.Error("source client followed a redirect")
	}
}

func TestSourceResponseBudgetPrecedesDecoding(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		io.WriteString(w, strings.Repeat("x", 8<<20+1))
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "fixture", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.SourceConnections(t.Context(), testOrgID, testInstanceID, "")
	if err == nil || err.Error() != "source response exceeded budget" {
		t.Fatalf("oversized response error = %v", err)
	}
}

func TestSourceHostedScheduleActions(t *testing.T) {
	const (
		org      = "9a17e518-6274-4f79-8dff-80eb53e6d86c"
		instance = "3bf7206e-c22c-47df-8126-366d4f53752d"
		source   = "11111111-1111-4111-8111-111111111111"
		base     = "/api/v1/organizations/" + org + "/cloud/instances/" + instance + "/import-jobs/" + source
	)
	for _, action := range []struct {
		name string
		call func(*Client, context.Context, string, string, string) (map[string]any, error)
	}{
		{"pause", (*Client).PauseSource},
		{"resume", (*Client).ResumeSource},
	} {
		t.Run(action.name, func(t *testing.T) {
			t.Run("post_and_decode", func(t *testing.T) {
				var requests atomic.Int64
				want := map[string]any{
					"id": source, "name": "engineering-docs",
					"paused":   action.name == "pause",
					"schedule": map[string]any{"interval_seconds": float64(300)},
				}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					if r.Method != http.MethodPost || r.URL.RequestURI() != base+"/"+action.name {
						t.Errorf("request = %s %s, want POST %s/%s", r.Method, r.URL.RequestURI(), base, action.name)
					}
					if got := r.Header.Get("Authorization"); got != "Bearer management-token" {
						t.Errorf("Authorization = %q, want Bearer management-token", got)
					}
					w.Header().Set("Content-Type", "application/json")
					if err := json.NewEncoder(w).Encode(want); err != nil {
						t.Error(err)
					}
				}))
				defer server.Close()
				client, err := NewClient(server.URL+"/api/v1", "management-token", server.Client())
				if err != nil {
					t.Fatal(err)
				}
				got, err := action.call(client, context.Background(), org, instance, source)
				if err != nil {
					t.Fatalf("%s: %v", action.name, err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("job = %#v, want %#v", got, want)
				}
				if got := requests.Load(); got != 1 {
					t.Errorf("requests = %d, want 1", got)
				}
			})

			t.Run("invalid_ids_without_request", func(t *testing.T) {
				var requests atomic.Int64
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					http.Error(w, "unexpected request", http.StatusBadRequest)
				}))
				defer server.Close()
				client, err := NewClient(server.URL+"/api/v1", "management-token", server.Client())
				if err != nil {
					t.Fatal(err)
				}
				for _, ids := range []struct {
					org, instance, source string
				}{
					{org, instance, "engineering-docs"},
					{org, instance, "../other?token=secret"},
					{org, instance, ""},
					{"not-an-org-uuid", instance, source},
					{org, "not-an-instance-uuid", source},
				} {
					if _, err := action.call(client, context.Background(), ids.org, ids.instance, ids.source); err == nil {
						t.Errorf("accepted invalid IDs: %+v", ids)
					}
				}
				if got := requests.Load(); got != 0 {
					t.Errorf("invalid IDs made %d requests, want 0", got)
				}
			})

			t.Run("not_found_api_error", func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusNotFound)
					if err := json.NewEncoder(w).Encode(map[string]any{"error": "source not found"}); err != nil {
						t.Error(err)
					}
				}))
				defer server.Close()
				client, err := NewClient(server.URL+"/api/v1", "management-token", server.Client())
				if err != nil {
					t.Fatal(err)
				}
				_, err = action.call(client, context.Background(), org, instance, source)
				var apiErr *APIError
				if !errors.As(err, &apiErr) {
					t.Fatalf("error = %v (%T), want *APIError", err, err)
				}
				if apiErr.StatusCode != http.StatusNotFound {
					t.Errorf("StatusCode = %d, want 404", apiErr.StatusCode)
				}
			})
		})
	}
}

func TestSourceConnectionValidateAndRenameContract(t *testing.T) {
	const (
		org      = "9a17e518-6274-4f79-8dff-80eb53e6d86c"
		instance = "3bf7206e-c22c-47df-8126-366d4f53752d"
		auth     = "631cd87b-035c-4e05-ae2e-421eae4c0f96"
		base     = "/api/v1/organizations/" + org + "/cloud/instances/" + instance + "/provider-auths/" + auth
	)
	for _, tc := range []struct {
		name, method, path, input, displayName string
	}{
		{"validate", http.MethodPost, base + "/validate", "", "company-google"},
		{"rename_trimmed", http.MethodPatch, base, "  eng-google  ", "eng-google"},
		{"rename_200_characters", http.MethodPatch, base, strings.Repeat("界", 200), strings.Repeat("界", 200)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int64
			want := SourceConnection{ID: auth, Provider: "google_workspace", DisplayName: tc.displayName, Status: "needs_reauthorization", Enabled: true}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != tc.method || r.URL.RequestURI() != tc.path {
					t.Errorf("request = %s %s, want %s %s", r.Method, r.URL.RequestURI(), tc.method, tc.path)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer management-token" {
					t.Errorf("Authorization = %q", got)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				if tc.method == http.MethodPost {
					if len(body) != 0 {
						t.Errorf("validate body = %q, want no body", body)
					}
				} else {
					var got map[string]any
					if err := json.Unmarshal(body, &got); err != nil {
						t.Errorf("rename body: %v", err)
					} else if !reflect.DeepEqual(got, map[string]any{"display_name": tc.displayName}) {
						t.Errorf("rename body = %#v", got)
					}
					if got := r.Header.Get("Content-Type"); got != "application/json" {
						t.Errorf("Content-Type = %q", got)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(w).Encode(want); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			client, err := NewClient(server.URL+"/api/v1", "management-token", server.Client())
			if err != nil {
				t.Fatal(err)
			}
			var got SourceConnection
			if tc.method == http.MethodPost {
				got, err = client.ValidateSourceConnection(context.Background(), org, instance, auth)
			} else {
				got, err = client.RenameSourceConnection(context.Background(), org, instance, auth, tc.input)
			}
			if err != nil {
				t.Errorf("connection action: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("summary = %+v, want %+v", got, want)
			}
			if got := requests.Load(); got != 1 {
				t.Errorf("requests = %d, want 1", got)
			}
		})
	}
}

func TestSourceConnectionActionsRejectNonUUIDWithoutRequest(t *testing.T) {
	const org = "9a17e518-6274-4f79-8dff-80eb53e6d86c"
	const instance = "3bf7206e-c22c-47df-8126-366d4f53752d"
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "unexpected request", http.StatusBadRequest)
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/api/v1", "management-token", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "company-google", "../other?token=secret", "not-a-uuid"} {
		t.Run(id, func(t *testing.T) {
			if _, err := client.ValidateSourceConnection(context.Background(), org, instance, id); err == nil {
				t.Error("validate accepted non-UUID connection ID")
			}
			if _, err := client.RenameSourceConnection(context.Background(), org, instance, id, "eng-google"); err == nil {
				t.Error("rename accepted non-UUID connection ID")
			}
		})
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("invalid IDs made %d requests, want 0", got)
	}
}

func TestRenameSourceConnectionRejectsBadNamesWithoutRequest(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "unexpected request", http.StatusBadRequest)
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/api/v1", "management-token", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, value string }{
		{"empty", ""},
		{"whitespace", " \t\n "},
		{"201_ascii", strings.Repeat("a", 201)},
		{"201_unicode", strings.Repeat("界", 201)},
		{"nul", "eng\x00google"},
		{"newline", "eng\ngoogle"},
		{"tab", "eng\tgoogle"},
		{"delete", "eng\x7fgoogle"},
		{"unicode_control", "eng\u0085google"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := client.RenameSourceConnection(context.Background(),
				"9a17e518-6274-4f79-8dff-80eb53e6d86c", "3bf7206e-c22c-47df-8126-366d4f53752d",
				"631cd87b-035c-4e05-ae2e-421eae4c0f96", tc.value)
			if err == nil {
				t.Errorf("accepted bad display name %q", tc.value)
			}
		})
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("bad names made %d requests, want 0", got)
	}
}

func TestSourceInstallationStatusRejectsPathTraversal(t *testing.T) {
	flow := strings.Repeat("a", 64)
	wantPath := "/api/v1/organizations/" + testOrgID + "/cloud/instances/" + testInstanceID + "/provider-auths/slack/install/" + flow
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.RequestURI() != wantPath {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
		io.WriteString(w, `{"status":"pending","provider_auth_id":null}`)
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/api/v1", "fixture", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if status, err := client.SourceInstallationStatus(t.Context(), testOrgID, testInstanceID, "slack", flow); err != nil || status.Status != "pending" {
		t.Fatalf("installation status = %+v, %v", status, err)
	}
	for _, provider := range []string{".", "..", "../slack"} {
		if _, err := client.SourceInstallationStatus(t.Context(), testOrgID, testInstanceID, provider, flow); err == nil {
			t.Errorf("accepted provider %q", provider)
		}
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}
}

func TestMicrosoftInstallationClientUsesManagementBootstrap(t *testing.T) {
	org, instance := "9a17e518-6274-4f79-8dff-80eb53e6d86c", "3bf7206e-c22c-47df-8126-366d4f53752d"
	flow := strings.Repeat("a", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/provider-auths/microsoft_365/install") {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		var body struct {
			Services []string `json:"services"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(body.Services, []string{"onedrive"}) {
			t.Errorf("unexpected scopes: %v", body.Services)
		}
		json.NewEncoder(w).Encode(SourceInstallation{AuthorizationURL: "http://" + r.Host + "/api/v1/source-oauth/microsoft_365/install/" + flow, FlowID: flow})
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/api/v1", "management-token", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.StartSourceInstallation(t.Context(), org, instance, "microsoft_365", "", []string{"onedrive"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.ValidateSourceInstallationURL(result.AuthorizationURL, "microsoft_365", result.FlowID); err != nil {
		t.Fatal(err)
	}
	if err := client.ValidateSourceInstallationURL("https://login.microsoftonline.com/authorize", "microsoft_365", result.FlowID); err == nil {
		t.Fatal("provider URL must not replace the management bootstrap")
	}
}
