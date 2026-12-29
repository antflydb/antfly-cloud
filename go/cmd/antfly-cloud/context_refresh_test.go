package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestConnectionContextRefresh(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		status, refreshes, lookups int
	}{
		{"early rejection", 401, 1, 2},
		{"sources retry", 401, 1, 2},
		{"sources explicit", 0, 1, 1},
		{"still rejected", 401, 1, 2},
		{"forbidden", 403, 0, 1},
		{"explicit", 0, 1, 1},
		{"expired explicit", 0, 1, 1},
		{"environment", 401, 1, 1},
		{"static", 401, 0, 1},
		{"static explicit", 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var refreshes, lookups atomic.Int32
			sources := strings.HasPrefix(tc.name, "sources ")
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/token" {
					refreshes.Add(1)
					if r.PostFormValue("refresh_token") != "original" {
						t.Error("unexpected refresh credential")
					}
					w.Write([]byte(`{"id_token":"renewed","refresh_token":"rotated","expires_in":3600}`))
					return
				}
				if r.URL.Path == "/api/v1/organizations" {
					lookups.Add(1)
				}
				if tc.status != 0 && (r.Header.Get("Authorization") != "Bearer renewed" || tc.name == "still rejected") {
					w.WriteHeader(tc.status)
					w.Write([]byte(`{}`))
					return
				}
				switch {
				case strings.HasSuffix(r.URL.Path, "/organizations"):
					w.Write([]byte(`{"data":[{"id":"` + managementTestOrg + `","slug":"acme"}]}`))
				case strings.HasSuffix(r.URL.Path, "/instances"):
					w.Write([]byte(`{"data":[{"id":"` + managementTestInstance + `","slug":"prod"}]}`))
				case strings.HasSuffix(r.URL.Path, "/connection"):
					if sources {
						t.Error("source context requested the database proxy")
					}
					w.Write([]byte(`{"proxy_url":"/cloud/v1/prod"}`))
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			dir := t.TempDir()
			path := filepath.Join(dir, "config.json")
			cfg := Config{APIURL: "https://saved.invalid/api/v1", Auth: AuthConfig{Type: authTypeOIDC, IDToken: "old", RefreshToken: "original", Issuer: srv.URL, ClientID: "cli", ExpiresAt: time.Now().Add(time.Hour)}}
			if tc.name == "expired explicit" {
				cfg.Auth.ExpiresAt = time.Now().Add(-time.Hour)
			}
			if tc.name == "environment" {
				cfg.Auth.RefreshToken = "disk-only"
				cfg.Auth.ExpiresAt = time.Now().Add(-time.Hour)
				t.Setenv("ANTFLY_CLOUD_AUTH_REFRESH_TOKEN", "original")
			}
			if err := saveConfig(path, cfg); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ANTFLY_CLOUD_TOKEN", "")
			if strings.HasPrefix(tc.name, "static") {
				t.Setenv("ANTFLY_CLOUD_TOKEN", "static-token")
			}
			var out bytes.Buffer
			cmd := newRootCommand(&out, &bytes.Buffer{})
			args := []string{"--api-url", srv.URL + "/api/v1", "--config", dir, "--org", "acme", "context", "prod"}
			explicit := strings.HasSuffix(tc.name, "explicit")
			if explicit {
				args = append(args, "--refresh")
			}
			if sources {
				args = append(args, "--sources")
			}
			if !explicit || sources {
				args = append(args, "--json")
			}
			cmd.SetArgs(args)
			err := cmd.Execute()
			if int(refreshes.Load()) != tc.refreshes || int(lookups.Load()) != tc.lookups {
				t.Fatalf("refreshes=%d lookups=%d: %v", refreshes.Load(), lookups.Load(), err)
			}
			saved, used, readErr := readConfig(dir)
			if readErr != nil || used != path || saved.APIURL != cfg.APIURL || saved.Org != "" {
				t.Fatalf("refresh changed config location or overrides: %s %v", used, readErr)
			}
			if tc.name == "environment" {
				if saved.Auth.IDToken != "old" || saved.Auth.RefreshToken != "disk-only" {
					t.Fatal("environment credentials replaced saved login")
				}
			} else if tc.refreshes == 1 && (saved.Auth.IDToken != "renewed" || saved.Auth.RefreshToken != "rotated") {
				t.Fatal("rotated credentials not persisted")
			}
			switch tc.name {
			case "early rejection", "environment", "sources retry", "sources explicit":
				var result antflyContext
				if err != nil || json.Unmarshal(out.Bytes(), &result) != nil || result.Token != "renewed" {
					t.Fatalf("expected fresh context: %v", err)
				}
				if sources && result.URL != sourceManagementEndpoint(srv.URL+"/api/v1", managementTestOrg, managementTestInstance) {
					t.Fatalf("unexpected source endpoint: %s", result.URL)
				}
			case "explicit", "expired explicit":
				if err != nil || strings.Contains(out.String(), "renewed") {
					t.Fatalf("human refresh failed or exposed token: %v", err)
				}
			default:
				if err == nil || out.Len() != 0 {
					t.Fatal("rejected login returned credentials")
				}
			}
		})
	}
}
