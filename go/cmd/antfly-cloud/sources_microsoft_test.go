package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMicrosoftSourceFlow(t *testing.T) {
	const org = "9a17e518-6274-4f79-8dff-80eb53e6d86c"
	const instance = "3bf7206e-c22c-47df-8126-366d4f53752d"
	const auth = "1631a891-318b-4ebd-82f2-9360cb419365"
	const job = "74751713-c795-4403-9cdd-357625ed800c"
	const user = "7b092f06-5621-4ea0-89dd-4e1674d12cf3"
	const link = "https://contoso.sharepoint.com/sites/research/Documents"
	const canonical = link + "/Reports"
	base := "/api/v1/organizations/" + org + "/cloud/instances/" + instance
	for _, scenario := range []struct {
		name, command, service, wantError string
		creates, runs                     int
	}{
		{name: "SharePoint add", command: "add", service: "sharepoint", creates: 1, runs: 1},
		{name: "SharePoint preview", command: "preview", service: "sharepoint"},
		{name: "OneDrive add", command: "add", service: "onedrive", creates: 1, runs: 1},
		{name: "library required", command: "add", service: "sharepoint", wantError: "choose a library"},
		{name: "incomplete selection", command: "add", service: "sharepoint", wantError: "complete drive and folder"},
		{name: "missing selection", command: "preview", service: "sharepoint", wantError: "did not return a Microsoft source selection"},
		{name: "uncertain save", command: "add", service: "sharepoint", wantError: "sources list", creates: 1},
		{name: "uncertain run", command: "add", service: "sharepoint", wantError: "sources run", creates: 1, runs: 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var output bytes.Buffer
			var previews, creates, runs int
			var runKey string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Header.Get("Authorization") != "Bearer management" {
					t.Error("missing authentication")
				}
				var result any
				switch r.URL.Path {
				case "/api/v1/organizations":
					result = map[string]any{"data": []any{map[string]any{"id": org, "slug": "antfly"}}}
				case "/api/v1/organizations/" + org + "/cloud/instances":
					result = map[string]any{"data": []any{map[string]any{"id": instance, "slug": "test"}}}
				case "/api/v1/users/me":
					result = map[string]any{"id": user}
				case base + "/provider-auths":
					if r.URL.Query().Get("provider") != "microsoft_365" {
						t.Error("Microsoft preview must use the member-scoped connection list")
						w.WriteHeader(http.StatusForbidden)
						return
					}
					result = map[string]any{"data": []any{map[string]any{"id": auth, "provider": "microsoft_365", "enabled": true, "status": "active"}}}
				case base + "/provider-auths/" + auth + "/source-selection":
					if r.URL.Query().Get("target_table") != "knowledge" {
						t.Error("destination was not sent to selection")
					}
					result = map[string]any{"id": auth, "provider": "microsoft_365", "enabled": true, "status": "active", "config": map[string]any{}}
				case base + "/provider-auths/" + auth + "/preview-source":
					previews++
					var input map[string]any
					if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
						t.Error(err)
					}
					want := map[string]any{"service": scenario.service, "publication": "text"}
					if scenario.service == "sharepoint" {
						want["source_url"] = link
					}
					if r.Method != http.MethodPost || !reflect.DeepEqual(input, want) {
						t.Errorf("preview request = %s %v, want POST %v", r.Method, input, want)
					}
					config := map[string]any{"resource": "drive", "drive_id": "drive", "folder_item_id": "folder", "publication": "text"}
					if scenario.service == "sharepoint" {
						config["site_id"] = "site"
						config["source_url"] = canonical
					}
					selection := map[string]any{"name": "Reports", "config": config}
					response := map[string]any{"data": []any{map[string]any{"path": "Plan.txt", "uri": canonical + "/Plan.txt", "text": "Sample text"}}, "selection": selection}
					switch scenario.name {
					case "library required":
						selection["config"] = map[string]any{"site_id": "site"}
						selection["needs_library"] = true
						selection["libraries"] = []any{map[string]any{"id": "drive", "name": "Documents", "webUrl": canonical}}
						response["data"] = []any{}
					case "incomplete selection":
						delete(config, "folder_item_id")
					case "missing selection":
						delete(response, "selection")
					}
					result = response
				case base + "/import-jobs":
					creates++
					if r.Method != http.MethodPost || r.Header.Get("Idempotency-Key") != "" {
						t.Error("source creation must issue a single unkeyed POST")
					}
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					config := map[string]any{
						"resource": "drive", "drive_id": "drive", "folder_item_id": "folder", "publication": "text",
						"permission_ttl_seconds": float64(3600), "permissions": map[string]any{"public": false, "readers": []any{"user:" + user}},
					}
					if scenario.service == "sharepoint" {
						config["site_id"] = "site"
						config["source_url"] = canonical
					}
					want := map[string]any{
						"name": "Reports", "target_table": "knowledge", "provider_auth_id": auth, "mode": "source",
						"run_policy": "scheduled", "schedule_interval_seconds": float64(3600), "source_config": config,
					}
					if !reflect.DeepEqual(body, want) {
						t.Errorf("create request = %v, want %v", body, want)
					}
					if scenario.name == "uncertain save" {
						w.WriteHeader(http.StatusServiceUnavailable)
						break
					}
					w.WriteHeader(http.StatusCreated)
					result = map[string]any{"id": job}
				case base + "/sources/v1/capabilities":
					result = map[string]any{"per_source_runs": true}
				case base + "/sources/v1/sources/" + job:
					result = map[string]any{"id": job, "name": "Reports"}
				case base + "/sources/v1/sources/" + job + "/runs":
					runs++
					key := r.Header.Get("Idempotency-Key")
					if r.Method != http.MethodPost || key == "" || (runKey != "" && key != runKey) {
						t.Error("expected a keyed POST and the same key on retry")
					}
					runKey = key
					if scenario.name == "uncertain run" && runs == 1 {
						w.WriteHeader(http.StatusServiceUnavailable)
						result = map[string]any{"version": 1, "code": "run_queue_unavailable"}
						break
					}
					w.WriteHeader(http.StatusAccepted)
					result = map[string]any{"id": "run", "source_id": job, "state": "pending"}
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					http.NotFound(w, r)
					return
				}
				_ = json.NewEncoder(w).Encode(result)
			}))
			defer server.Close()
			client, err := NewClient(server.URL+"/api/v1", "management", server.Client())
			if err != nil {
				t.Fatal(err)
			}
			factory := func(bool) (*appState, error) {
				return &appState{cfg: Config{APIURL: server.URL + "/api/v1", Org: org, Instance: instance, Token: "management"}, client: client, out: Output{W: &output}, timeout: time.Second}, nil
			}
			execute := func(args ...string) error {
				command := newSourcesCommand(factory)
				command.SetArgs(args)
				command.SetOut(&output)
				command.SetErr(&output)
				return command.ExecuteContext(t.Context())
			}
			args := []string{scenario.command, "--connection", auth, "--resource", scenario.service}
			if scenario.command == "add" {
				args = append(args, "--name", "Reports", "--table", "knowledge")
			}
			if scenario.service == "sharepoint" {
				args = append(args, "--select", link)
			}
			err = execute(args...)
			if scenario.wantError == "" && err != nil || scenario.wantError != "" && (err == nil || !strings.Contains(err.Error(), scenario.wantError)) {
				t.Fatalf("command error = %v, want %q", err, scenario.wantError)
			}
			if previews != 1 || creates != scenario.creates || runs != scenario.runs {
				t.Fatalf("requests = %d previews, %d creates, %d runs", previews, creates, runs)
			}
			switch scenario.name {
			case "SharePoint preview":
				if !strings.Contains(output.String(), "Sample text") {
					t.Fatal("preview did not print sample")
				}
			case "library required":
				if !strings.Contains(output.String(), canonical) {
					t.Fatal("library choice did not include the browser URL")
				}
			case "uncertain run":
				if !strings.Contains(err.Error(), job) || !strings.Contains(err.Error(), runKey) {
					t.Fatalf("retry missing saved source or key: %v", err)
				}
				if err := execute("run", job, "--idempotency-key", runKey); err != nil || creates != 1 || runs != 2 {
					t.Fatalf("run retry = %v, %d creates, %d runs", err, creates, runs)
				}
			}
		})
	}
}
