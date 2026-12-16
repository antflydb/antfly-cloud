package main

import (
	"bytes"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/antflydb/antfly/go/pkg/sources/management"
	"github.com/antflydb/antfly/go/pkg/sources/management/commands"
)

func TestViewerPermissions(t *testing.T) {
	for _, provider := range []string{"google_workspace", "microsoft_365"} {
		cfg := map[string]any{"resource": "drive"}
		if err := setViewerPermissions(cfg, provider, false, time.Hour); err != nil || cfg["publication"] != "text" || !reflect.DeepEqual(cfg["permissions"], map[string]any{"mode": "provider", "public": false, "readers": []string{}}) {
			t.Fatalf("%v %v", cfg, err)
		}
		if setViewerPermissions(cfg, provider, true, time.Hour) == nil {
			t.Fatal("public")
		}
		if setViewerPermissions(map[string]any{"resource": "gmail"}, provider, false, time.Hour) == nil {
			t.Fatal("mail")
		}
	}
}

func TestViewerManifestRequiresRankedSearchBeforeAnyWrite(t *testing.T) {
	const mixed = manifestTestYAML + `  - key: delegated
    connection: company-google
    table: knowledge
    config: {resource: drive, folder_id: folder}
    publication: text
    permission_ttl_seconds: 900
    permissions: {mode: provider, public: false, readers: []}
`
	f := newManifestTestFixture(t)
	for _, action := range []string{"plan", "apply"} {
		_, err := f.execute(true, mixed, action, "--file", "-")
		if errorExitCode(err) != 6 || managementTestErrorJSON(t, err)["code"] != "unsupported" || len(f.writes) != 0 {
			t.Fatalf("%s: err=%v writes=%v", action, err, f.writes)
		}
	}
	f.federatedSearch = true
	if _, err := f.execute(true, mixed, "apply", "--file", "-"); err != nil {
		t.Fatal(err)
	}
	if len(f.writes) != 2 || f.writes[1].source.Permissions.Mode != "provider" {
		t.Fatalf("expected provider permissions on second write: %v", f.writes)
	}
}

func TestViewerManifestInheritedPermissions(t *testing.T) {
	const mixed = manifestTestYAML + `    permissions: {public: false, readers: ['user:bob']}
  - key: delegated
    connection: company-google
    table: knowledge
    config: {resource: drive, folder_id: changed}
`
	id := manifestTestExpectedID("delegated")
	for _, tc := range []struct {
		name      string
		federated bool
		override  string
		wantMode  string
	}{
		{"unsupported", false, "", "provider"},
		{"supported", true, "", "provider"},
		{"replace with static", false, "    permissions: {public: false, readers: ['user:alice']}\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newManifestTestFixture(t)
			f.federatedSearch = tc.federated
			f.sources[id] = management.Source{
				Id: id, Name: "delegated", Table: "knowledge", Connection: manifestTestConnection,
				Config:      map[string]any{"resource": "drive", "folder_id": "original"},
				Publication: "text", Permissions: management.Permissions{Mode: "provider"},
			}
			for _, action := range []string{"plan", "apply"} {
				_, err := f.execute(true, mixed+tc.override, action, "--file", "-")
				if !tc.federated && tc.override == "" {
					if errorExitCode(err) != 6 || managementTestErrorJSON(t, err)["code"] != "unsupported" || len(f.writes) != 0 {
						t.Fatalf("%s: err=%v writes=%v", action, err, f.writes)
					}
					continue
				}
				if err != nil {
					t.Fatalf("%s: %v", action, err)
				}
				if action == "apply" {
					got := f.sources[id]
					if got.Config["folder_id"] != "changed" || got.Permissions.Mode != tc.wantMode {
						t.Fatalf("unexpected update: %+v", got)
					}
					if tc.override != "" && (got.Permissions.Public || !reflect.DeepEqual(got.Permissions.Readers, []string{"user:alice"})) {
						t.Fatalf("wrong static audience: %+v", got.Permissions)
					}
				}
			}
		})
	}
}

func TestViewerAddWithoutRankedSearch(t *testing.T) {
	var output bytes.Buffer
	base := strings.TrimSuffix(managementTestBase, "/sources/v1")
	factory := managementTestFactory(t, &output, true, time.Second, nil, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case managementTestBase + "/capabilities":
			managementTestJSON(t, w, map[string]bool{"per_source_runs": true})
		case base + "/provider-auths/" + manifestTestConnection + "/preview-source":
			managementTestJSON(t, w, map[string]any{"data": []any{}})
		case "/api/v1/users/me":
			managementTestJSON(t, w, map[string]string{"id": manifestTestUser})
		case base + "/provider-auths":
			managementTestJSON(t, w, map[string]any{"data": []any{manifestTestConnectionEntry(manifestTestConnection, "drive", true)}})
		default:
			if r.Method != http.MethodGet {
				t.Errorf("unexpected write: %s %s", r.Method, r.URL)
			}
			http.NotFound(w, r)
		}
	})
	err := managementTestExecute(factory, &output, "add", "--connection", manifestTestConnection, "--name", "drive", "--table", "docs", "--select", "folder", "--provider-permissions")
	if errorExitCode(err) != 6 || managementTestErrorJSON(t, err)["code"] != "unsupported" {
		t.Fatalf("expected unsupported, got %v", err)
	}
}

func TestViewerManifestPreservesMode(t *testing.T) {
	m, err := commands.DecodeManifest(strings.NewReader(`{"version":1,"sources":[{"key":"engineering","connection":"workspace","table":"knowledge","config":{"resource":"drive","folder_id":"folder"},"publication":"text","permission_ttl_seconds":900,"permissions":{"mode":"provider","public":false,"readers":[]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if p := m.Sources[0].Permissions; p == nil || p.Mode != "provider" {
		t.Fatalf("lost provider permissions: %+v", p)
	}
}
