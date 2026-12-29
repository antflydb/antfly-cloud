package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	sdk "github.com/antflydb/antfly-cloud/go/pkg/sdk"
	"github.com/antflydb/antfly/go/pkg/sources/management/commands"
	"github.com/spf13/cobra"
)

type appState struct {
	cfg            Config
	configOverride string
	orgSource      string
	instanceSource string
	client         *Client
	out            Output
	timeout        time.Duration
	// token returns a current bearer token, refreshing the login with the
	// caller's context so cancellation and deadlines apply. Tests that build
	// appState directly may leave it nil.
	token func(context.Context) (string, error)
}

// Attribute overrides by precedence, not by comparing values: the same
// stale slug can be present in several places.
func selectionSource(flagValue, envKey, file string) string {
	if flagValue != "" {
		return ""
	}
	if os.Getenv(envKey) != "" {
		return envKey
	}
	return file
}

func selectionHint(source, flag string) string {
	if source == "" {
		return ""
	}
	return fmt.Sprintf(" (from %q; override with --%s)", source, flag)
}

func newRootCommand(stdout, stderr io.Writer) *cobra.Command {
	var apiURL, org, instance, configFile string
	var jsonOut bool
	var timeout time.Duration

	cmd := &cobra.Command{
		Use:   "antfly-cloud",
		Short: "Command-line tools for Antfly Cloud",
		Long: `antfly-cloud is a command-line and TUI client for Antfly Cloud.

Use it to inspect organizations, hosted Antfly instances, usage, metrics,
provisioning events, connection URLs, and managed runtime policy. The existing
Colony backend server command remains separate and is built as colony cloudaf;
this binary is the customer-facing Antfly Cloud CLI.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	cmd.PersistentFlags().StringVar(&configFile, "config", "", "config file or directory (default: $ANTFLY_CLOUD_CONFIG, then config.yaml or config.json in ./.antfly/cloud/ or ~/.antfly/cloud/)")
	cmd.PersistentFlags().StringVar(&apiURL, "api-url", "", "Antfly Cloud management API URL")
	cmd.PersistentFlags().StringVar(&org, "org", "", "organization ID or slug")
	cmd.PersistentFlags().StringVar(&instance, "instance", "", "cloud instance ID or slug")
	cmd.PersistentFlags().BoolVar(&jsonOut, "json", false, "write JSON output")
	cmd.PersistentFlags().DurationVar(&timeout, "timeout", 15*time.Second, "API request timeout")

	// runCtx is the executing command's context (Ctrl-C and deadlines), so the
	// login refresh performed while loading state can be cancelled.
	runCtx := context.Background()
	cmd.PersistentPreRun = func(c *cobra.Command, _ []string) { runCtx = c.Context() }
	var loadState func(ctx context.Context, requireToken bool) (*appState, error)
	tokenFor := func(ctx context.Context) (string, error) {
		current, err := loadState(ctx, true)
		if err != nil {
			return "", err
		}
		return current.cfg.bearerToken(), nil
	}
	loadState = func(ctx context.Context, requireToken bool) (*appState, error) {
		cfg, file, err := loadConfigWithPath(configFile)
		if err != nil {
			return nil, err
		}
		cfg = applyEnv(cfg)
		if apiURL != "" {
			cfg.APIURL = apiURL
		}
		if org != "" {
			cfg.Org = org
		}
		if instance != "" {
			cfg.Instance = instance
		}
		httpClient := &http.Client{Timeout: timeout}
		if requireToken {
			var refreshed bool
			cfg, refreshed, err = refreshConfigIfNeeded(ctx, cfg, httpClient)
			if err != nil {
				if file != "" {
					return nil, fmt.Errorf("session in %q: %w", file, err)
				}
				return nil, err
			}
			if refreshed {
				if err := saveConfig(configFile, cfg); err != nil {
					return nil, err
				}
			}
		}
		token := cfg.bearerToken()
		if requireToken && token == "" {
			if file != "" {
				return nil, fmt.Errorf("not logged in: no credentials in %q; run `antfly-cloud login` or set ANTFLY_CLOUD_TOKEN", file)
			}
			return nil, fmt.Errorf("not logged in: run `antfly-cloud login` or set ANTFLY_CLOUD_TOKEN")
		}
		client, err := sdk.NewClientWithTokenSource(cfg.APIURL, tokenFor, httpClient)
		if err != nil {
			return nil, err
		}
		configOverride := configFile
		if configOverride == "" {
			configOverride = os.Getenv("ANTFLY_CLOUD_CONFIG")
		}
		return &appState{
			cfg:            cfg,
			configOverride: configOverride,
			orgSource:      selectionSource(org, "ANTFLY_CLOUD_ORG", file),
			instanceSource: selectionSource(instance, "ANTFLY_CLOUD_INSTANCE", file),
			client:         client,
			out:            Output{JSON: jsonOut, W: stdout},
			timeout:        timeout,
			token:          tokenFor,
		}, nil
	}
	stateFor := func(requireToken bool) (*appState, error) { return loadState(runCtx, requireToken) }

	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	addDatabaseCommands(cmd, stateFor)

	cmd.AddCommand(newVersionCommand(func() Output { return Output{JSON: jsonOut, W: stdout} }))
	cmd.AddCommand(newCompletionCommand(cmd))
	cmd.AddCommand(newLoginCommand(stdout, stateFor, &configFile))
	cmd.AddCommand(newLogoutCommand(stdout, &configFile))
	cmd.AddCommand(newWhoamiCommand(stateFor))
	cmd.AddCommand(newOrgsCommand(stateFor, &configFile))
	cmd.AddCommand(newStatusCommand(stateFor))
	cmd.AddCommand(newInstancesCommand(stateFor))
	cmd.AddCommand(newLiteCommand(stateFor))
	cmd.AddCommand(newInstanceCommand(stateFor, &configFile))
	cmd.AddCommand(newAntflyEnvCommand(stateFor))
	cmd.AddCommand(newAntflyContextCommand(stateFor))
	cmd.AddCommand(newUseCommand(stateFor))
	cmd.AddCommand(newAccessCommand(stateFor))
	cmd.AddCommand(newConnectionCommand(stateFor))
	cmd.AddCommand(newSourceConnectionsCommand(stateFor))
	cmd.AddCommand(newSourcesCommand(stateFor))
	cmd.AddCommand(newUsageCommand(stateFor))
	cmd.AddCommand(newTUICommand(stateFor))
	return cmd
}

func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cmd := newRootCommand(os.Stdout, os.Stderr)
	if err := cmd.ExecuteContext(ctx); err != nil {
		jsonOut, _ := cmd.PersistentFlags().GetBool("json")
		writeError(os.Stderr, jsonOut, err)
		return errorExitCode(err)
	}
	return 0
}

// errorExitCode maps shared management and Cloud SDK errors to scriptable exits.
func errorExitCode(err error) int {
	var commandErr *commands.Error
	if errors.As(err, &commandErr) {
		return commandErr.ExitCode()
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		_, exit := apiErrorCategory(apiErr.StatusCode)
		return exit
	}
	return 1
}

// apiErrorCategory maps a Cloud SDK HTTP status to its stable error code and exit code.
func apiErrorCategory(status int) (code string, exit int) {
	switch status {
	case http.StatusUnauthorized:
		return "unauthorized", 3
	case http.StatusForbidden:
		return "forbidden", 3
	case http.StatusNotFound:
		return "not_found", 4
	case http.StatusConflict, http.StatusPreconditionFailed:
		return "conflict", 5
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "invalid", 2
	case http.StatusNotImplemented:
		return commands.CodeUnsupported, 6
	default:
		return "request_failed", 1
	}
}

// writeError preserves human errors or emits a single-line JSON error envelope.
func writeError(w io.Writer, jsonOut bool, err error) {
	if !jsonOut {
		fmt.Fprintln(w, "Error:", err)
		return
	}
	detail := struct {
		Code       string `json:"code,omitempty"`
		Status     int    `json:"status,omitempty"`
		ServerCode string `json:"server_code,omitempty"`
		Message    string `json:"message,omitempty"`
		// SourceID identifies a source saved before a later operation failed.
		SourceID string `json:"source_id,omitempty"`
		// IdempotencyKey lets a script retry a submission whose outcome is unknown.
		IdempotencyKey string `json:"idempotency_key,omitempty"`
	}{Code: "error", Message: err.Error()}
	var sourceErr interface{ SourceID() string }
	if errors.As(err, &sourceErr) {
		detail.SourceID = sourceErr.SourceID()
	}
	var commandErr *commands.Error
	var apiErr *APIError
	switch {
	case errors.As(err, &commandErr):
		detail.Code = commandErr.Code
		detail.Status = commandErr.HTTPStatus
		detail.ServerCode = commandErr.ServerCode
		detail.IdempotencyKey = commandErr.IdempotencyKey
	case errors.As(err, &apiErr):
		detail.Code, _ = apiErrorCategory(apiErr.StatusCode)
		detail.Status = apiErr.StatusCode
	}
	_ = json.NewEncoder(w).Encode(struct {
		Error any `json:"error"`
	}{Error: detail})
}

func resolveOrg(ctx context.Context, st *appState) (Organization, error) {
	orgs, err := st.client.Organizations(ctx)
	if err != nil {
		return Organization{}, err
	}
	if st.cfg.Org != "" {
		for _, o := range orgs {
			if o.ID == st.cfg.Org || o.Slug == st.cfg.Org {
				return o, nil
			}
		}
		return Organization{}, fmt.Errorf("organization %q not found%s; run `antfly-cloud orgs`", st.cfg.Org, selectionHint(st.orgSource, "org"))
	}
	if len(orgs) == 1 {
		return orgs[0], nil
	}
	if len(orgs) == 0 {
		return Organization{}, errors.New("no organizations found for this token")
	}
	return Organization{}, errors.New("multiple organizations found; run `antfly-cloud orgs use <org-id-or-slug>` or pass --org")
}

func resolveInstance(ctx context.Context, st *appState, orgID, ref string) (CloudInstance, error) {
	instances, err := st.client.Instances(ctx, orgID)
	if err != nil {
		return CloudInstance{}, err
	}
	return matchInstance(instances, orgID, ref, "")
}

func resolveActiveInstance(ctx context.Context, st *appState, orgID, ref string) (CloudInstance, error) {
	instances, err := st.client.Instances(ctx, orgID)
	if err != nil {
		return CloudInstance{}, err
	}
	if ref != "" {
		return matchInstance(instances, orgID, ref, "")
	}
	if st.cfg.Instance != "" {
		return matchInstance(instances, orgID, st.cfg.Instance, st.instanceSource)
	}
	if len(instances) == 1 {
		return instances[0], nil
	}
	if len(instances) == 0 {
		return CloudInstance{}, errors.New("no cloud instances found")
	}
	return CloudInstance{}, errors.New("multiple cloud instances found; run `antfly-cloud instance use <instance-id-or-slug>` or pass --instance")
}

func matchInstance(instances []CloudInstance, orgID, ref, source string) (CloudInstance, error) {
	for _, inst := range instances {
		if inst.ID == ref || inst.Slug == ref {
			return inst, nil
		}
	}
	return CloudInstance{}, fmt.Errorf("instance %q not found in org %s%s", ref, orgID, selectionHint(source, "instance"))
}
