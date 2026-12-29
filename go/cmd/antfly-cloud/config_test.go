package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigLoadSaveAndEnvPrecedence(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANTFLY_CLOUD_CONFIG", "")
	t.Chdir(work)
	cfg := Config{APIURL: "https://api.example/v1", Token: "file-token", Org: "file-org", Instance: "file-instance"}
	if err := saveConfig("", cfg); err != nil {
		t.Fatal(err)
	}
	path, err := configPath("")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != defaultConfigFile {
		t.Fatalf("unexpected path: %s", path)
	}
	if path != filepath.Join(home, configDirName, defaultConfigFile) {
		t.Fatalf("unexpected default path: %s", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("config perms = %v, want 0600", got)
	}
	loaded, err := loadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Token != "file-token" || loaded.Org != "file-org" || loaded.Instance != "file-instance" || loaded.APIURL != "https://api.example/v1" {
		t.Fatalf("loaded %#v", loaded)
	}

	t.Setenv("ANTFLY_CLOUD_TOKEN", "env-token")
	t.Setenv("ANTFLY_CLOUD_ORG", "env-org")
	t.Setenv("ANTFLY_CLOUD_INSTANCE", "env-instance")
	t.Setenv("ANTFLY_CLOUD_API_URL", "https://env.example/v1")
	saved, _, err := readConfig("")
	if err != nil || saved != cfg {
		t.Fatalf("saved config = %#v, %v", saved, err)
	}
	loaded, err = applyEnv(saved)
	if err != nil || loaded.Token != "env-token" || loaded.Org != "env-org" || loaded.Instance != "env-instance" || loaded.APIURL != "https://env.example/v1" {
		t.Fatalf("env loaded %#v, %v", loaded, err)
	}
}

func TestConfigDiscoveryPrefersLocalDirectory(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANTFLY_CLOUD_CONFIG", "")
	t.Chdir(work)

	if err := saveConfig(filepath.Join(home, configDirName), Config{APIURL: "https://home.example/api/v1", Token: "home"}); err != nil {
		t.Fatal(err)
	}
	localDir := filepath.Join(work, configDirName)
	if err := saveConfig(localDir, Config{APIURL: "https://local.example/api/v1", Token: "local"}); err != nil {
		t.Fatal(err)
	}

	loaded, err := loadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Token != "local" || loaded.APIURL != "https://local.example/api/v1" {
		t.Fatalf("loaded %#v", loaded)
	}
	path, err := configPath("")
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(localDir, defaultConfigFile) {
		t.Fatalf("configPath = %s, want local config", path)
	}
}

func TestConfigSaveJSONWhenPathUsesJSONExtension(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	expiresAt := time.Now().Add(time.Hour).Truncate(time.Second)
	if err := saveConfig(path, Config{
		APIURL: "https://json.example/api/v1",
		Auth: AuthConfig{
			Type:         authTypeOIDC,
			IDToken:      "json-token",
			RefreshToken: "json-refresh",
			ExpiresAt:    expiresAt,
		},
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 || data[0] != '{' {
		t.Fatalf("expected JSON config, got %q", string(data))
	}
	loaded, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Auth.IDToken != "json-token" || loaded.Auth.RefreshToken != "json-refresh" || !loaded.Auth.ExpiresAt.Equal(expiresAt) || loaded.APIURL != "https://json.example/api/v1" {
		t.Fatalf("loaded %#v", loaded)
	}
}

func TestConfigDiscoveryAndOrigin(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANTFLY_CLOUD_CONFIG", "")
	t.Chdir(work)

	global := filepath.Join(home, configDirName, defaultConfigFile)
	local := filepath.Join(work, configDirName, "config.json")
	overrideDir := t.TempDir()
	override := filepath.Join(overrideDir, "config.json")
	for _, file := range []string{global, local, override} {
		if err := saveConfig(file, Config{Token: file}); err != nil {
			t.Fatal(err)
		}
	}
	assertRead := func(override, wantPath string) {
		t.Helper()
		cfg, gotPath, err := readConfig(override)
		if err != nil || gotPath != wantPath || cfg.Token != wantPath || cfg.APIURL != defaultAPIURL {
			t.Fatalf("readConfig(%q) = %#v, %q, %v; want config from %q", override, cfg, gotPath, err, wantPath)
		}
	}

	assertRead("", local)
	t.Setenv("ANTFLY_CLOUD_CONFIG", overrideDir)
	assertRead("", override)
	assertRead(global, global)
	assertRead(filepath.Join(work, "missing.yaml"), "")

	saved, path, err := readConfig(overrideDir)
	if err != nil {
		t.Fatal(err)
	}
	saved.Org = "chosen"
	if err := saveConfig(path, saved); err != nil {
		t.Fatal(err)
	}
	got, used, err := readConfig(overrideDir)
	if err != nil || used != override || got.Org != "chosen" {
		t.Fatalf("read after origin write = %#v, %q, %v", got, used, err)
	}
}

func TestConfigInvalidPreferredFileDoesNotFallBack(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANTFLY_CLOUD_CONFIG", "")
	t.Chdir(work)

	local := filepath.Join(work, configDirName)
	if err := saveConfig(filepath.Join(local, "config.json"), Config{Token: "fallback"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(local, defaultConfigFile)
	if err := os.WriteFile(path, []byte("auth: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readConfig(""); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("invalid preferred file error = %v; want error for %s", err, path)
	}
}

func TestConfigYAMLExpiry(t *testing.T) {
	const stamp = "2030-04-17T19:25:58.123456789-04:00"
	want, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, value string }{
		{"plain", stamp},
		{"quoted", `"` + stamp + `"`},
		{"invalid", `"not-a-timestamp"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings")
			if err := os.WriteFile(path, []byte("auth:\n  expires_at: "+tc.value+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, used, err := readConfig(path)
			if tc.name == "invalid" {
				if err == nil {
					t.Fatal("accepted an invalid expiry timestamp")
				}
				return
			}
			if err != nil || used != path || !cfg.Auth.ExpiresAt.Equal(want) {
				t.Fatalf("expiry = %s; origin = %q; error = %v", cfg.Auth.ExpiresAt, used, err)
			}
		})
	}
}

func TestConfigNestedAuthEnvDoesNotReuseSavedRefreshToken(t *testing.T) {
	for _, key := range []string{
		"ANTFLY_CLOUD_TOKEN",
		"ANTFLY_CLOUD_AUTH_TYPE",
		"ANTFLY_CLOUD_AUTH_CLIENT_ID",
		"ANTFLY_CLOUD_AUTH_TOKEN",
		"ANTFLY_CLOUD_AUTH_REFRESH_TOKEN",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("ANTFLY_CLOUD_AUTH_ISSUER", "https://env.example")
	t.Setenv("ANTFLY_CLOUD_AUTH_ID_TOKEN", "env-id")
	t.Setenv("ANTFLY_CLOUD_AUTH_EXPIRES_AT", "2030-04-17T19:25:58Z")
	path := filepath.Join(t.TempDir(), "config.json")
	want := Config{APIURL: defaultAPIURL, Org: "saved-org", Auth: AuthConfig{
		Type: authTypeOIDC, Issuer: "https://saved.example", IDToken: "saved-id", RefreshToken: "saved-refresh",
	}}
	if err := saveConfig(path, want); err != nil {
		t.Fatal(err)
	}
	saved, err := loadConfig(path)
	if err != nil || saved != want {
		t.Fatalf("saved config = %#v, %v; want unchanged login", saved, err)
	}
	effective, err := applyEnv(saved)
	if err != nil || effective.bearerToken() != "env-id" || effective.Auth.Issuer != "https://env.example" ||
		effective.Auth.ExpiresAt.Format(time.RFC3339) != "2030-04-17T19:25:58Z" || effective.canRefresh() {
		t.Fatalf("effective config = %#v, %v; want env login without saved refresh token", effective, err)
	}
	t.Setenv("ANTFLY_CLOUD_AUTH_REFRESH_TOKEN", "env-refresh")
	effective, err = applyEnv(saved)
	if err != nil || !effective.canRefresh() || effective.Auth.RefreshToken != "env-refresh" {
		t.Fatalf("effective config = %#v, %v; want env refresh token", effective, err)
	}

	t.Setenv("ANTFLY_CLOUD_AUTH_EXPIRES_AT", "not-a-timestamp")
	if _, err := applyEnv(saved); err == nil {
		t.Fatal("accepted an invalid env expiry timestamp")
	}
	t.Setenv("ANTFLY_CLOUD_TOKEN", "static-env")
	effective, err = applyEnv(saved)
	if err != nil || effective.bearerToken() != "static-env" || !effective.Auth.IsZero() {
		t.Fatalf("effective config = %#v, %v; want static env login", effective, err)
	}

	t.Setenv("ANTFLY_CLOUD_ORG", "env-org")
	if err := removeConfigToken(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), `"auth"`) || strings.Contains(string(data), `"token"`) ||
		!strings.Contains(string(data), `"saved-org"`) {
		t.Fatalf("saved config after logout = %s, %v; want saved org and no credentials", data, err)
	}
}

func TestConfigBearerTokenPrecedence(t *testing.T) {
	if got := (Config{Token: "stored-token", Auth: AuthConfig{Type: authTypeOIDC, IDToken: "oidc"}}).bearerToken(); got != "stored-token" {
		t.Fatalf("bearerToken = %q, want stored-token", got)
	}
	if got := (Config{Auth: AuthConfig{Type: authTypeOIDC, IDToken: "oidc"}}).bearerToken(); got != "oidc" {
		t.Fatalf("bearerToken = %q, want oidc", got)
	}
	if got := (Config{Auth: AuthConfig{Type: authTypePAT, Token: "pat"}}).bearerToken(); got != "pat" {
		t.Fatalf("bearerToken = %q, want pat", got)
	}
}
