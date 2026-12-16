package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	sdk "github.com/antflydb/antfly-cloud/go/pkg/sdk"
	"github.com/antflydb/antfly/go/pkg/sources/management/commands"
	"github.com/spf13/cobra"
)

func newSourceConnectionsCommand(stateFor stateFactory) *cobra.Command {
	command := &cobra.Command{
		Use:   "connections",
		Short: "Manage source connections",
		Long: `Manage source connections: the hosted credentials sources use to read Google
Workspace, Microsoft 365, Slack, Discord, or GCS content. Credentials stay with the hosted
service and are never downloaded by the CLI.

For an Antfly instance's own endpoint URLs, use ` + "`antfly-cloud connection`" + ` instead.`,
	}
	var provider string
	list := &cobra.Command{Use: "list", Short: "List stored source connections", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		st, org, instance, err := sourceCommandInstance(cmd.Context(), stateFor)
		if err != nil {
			return err
		}
		items, err := st.client.SourceConnections(cmd.Context(), org.ID, instance.ID, provider)
		if err != nil {
			return err
		}
		return st.out.Print(items, func() error {
			rows := [][]string{}
			for _, item := range items {
				rows = append(rows, []string{item.ID, item.Provider, item.DisplayName, item.Status})
			}
			table(st.out.W, []string{"ID", "PROVIDER", "NAME", "STATUS"}, rows)
			return nil
		})
	}}
	list.Flags().StringVar(&provider, "provider", "", "provider filter")
	command.AddCommand(list)
	var services []string
	var reconnect string
	var noBrowser, noWait, personal bool
	var name, mode string
	connect := &cobra.Command{Use: "connect <google-workspace|microsoft-365|slack|discord>", Short: "Authorize a source connection in your browser", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if name != "" && noWait {
			return &commands.Error{Code: commands.CodeInvalid, Message: "--name requires waiting for the connection; remove --no-wait"}
		}
		provider := strings.ReplaceAll(args[0], "-", "_")
		if cmd.Flags().Changed("mode") && (provider != "slack" || (mode != "live" && mode != "indexed")) {
			return &commands.Error{Code: commands.CodeInvalid, Message: "--mode must be live or indexed and is only supported for Slack"}
		}
		inferSlack := provider == "slack" && reconnect != "" && mode == ""
		liveSlack := provider == "slack" && mode != "indexed" && !inferSlack
		if inferSlack && name != "" {
			return &commands.Error{Code: commands.CodeInvalid, Message: "use --mode indexed to rename an indexed Slack connection when reconnecting"}
		}
		if mode == "indexed" && cmd.Flags().Changed("services") {
			return &commands.Error{Code: commands.CodeInvalid, Message: "--services is unavailable for indexed Slack, which requires public and private channel history and files"}
		}
		if liveSlack && name != "" {
			return &commands.Error{Code: commands.CodeInvalid, Message: "--name is not supported for personal Slack live connections"}
		}
		requestedServices := services
		if !cmd.Flags().Changed("services") {
			switch provider {
			case "microsoft_365":
				requestedServices = []string{"sharepoint"}
			case "slack":
				requestedServices = nil
			}
		}
		st, org, instance, err := sourceCommandInstance(cmd.Context(), stateFor)
		if err != nil {
			return err
		}
		var result sdk.SourceInstallation
		if personal {
			result, err = st.client.StartPersonalSourceInstallation(cmd.Context(), org.ID, instance.ID, provider, reconnect, requestedServices)
		} else {
			result, err = st.client.StartSourceInstallationWithStrategy(cmd.Context(), org.ID, instance.ID, provider, reconnect, requestedServices, mode)
		}
		if err != nil {
			return err
		}
		if err := st.client.ValidateSourceInstallationURL(result.AuthorizationURL, provider, result.FlowID); err != nil {
			return err
		}
		target, _ := url.Parse(result.AuthorizationURL)

		if noWait {
			return st.out.PrintJSON(result)
		}
		fmt.Fprintf(st.out.W, "Approve %s access in your browser:\n%s\n", args[0], target.String())
		if !noBrowser {
			if err := openBrowser(target.String()); err != nil {
				fmt.Fprintln(st.out.W, "Open the URL above to continue.")
			}
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Minute)
		defer cancel()
		status, err := waitSourceInstallation(ctx, st.client, org.ID, instance.ID, provider, result.FlowID)
		if err != nil {
			return err
		}
		hint := fmt.Sprintf("List content with: antfly-cloud connections resources %s --resource SERVICE", status.ProviderAuthID)
		switch {
		case inferSlack:
			hint = "Reconnected with the existing access mode. Live search uses grepaf; indexed jobs keep their existing schedules."
		case liveSlack:
			setup := sourceFollowUpCommand(st, org.ID, instance.ID, "use", instance.ID, "--sources", "--profile", "my-search")
			hint = "Configure live search with: " + setup + "\nThen run: grepaf --profile my-search sources --json"
		case provider == "microsoft_365":
			hint = fmt.Sprintf("Preview content with: antfly-cloud sources preview --connection %s --resource SERVICE", status.ProviderAuthID)
		}
		if name != "" {
			connection, err := st.client.RenameSourceConnection(cmd.Context(), org.ID, instance.ID, status.ProviderAuthID, name)
			if err != nil {
				return fmt.Errorf("connected %s but could not name it: %w", status.ProviderAuthID, err)
			}
			return st.out.Print(connection, func() error {
				fmt.Fprintf(st.out.W, "Connected: %s (%s)\n%s\n", connection.DisplayName, connection.ID, hint)
				return nil
			})
		}
		return st.out.Print(status, func() error {
			fmt.Fprintf(st.out.W, "Connected: %s\n%s\n", status.ProviderAuthID, hint)
			return nil
		})
	}}
	connect.Flags().StringSliceVar(&services, "services", []string{"drive"}, "Google: drive,gmail,calendar; Microsoft: sharepoint (default),onedrive; Slack live only: private_channels,files,assistant")
	connect.Flags().StringVar(&mode, "mode", "", "Slack installation mode: live (default) or indexed (requires server opt-in)")
	connect.Flags().BoolVar(&personal, "personal", false, "Connect your own Google Workspace or Microsoft 365 account")
	connect.Flags().StringVar(&reconnect, "reconnect", "", "existing connection ID to upgrade or reconnect")
	connect.Flags().BoolVar(&noBrowser, "no-browser", false, "print the authorization URL instead of opening a browser")
	connect.Flags().BoolVar(&noWait, "no-wait", false, "return the URL and flow ID without waiting")
	connect.Flags().StringVar(&name, "name", "", "display name for the new connection (usable in source manifests)")
	command.AddCommand(connect, newConnectionValidateCommand(stateFor), newConnectionRenameCommand(stateFor))
	var gcsBucket, gcsPrefix, gcsName string
	gcs := &cobra.Command{Use: "gcs", Short: "Register a scoped keyless GCS connection", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		st, org, instance, err := sourceCommandInstance(cmd.Context(), stateFor)
		if err != nil {
			return err
		}
		connection, err := st.client.CreateGCSWorkloadConnection(cmd.Context(), org.ID, instance.ID, gcsName, gcsBucket, strings.TrimSuffix(gcsPrefix, "/"))
		if err != nil {
			return err
		}
		return st.out.Print(connection, func() error {
			fmt.Fprintf(st.out.W, "Registered GCS connection %s. Ask your Cloud operator to bind its import identity, then run antfly-cloud sources preview --connection %s\n", connection.ID, connection.ID)
			return nil
		})
	}}
	gcs.Flags().StringVar(&gcsBucket, "bucket", "", "GCS bucket")
	gcs.Flags().StringVar(&gcsPrefix, "prefix", "", "Allowed object prefix")
	gcs.Flags().StringVar(&gcsName, "name", "", "Connection display name")
	_ = gcs.MarkFlagRequired("bucket")
	_ = gcs.MarkFlagRequired("prefix")
	_ = gcs.MarkFlagRequired("name")
	add := &cobra.Command{Use: "add", Short: "Register a source connection"}
	add.AddCommand(gcs)
	command.AddCommand(add)

	var resource, parent, cursor string
	resources := &cobra.Command{Use: "resources <connection-id>", Short: "List selectable folders, Gmail labels, calendars, or channels", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		st, org, instance, err := sourceCommandInstance(cmd.Context(), stateFor)
		if err != nil {
			return err
		}
		result, err := st.client.SourceResources(cmd.Context(), org.ID, instance.ID, args[0], resource, parent, cursor)
		if err != nil {
			return err
		}
		return st.out.Print(result, func() error {
			rows := [][]string{}
			for _, item := range result.Data {
				access := "readable"
				if !item.Readable {
					access = "needs access"
				}
				rows = append(rows, []string{item.ID, item.Name, access})
			}
			table(st.out.W, []string{"ID", "NAME", "ACCESS"}, rows)
			if result.NextCursor != "" {
				fmt.Fprintf(st.out.W, "Next cursor: %s\n", result.NextCursor)
			}
			return nil
		})
	}}
	resources.Flags().StringVar(&resource, "resource", "drive", "drive, gmail, calendar, slack, or discord")
	resources.Flags().StringVar(&parent, "parent", "", "Drive folder ID to browse")
	resources.Flags().StringVar(&cursor, "cursor", "", "next resource page cursor")
	command.AddCommand(resources)
	return command
}
func waitSourceInstallation(ctx context.Context, client *sdk.Client, org, instance, provider, flow string) (sdk.SourceInstallationStatus, error) {
	timer := time.NewTicker(2 * time.Second)
	defer timer.Stop()
	for {
		status, err := client.SourceInstallationStatus(ctx, org, instance, provider, flow)
		if err != nil {
			return status, err
		}
		switch status.Status {
		case "connected":
			if status.ProviderAuthID == "" {
				return status, fmt.Errorf("installation response has no connection ID")
			}
			return status, nil
		case "denied", "failed":
			return status, fmt.Errorf("source authorization %s; existing connections were preserved", status.Status)
		}
		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-timer.C:
		}
	}
}

type savedSourceError struct {
	sourceID     string
	retryCommand string
	err          error
}

func (e *savedSourceError) Error() string {
	return fmt.Sprintf("source %s was saved; retry its first run with `%s`: %v", e.sourceID, e.retryCommand, e.err)
}

func (e *savedSourceError) Unwrap() error { return e.err }

func (e *savedSourceError) SourceID() string { return e.sourceID }

// sourceFollowUpCommand keeps generated commands pinned to the resolved scope
// and API URL, even when configuration selects a different default endpoint.
func sourceFollowUpCommand(st *appState, orgID, instanceID, command string, args ...string) string {
	var result strings.Builder
	result.WriteString("antfly-cloud")
	if st.configOverride != "" {
		result.WriteString(" --config ")
		result.WriteString(shellQuote(st.configOverride))
	}
	result.WriteString(" --api-url ")
	result.WriteString(shellQuote(st.cfg.APIURL))
	result.WriteString(" --org ")
	result.WriteString(shellQuote(orgID))
	result.WriteString(" --instance ")
	result.WriteString(shellQuote(instanceID))
	result.WriteByte(' ')
	result.WriteString(command)
	for _, arg := range args {
		result.WriteByte(' ')
		result.WriteString(shellQuote(arg))
	}
	return result.String()
}

func newSourcesCommand(stateFor stateFactory) *cobra.Command {
	command := &cobra.Command{
		Use: "sources", Short: "Manage connected sources, runs, and processing readiness",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	addSourceManagementCommands(command, stateFor)
	command.AddCommand(newSourceManifestCommand("plan", stateFor), newSourceManifestCommand("apply", stateFor))
	for _, previewOnly := range []bool{true, false} {
		previewOnly := previewOnly
		var connection, resource, name, target string
		var selected []string
		var attachments, shared, pageProvenance, providerPermissions bool
		var every, permissionTTL time.Duration
		use, short := "add", "Create a private source from selected content"
		if previewOnly {
			use = "preview"
			short = "Preview selected content before creating a source"
		}
		action := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if connection == "" {
				return fmt.Errorf("--connection is required")
			}
			if !previewOnly && (name == "" || target == "") {
				return fmt.Errorf("--name and --table are required")
			}
			st, org, instance, err := sourceCommandInstance(cmd.Context(), stateFor)
			if err != nil {
				return err
			}
			microsoftResource := resource == "sharepoint" || resource == "onedrive"
			var chosen *sdk.SourceConnection
			if target != "" {
				resolved, err := st.client.ResolveSourceConnection(cmd.Context(), org.ID, instance.ID, connection, target)
				var apiErr *sdk.APIError
				switch {
				case err == nil:
					chosen = &resolved
				case !microsoftResource && errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound:
					// Older Cloud releases only expose connection listing.
				default:
					return err
				}
			}
			if chosen == nil {
				provider := ""
				if microsoftResource {
					provider = "microsoft_365"
				}
				connections, err := st.client.SourceConnections(cmd.Context(), org.ID, instance.ID, provider)
				if err != nil {
					return err
				}
				for i := range connections {
					if connections[i].ID == connection {
						chosen = &connections[i]
						break
					}
				}
			}
			if chosen == nil || !chosen.Enabled || chosen.Status != "active" {
				return fmt.Errorf("source connection is not active")
			}
			microsoft := chosen.Provider == "microsoft_365"
			if !microsoft && microsoftResource {
				return fmt.Errorf("choose an active Microsoft 365 connection")
			}
			every, permissionTTL := every, permissionTTL
			if microsoft {
				if !cmd.Flags().Changed("every") {
					every = time.Hour
				}
				if !cmd.Flags().Changed("permission-ttl") {
					permissionTTL = time.Hour
				}
			}
			if permissionTTL < time.Minute || permissionTTL > 24*time.Hour || permissionTTL%time.Second != 0 {
				return fmt.Errorf("--permission-ttl must be a whole number of seconds between 1m and 24h")
			}
			config := map[string]any{"attachments": attachments, "permission_ttl_seconds": int(permissionTTL / time.Second)}
			if chosen.Provider != "gcs" && (pageProvenance || (!microsoft && len(selected) == 0)) {
				return fmt.Errorf("select content with --select; --page-provenance is only supported for GCS")
			}
			switch chosen.Provider {
			case "gcs":
				bucket, _ := chosen.Config["bucket"].(string)
				prefix, _ := chosen.Config["prefix"].(string)
				if bucket == "" || len(selected) > 1 {
					return fmt.Errorf("GCS requires a configured bucket and at most one --select prefix")
				}
				if len(selected) == 1 {
					prefix = selected[0]
				}
				delete(config, "attachments")
				config["bucket"] = bucket
				if prefix != "" {
					config["prefix"] = strings.TrimSuffix(prefix, "/") + "/"
				}
				if pageProvenance {
					config["publication"] = "text"
					config["page_provenance"] = true
					config["suffixes"] = []string{".txt"}
				}

			case "microsoft_365":
				if shared || attachments || permissionTTL > time.Hour {
					return fmt.Errorf("Microsoft 365 requires a private audience, text publication, and an access lease of one hour or less")
				}
				config, err = microsoftPreviewRequest(resource, selected)
				if err != nil {
					return err
				}
			case "google_workspace":
				config["resource"] = resource
				switch resource {
				case "drive":
					if len(selected) != 1 {
						return fmt.Errorf("select one Drive folder per source")
					}
					config["folder_id"] = selected[0]
				case "gmail":
					config["label_ids"] = selected
				case "calendar":
					config["calendar_ids"] = selected
				default:
					return fmt.Errorf("choose --resource drive, gmail, or calendar")
				}
			case "slack":
				config["team_id"] = chosen.Config["team_id"]
				config["channel_ids"] = selected
			case "discord":
				config["guild_id"] = chosen.Config["guild_id"]
				config["channel_ids"] = selected
			default:
				return fmt.Errorf("unsupported source connection")
			}
			var preview sdk.SourcePreview
			if chosen.Provider == "gcs" {
				prefix, _ := config["prefix"].(string)
				preview, err = st.client.PreviewGCSSource(cmd.Context(), org.ID, instance.ID, connection, sdk.GCSSourceSelection{
					Prefix: prefix, PageProvenance: pageProvenance, TargetTable: target,
				})
			} else {
				preview, err = st.client.PreviewSource(cmd.Context(), org.ID, instance.ID, connection, config)
			}
			if err != nil {
				return err
			}
			if microsoft {
				config, err = microsoftSaveConfig(st, preview, permissionTTL)
				if err != nil {
					return err
				}
			}
			if previewOnly {
				return st.out.PrintJSON(preview)
			}
			user, err := st.client.CurrentUser(cmd.Context())
			if err != nil {
				return err
			}
			readers := []string{}
			if !shared && !providerPermissions {
				if user == nil || user.ID == "" {
					return fmt.Errorf("the current user could not be verified")
				}
				readers = append(readers, "user:"+user.ID)
			}
			if providerPermissions {
				if err := setViewerPermissions(config, chosen.Provider, shared, permissionTTL); err != nil {
					return err
				}
			} else {
				config["permissions"] = map[string]any{"public": shared, "readers": readers}
			}
			seconds := int(every / time.Second)
			valid := false
			for _, allowed := range []int{300, 900, 1800, 3600, 21600, 43200, 86400} {
				if seconds == allowed {
					valid = true
				}
			}
			if !valid {
				return fmt.Errorf("--every must be 5m, 15m, 30m, 1h, 6h, 12h, or 24h")
			}
			client, err := sourceManagementClient(stateFor, st, org.ID, instance.ID)
			if err != nil {
				return err
			}
			if providerPermissions {
				caps, err := client.Capabilities(cmd.Context())
				if err != nil {
					return commands.Classify(err)
				}
				if !caps.FederatedSearch {
					return providerPermissionsUnsupported(caps.Runtime)
				}
			}
			job, err := st.client.CreateSource(cmd.Context(), org.ID, instance.ID, sdk.CreateSourceRequest{Name: name, ProviderAuthID: connection, TargetTable: target, SourceConfig: config, RunPolicy: "scheduled", ScheduleSeconds: seconds})
			if err != nil {
				list := sourceFollowUpCommand(st, org.ID, instance.ID, "sources list --all")
				return fmt.Errorf("source creation failed; if the save outcome is uncertain, check `%s` before adding again: %w", list, err)
			}
			env := commands.Env{API: client, Out: io.Discard, JSON: st.out.JSON}
			receipt, err := commands.StartRun(cmd.Context(), env, job.ID, commands.RunOptions{})
			if err != nil {
				retry := sourceFollowUpCommand(st, org.ID, instance.ID, "sources run", job.ID)
				if receipt.IdempotencyKey != "" {
					retry += " --idempotency-key " + shellQuote(receipt.IdempotencyKey)
				}
				return &savedSourceError{sourceID: job.ID, retryCommand: retry, err: err}
			}
			watch := sourceFollowUpCommand(st, org.ID, instance.ID, "sources runs wait", job.ID, receipt.Run.Id)
			return st.out.Print(struct {
				sdk.SourceJob
				commands.RunReceipt
			}{job, receipt}, func() error {
				_, err := fmt.Fprintf(st.out.W, "Source created: %s\nRun queued: %s\nIdempotency key: %s\nWatch: %s\n", job.ID, receipt.Run.Id, receipt.IdempotencyKey, watch)
				return err
			})
		}}
		action.Flags().StringVar(&connection, "connection", "", "source connection ID")
		action.Flags().StringVar(&resource, "resource", "drive", "service: drive, gmail, calendar, sharepoint, or onedrive")
		action.Flags().StringSliceVar(&selected, "select", nil, "SharePoint browser URL, GCS object prefix, or folder, label, calendar, or channel IDs")
		action.Flags().BoolVar(&pageProvenance, "page-provenance", false, "validate and preserve original PDF page citations on GCS text objects")
		action.Flags().BoolVar(&attachments, "attachments", false, "extract attachment contents")
		action.Flags().StringVar(&name, "name", "", "source name")
		action.Flags().StringVar(&target, "table", "", "destination table")
		action.Flags().DurationVar(&every, "every", 15*time.Minute, "content sync interval")
		action.Flags().DurationVar(&permissionTTL, "permission-ttl", 15*time.Minute, "maximum age of source access checks, independent of --every (1m..24h)")
		if !previewOnly {
			action.Flags().BoolVar(&providerPermissions, "provider-permissions", false, "check each viewer’s Google Drive or Microsoft 365 access during ranked search")
		}
		action.Flags().BoolVar(&shared, "shared", false, "share with all readers authorized for the destination table (default: only you)")
		command.AddCommand(action)
	}
	return command
}

func sourceCommandInstance(ctx context.Context, stateFor stateFactory) (*appState, Organization, CloudInstance, error) {
	st, err := stateFor(true)
	if err != nil {
		return nil, Organization{}, CloudInstance{}, err
	}
	org, err := resolveOrg(ctx, st)
	if err != nil {
		return nil, Organization{}, CloudInstance{}, err
	}
	if st.cfg.Instance == "" {
		return nil, Organization{}, CloudInstance{}, fmt.Errorf("select an instance with --instance or antfly-cloud instance use")
	}
	instance, err := resolveInstance(ctx, st, org.ID, st.cfg.Instance)
	return st, org, instance, err
}

func newConnectionValidateCommand(stateFor stateFactory) *cobra.Command {
	return &cobra.Command{Use: "validate <connection>", Short: "Check that a connection's hosted credentials still work", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		st, org, instance, id, err := sourceConnectionCommand(cmd.Context(), stateFor, args[0])
		if err != nil {
			return err
		}
		connection, err := st.client.ValidateSourceConnection(cmd.Context(), org.ID, instance.ID, id)
		if err != nil {
			return err
		}
		return st.out.Print(connection, func() error {
			_, err := fmt.Fprintf(st.out.W, "Connection %s (%s): %s\n", connection.DisplayName, connection.ID, connection.Status)
			return err
		})
	}}
}

func newConnectionRenameCommand(stateFor stateFactory) *cobra.Command {
	return &cobra.Command{Use: "rename <connection> <new-name>", Short: "Change a connection's display name", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		st, org, instance, id, err := sourceConnectionCommand(cmd.Context(), stateFor, args[0])
		if err != nil {
			return err
		}
		connection, err := st.client.RenameSourceConnection(cmd.Context(), org.ID, instance.ID, id, args[1])
		if err != nil {
			return err
		}
		return st.out.Print(connection, func() error {
			_, err := fmt.Fprintf(st.out.W, "Renamed connection %s to %s.\n", connection.ID, connection.DisplayName)
			return err
		})
	}}
}

// sourceConnectionCommand resolves the selected instance and a connection given
// by ID (used as-is, without listing) or unique display name.
func sourceConnectionCommand(ctx context.Context, stateFor stateFactory, ref string) (*appState, Organization, CloudInstance, string, error) {
	st, org, instance, err := sourceCommandInstance(ctx, stateFor)
	if err != nil {
		return nil, Organization{}, CloudInstance{}, "", err
	}
	if isUUID(ref) {
		return st, org, instance, ref, nil
	}
	connections, err := listSourceConnectionsByName(ctx, st, org.ID, instance.ID)
	if err != nil {
		return nil, Organization{}, CloudInstance{}, "", err
	}
	id, err := matchSourceConnectionName(connections, ref)
	return st, org, instance, id, err
}

func setViewerPermissions(config map[string]any, provider string, shared bool, ttl time.Duration) error {
	if shared || (provider != "google_workspace" && provider != "microsoft_365") || config["resource"] != "drive" || ttl > time.Hour {
		return fmt.Errorf("--provider-permissions requires Drive or Microsoft 365, no --shared, and a lease of at most one hour")
	}
	config["permissions"] = map[string]any{"mode": "provider", "public": false, "readers": []string{}}
	config["publication"] = "text"
	config["acquisition_mode"] = "direct"
	return nil
}
