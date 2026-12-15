package main

import (
	"reflect"
	"testing"
	"time"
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
