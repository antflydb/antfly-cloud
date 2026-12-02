package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMicrosoftURLSourceFlow(t *testing.T) {
	const org = "9a17e518-6274-4f79-8dff-80eb53e6d86c"
	const instance = "3bf7206e-c22c-47df-8126-366d4f53752d"
	const auth = "1631a891-318b-4ebd-82f2-9360cb419365"
	const job = "74751713-c795-4403-9cdd-357625ed800c"
	const user = "7b092f06-5621-4ea0-89dd-4e1674d12cf3"
	const link = "https://contoso.sharepoint.com/sites/research/Documents"
	base := "/api/v1/organizations/" + org + "/cloud/instances/" + instance
	for _, scenario := range []string{"add-retry", "preview", "own-onedrive", "site", "site-json", "incomplete", "explicit-key", "disabled", "unmanaged", "changed-selection", "lost-run-response"} {
		t.Run(scenario, func(t *testing.T) {
			var output bytes.Buffer
			var creates, queues, previews, resolves int
			var saved, key string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Header.Get("Authorization") != "Bearer management" {
					t.Error("missing authentication")
				}
				var result any
				switch r.URL.Path {
				case "/api/v1/organizations":
					result = map[string]any{"data": []any{map[string]any{"id": org, "slug": "antfly", "name": "Antfly"}}}
				case "/api/v1/organizations/" + org + "/cloud/instances":
					result = map[string]any{"data": []any{map[string]any{"id": instance, "slug": "test", "name": "Test"}}}
				case "/api/v1/users/me":
					result = map[string]any{"id": user}
				case base + "/import-jobs/capabilities":
					providers := []any{}
					if scenario != "disabled" {
						providers = append(providers, map[string]any{"provider": "microsoft_365", "modes": []string{"source"}})
					}
					result = map[string]any{"data": map[string]any{"default_knowledge_table": "team_knowledge", "providers": providers}}
				case base + "/provider-auths/" + auth + "/source-selection":
					if r.URL.Query().Get("target_table") != "team_knowledge" {
						t.Error("default destination was not used")
					}
					result = map[string]any{"id": auth, "provider": "microsoft_365", "enabled": true, "status": "active", "config": map[string]any{}}
				case base + "/provider-auths/" + auth + "/resolve-microsoft-source":
					resolves++
					if scenario == "unmanaged" {
						http.Error(w, "managed Microsoft connection required", http.StatusForbidden)
						return
					}
					var input map[string]any
					if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
						t.Fatal(err)
					}
					if scenario == "own-onedrive" {
						if input["own_onedrive"] != true || input["url"] != nil {
							t.Error("own OneDrive mode lost")
						}
					} else if input["url"] != link {
						t.Error("URL not passed to resolver")
					}
					folder := "root"
					if scenario == "incomplete" {
						folder = ""
					}
					if scenario == "changed-selection" && resolves > 1 {
						folder = "retargeted"
					}
					result = map[string]any{"name": "Documents", "config": map[string]any{"resource": "drive", "drive_id": "drive", "folder_item_id": folder, "site_id": "site"}, "needs_library": strings.HasPrefix(scenario, "site"), "libraries": []any{map[string]any{"name": "Documents", "webUrl": link}}}
				case base + "/provider-auths/" + auth + "/preview-source":
					previews++
					result = map[string]any{"data": []any{map[string]any{"path": "Plan.txt", "text": "Sample text"}}}
				case base + "/import-jobs":
					creates++
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Fatal(err)
					}
					encoded, _ := json.Marshal(body)
					requestKey := r.Header.Get("Idempotency-Key")
					if scenario == "explicit-key" && requestKey != job {
						t.Error("explicit save key not retained")
					}
					if _, err := uuid.Parse(requestKey); err != nil {
						t.Error("missing valid save key")
					}
					if saved != "" && (key != requestKey || saved != string(encoded)) {
						if scenario != "changed-selection" {
							t.Error("retry changed the save request")
						}
						http.Error(w, "changed request", 409)
						return
					}
					saved, key = string(encoded), requestKey
					config := body["source_config"].(map[string]any)
					permissions := config["permissions"].(map[string]any)
					if body["target_table"] != "team_knowledge" || body["name"] != "Documents" || body["mode"] != "source" || body["schedule_interval_seconds"] != float64(3600) || permissions["public"] != false || permissions["readers"].([]any)[0] != "user:"+user || config["publication"] != "text" || config["drive_id"] != "drive" || config["folder_item_id"] != "root" {
						t.Errorf("unexpected source: %s", encoded)
					}
					result = map[string]any{"id": job}
				case base + "/sources/v1/sources/" + job + "/runs":
					queues++
					if key == "" || r.Header.Get("Idempotency-Key") != key {
						t.Error("initial run receipt not stable")
					}
					if scenario == "lost-run-response" && queues == 1 {
						http.Error(w, "uncertain response", 503)
						return
					}
					result = map[string]any{"id": "run", "state": "queued"}
				default:
					t.Errorf("unexpected request %s", r.URL)
					http.NotFound(w, r)
					return
				}
				json.NewEncoder(w).Encode(result)
			}))
			defer server.Close()
			client, err := NewClient(server.URL+"/api/v1", "management", server.Client())
			if err != nil {
				t.Fatal(err)
			}
			factory := func(bool) (*appState, error) {
				return &appState{cfg: Config{APIURL: server.URL + "/api/v1", Org: org, Instance: instance}, client: client, out: Output{W: &output, JSON: scenario == "site-json"}, timeout: time.Second}, nil
			}
			run := func() error {
				command := newSourcesCommand(factory)
				verb := "add"
				if scenario == "preview" {
					verb = "preview"
				}
				args := []string{verb, "microsoft-365", "--connection", auth, "--audience", "me"}
				if scenario == "own-onedrive" {
					args = append(args, "--my-onedrive")
				} else {
					args = append(args, "--url", link)
				}
				if scenario == "explicit-key" {
					args = append(args, "--save-key", job)
				}
				command.SetArgs(args)
				command.SetOut(&output)
				command.SetErr(&output)
				return command.Execute()
			}
			err = run()
			if strings.HasPrefix(scenario, "site") || scenario == "incomplete" || scenario == "disabled" || scenario == "unmanaged" {
				if err == nil || creates != 0 || queues != 0 || previews != 0 {
					t.Fatalf("unsafe failed setup: err=%v creates=%d queues=%d previews=%d", err, creates, queues, previews)
				}
				return
			}
			if scenario == "lost-run-response" {
				if err == nil || !strings.Contains(err.Error(), job) {
					t.Fatalf("missing saved-source recovery: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if scenario == "preview" {
				if creates != 0 || queues != 0 || previews != 1 {
					t.Fatal("preview wrote a source")
				}
				return
			}
			err = run()
			if scenario == "changed-selection" {
				if err == nil || queues != 1 {
					t.Fatalf("retarget did not fail closed: %v queues=%d", err, queues)
				}
				return
			}
			if err != nil || creates != 2 || queues != 2 {
				t.Fatalf("retry failed: %v creates=%d queues=%d", err, creates, queues)
			}
		})
	}
}

func TestMicrosoftSourceRejectsAmbiguousInputBeforeAuthentication(t *testing.T) {
	for _, args := range [][]string{
		{"--url", "https://contoso.sharepoint.com/sites/research"},
		{"--connection", "id"},
		{"--connection", "id", "--url", "https://contoso.sharepoint.com/sites/research", "--my-onedrive"},
		{"--connection", "id", "--my-onedrive", "--audience", "public"},
		{"--connection", "id", "--my-onedrive", "--save-key", "invalid"},
	} {
		command := newMicrosoftSourceCommand(func(bool) (*appState, error) { t.Fatal("invalid input reached authentication"); return nil, nil }, false)
		command.SetArgs(args)
		if err := command.Execute(); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
