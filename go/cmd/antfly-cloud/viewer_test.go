package main

import (
	"reflect"
	"strings"
	"testing"
	"time"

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

func TestViewerManifestPreservesMode(t *testing.T) {
	m, err := commands.DecodeManifest(strings.NewReader(`{"version":1,"sources":[{"key":"engineering","connection":"workspace","table":"knowledge","config":{"resource":"drive","folder_id":"folder"},"publication":"text","permission_ttl_seconds":900,"permissions":{"mode":"provider","public":false,"readers":[]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if p := m.Sources[0].Permissions; p == nil || p.Mode != "provider" {
		t.Fatalf("lost provider permissions: %+v", p)
	}
}
