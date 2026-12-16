package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

const (
	defaultAPIURL       = "https://platform.antfly.io/api/v1"
	defaultOIDCClientID = "cloudaf-cli"
	configDirName       = ".antfly/cloud"
	defaultConfigFile   = "config.yaml"
	authTypeOIDC        = "oidc"
	authTypePAT         = "pat"
)

type AuthConfig struct {
	Type         string    `json:"type,omitempty" yaml:"type,omitempty"`
	Issuer       string    `json:"issuer,omitempty" yaml:"issuer,omitempty"`
	ClientID     string    `json:"client_id,omitempty" yaml:"client_id,omitempty"`
	IDToken      string    `json:"id_token,omitempty" yaml:"id_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty" yaml:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
	Token        string    `json:"token,omitempty" yaml:"token,omitempty"`
}

func (cfg AuthConfig) IsZero() bool {
	return cfg.Type == "" &&
		cfg.Issuer == "" &&
		cfg.ClientID == "" &&
		cfg.IDToken == "" &&
		cfg.RefreshToken == "" &&
		cfg.ExpiresAt.IsZero() &&
		cfg.Token == ""
}

type Config struct {
	APIURL   string     `json:"api_url" yaml:"api_url"`
	Token    string     `json:"token,omitempty" yaml:"token,omitempty"`
	Org      string     `json:"org,omitempty" yaml:"org,omitempty"`
	Instance string     `json:"instance,omitempty" yaml:"instance,omitempty"`
	Auth     AuthConfig `json:"auth,omitzero" yaml:"auth,omitempty"`
}

func defaultConfig() Config { return Config{APIURL: defaultAPIURL} }

func (c Config) bearerToken() string {
	if c.Token != "" {
		return c.Token
	}
	switch c.Auth.Type {
	case authTypeOIDC:
		return c.Auth.IDToken
	case authTypePAT:
		return c.Auth.Token
	default:
		return ""
	}
}

func isCloudAFManagementToken(token string) bool {
	return strings.HasPrefix(strings.TrimSpace(token), "antfly_cloud_")
}

func configPath(override string) (string, error) {
	return configPathForWrite(override)
}

func loadConfig(pathOverride string) (Config, error) {
	cfg, _, err := readConfig(pathOverride)
	return cfg, err
}

// readConfig returns the saved settings and the path they came from. Keep
// runtime overrides separate so settings and credential updates don't save them.
func readConfig(pathOverride string) (Config, string, error) {
	cfg := defaultConfig()
	candidates, err := configReadCandidates(pathOverride)
	if err != nil {
		return cfg, "", err
	}
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return cfg, "", err
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".json":
			err = json.Unmarshal(data, &cfg)
		case "", ".yaml", ".yml":
			err = yaml.Unmarshal(data, &cfg)
		default:
			err = fmt.Errorf("unsupported config extension %q", filepath.Ext(path))
		}
		if err != nil {
			return cfg, path, fmt.Errorf("read %s: %w", path, err)
		}
		if cfg.APIURL == "" {
			cfg.APIURL = defaultAPIURL
		}
		return cfg, path, nil
	}
	return cfg, "", nil
}

func configReadCandidates(pathOverride string) ([]string, error) {
	if pathOverride != "" {
		return explicitConfigCandidates(pathOverride), nil
	}
	if env := os.Getenv("ANTFLY_CLOUD_CONFIG"); env != "" {
		return explicitConfigCandidates(env), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	candidates := []string{}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, configFilesInDir(filepath.Join(cwd, configDirName))...)
	}
	candidates = append(candidates, configFilesInDir(filepath.Join(home, configDirName))...)
	return candidates, nil
}

func explicitConfigCandidates(path string) []string {
	if isConfigDirPath(path) {
		return configFilesInDir(path)
	}
	return []string{path}
}

func configFilesInDir(dir string) []string {
	return []string{
		filepath.Join(dir, "config.yaml"),
		filepath.Join(dir, "config.json"),
	}
}

func configPathForWrite(pathOverride string) (string, error) {
	if pathOverride != "" {
		return explicitConfigPathForWrite(pathOverride), nil
	}
	if env := os.Getenv("ANTFLY_CLOUD_CONFIG"); env != "" {
		return explicitConfigPathForWrite(env), nil
	}
	candidates, err := configReadCandidates("")
	if err != nil {
		return "", err
	}
	for _, path := range candidates {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, configDirName, defaultConfigFile), nil
}

func explicitConfigPathForWrite(path string) string {
	if isConfigDirPath(path) {
		return filepath.Join(path, defaultConfigFile)
	}
	return path
}

func isConfigDirPath(path string) bool {
	if info, err := os.Stat(path); err == nil {
		return info.IsDir()
	}
	base := filepath.Base(filepath.Clean(path))
	return base == configDirName || filepath.Ext(base) == ""
}

func saveConfig(pathOverride string, cfg Config) error {
	path, err := configPath(pathOverride)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var b []byte
	var marshalErr error
	if strings.EqualFold(filepath.Ext(path), ".json") {
		b, marshalErr = json.MarshalIndent(cfg, "", "  ")
		if marshalErr == nil {
			b = append(b, '\n')
		}
	} else {
		b, marshalErr = yaml.Marshal(cfg)
	}
	if marshalErr != nil {
		return marshalErr
	}
	return os.WriteFile(path, b, 0o600)
}

func removeConfigToken(pathOverride string) error {
	cfg, err := loadConfig(pathOverride)
	if err != nil {
		return err
	}
	cfg.Token = ""
	cfg.Auth = AuthConfig{}
	return saveConfig(pathOverride, cfg)
}

func applyEnv(cfg Config) (Config, error) {
	if v := os.Getenv("ANTFLY_CLOUD_API_URL"); v != "" {
		cfg.APIURL = v
	}
	if v := os.Getenv("ANTFLY_CLOUD_ORG"); v != "" {
		cfg.Org = v
	}
	if v := os.Getenv("ANTFLY_CLOUD_INSTANCE"); v != "" {
		cfg.Instance = v
	}
	if v := os.Getenv("ANTFLY_CLOUD_TOKEN"); v != "" {
		cfg.Token = v
		cfg.Auth = AuthConfig{}
		return cfg, nil
	}

	// Apply legacy nested auth overrides for this invocation only.
	auth := cfg.Auth
	for _, override := range [...]struct {
		key string
		dst *string
	}{
		{"ANTFLY_CLOUD_AUTH_TYPE", &auth.Type},
		{"ANTFLY_CLOUD_AUTH_ISSUER", &auth.Issuer},
		{"ANTFLY_CLOUD_AUTH_CLIENT_ID", &auth.ClientID},
		{"ANTFLY_CLOUD_AUTH_ID_TOKEN", &auth.IDToken},
		{"ANTFLY_CLOUD_AUTH_REFRESH_TOKEN", &auth.RefreshToken},
		{"ANTFLY_CLOUD_AUTH_TOKEN", &auth.Token},
	} {
		if value := os.Getenv(override.key); value != "" {
			*override.dst = value
		}
	}
	const expiresAtEnv = "ANTFLY_CLOUD_AUTH_EXPIRES_AT"
	if value := os.Getenv(expiresAtEnv); value != "" {
		expiresAt, err := time.Parse(time.RFC3339, value)
		if err != nil {
			return cfg, fmt.Errorf("%s: %w", expiresAtEnv, err)
		}
		if !auth.ExpiresAt.Equal(expiresAt) {
			auth.ExpiresAt = expiresAt
		}
	}
	if auth != cfg.Auth && auth.RefreshToken == cfg.Auth.RefreshToken {
		// Never refresh a modified login using the saved refresh credential,
		// which could send that credential to an overridden issuer.
		auth.RefreshToken = ""
	}
	cfg.Auth = auth
	return cfg, nil
}
