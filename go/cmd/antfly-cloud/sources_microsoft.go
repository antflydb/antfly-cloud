package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	sdk "github.com/antflydb/antfly-cloud/go/pkg/sdk"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

func newMicrosoftSourceCommand(stateFor stateFactory, previewOnly bool) *cobra.Command {
	var connection, link, name, target, audience, saveKey string
	var ownOneDrive bool
	command := &cobra.Command{
		Use: "microsoft-365", Short: "Select Microsoft content by browser link or your own OneDrive",
		Long: `Resolve and pin a SharePoint library/folder link or your own work OneDrive.
Sources are private and update hourly. A site-only link requires a library link.
Repeating an identical add reuses its save and initial-sync receipt. If the
resolved content or account changes, the service rejects the changed request.
Use --save-key with a new UUID only when intentionally creating a separate source.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			link := strings.TrimSpace(link)
			name, target, saveKey := name, target, saveKey
			if connection == "" || (link != "") == ownOneDrive {
				return fmt.Errorf("provide --connection and exactly one of --url or --my-onedrive")
			}
			if audience != "me" {
				return fmt.Errorf("Microsoft CLI sources require --audience me; use the dashboard for Specific people")
			}
			if saveKey != "" {
				id, err := uuid.Parse(saveKey)
				if err != nil || id.String() != saveKey {
					return fmt.Errorf("--save-key must be a canonical UUID")
				}
			}
			st, org, instance, id, err := sourceConnectionCommand(cmd.Context(), stateFor, connection)
			if err != nil {
				return err
			}
			caps, err := st.client.ImportCapabilities(cmd.Context(), org.ID, instance.ID)
			if err != nil {
				return err
			}
			enabled := false
			for _, provider := range caps.Providers {
				if provider.Provider == "microsoft_365" && slices.Contains(provider.Modes, "source") {
					enabled = true
				}
			}
			if !enabled {
				return fmt.Errorf("Microsoft 365 sources are not enabled for this instance")
			}
			if target == "" {
				target = caps.DefaultKnowledgeTable
			}
			if strings.TrimSpace(target) == "" {
				return fmt.Errorf("no default knowledge destination is configured; provide --table")
			}
			chosen, err := st.client.ResolveSourceConnection(cmd.Context(), org.ID, instance.ID, id, target)
			if err != nil {
				return err
			}
			// Source selection redacts Microsoft config. The resolver validates
			// managed credentials and current account access on the server.
			if chosen.Provider != "microsoft_365" || !chosen.Enabled || chosen.Status != "active" {
				return fmt.Errorf("choose an active Microsoft 365 connection")
			}
			selection, err := st.client.ResolveMicrosoftSource(cmd.Context(), org.ID, instance.ID, id, sdk.MicrosoftSourceRequest{URL: link, OwnOneDrive: ownOneDrive})
			if err != nil {
				return err
			}
			if selection.NeedsLibrary {
				if err := st.out.Print(selection, func() error {
					fmt.Fprintln(st.out.W, "Choose a library and repeat with its URL:")
					for _, library := range selection.Libraries {
						fmt.Fprintf(st.out.W, "%s\t%s\n", library.Name, library.WebUrl)
					}
					return nil
				}); err != nil {
					return err
				}
				return fmt.Errorf("the link identifies a site; no source was created")
			}
			if selection.Config.Resource != "drive" || selection.Config.DriveId == "" || selection.Config.FolderItemId == "" {
				return fmt.Errorf("Microsoft did not resolve a complete drive and folder selection")
			}
			config := map[string]any{"resource": "drive", "drive_id": selection.Config.DriveId, "folder_item_id": selection.Config.FolderItemId, "publication": "text", "attachments": false, "include_threads": false, "permission_ttl_seconds": 3600}
			if selection.Config.SiteId != "" {
				config["site_id"] = selection.Config.SiteId
			}
			if selection.Config.SourceUrl != "" {
				config["source_url"] = selection.Config.SourceUrl
			}
			if previewOnly {
				preview, err := st.client.PreviewSource(cmd.Context(), org.ID, instance.ID, id, config)
				if err != nil {
					return err
				}
				return st.out.PrintJSON(preview)
			}
			user, err := st.client.CurrentUser(cmd.Context())
			if err != nil {
				return err
			}
			if user == nil || user.ID == "" {
				return fmt.Errorf("the current user could not be verified")
			}
			config["permissions"] = map[string]any{"public": false, "readers": []string{"user:" + user.ID}}
			// Intent excludes resolved IDs: URL retargets must conflict with the old
			// receipt rather than silently create a replacement source.
			if saveKey == "" {
				intent, _ := json.Marshal([]any{"microsoft-365-add", st.cfg.APIURL, org.ID, instance.ID, id, user.ID, link, ownOneDrive, name, target, audience})
				saveKey = uuid.NewSHA1(uuid.NameSpaceURL, intent).String()
			}
			if name == "" {
				name = selection.Name
			}
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("the selection has no name; provide --name")
			}
			job, err := st.client.CreateSource(cmd.Context(), org.ID, instance.ID, sdk.CreateSourceRequest{IdempotencyKey: saveKey, Name: name, ProviderAuthID: id, TargetTable: target, SourceConfig: config, RunPolicy: "scheduled", ScheduleSeconds: 3600})
			if err != nil {
				return fmt.Errorf("save could not be confirmed; retry the same command and save key %s: %w", saveKey, err)
			}
			if err := st.client.QueueSourceSync(cmd.Context(), org.ID, instance.ID, job.ID, saveKey); err != nil {
				return fmt.Errorf("source %s was saved; retry the same command and save key %s to confirm its initial sync: %w", job.ID, saveKey, err)
			}
			return st.out.Print(job, func() error {
				_, err := fmt.Fprintf(st.out.W, "Source saved and first sync queued: %s\n", job.ID)
				return err
			})
		},
	}
	command.Flags().StringVar(&connection, "connection", "", "Microsoft source connection ID or name")
	command.Flags().StringVar(&link, "url", "", "SharePoint library or folder browser link")
	command.Flags().BoolVar(&ownOneDrive, "my-onedrive", false, "select the signed-in user's work OneDrive")
	command.Flags().StringVar(&audience, "audience", "me", "search audience (me)")
	command.Flags().StringVar(&name, "name", "", "source name (default: resolved folder name)")
	command.Flags().StringVar(&target, "table", "", "destination (default: organization's knowledge table)")
	command.Flags().StringVar(&saveKey, "save-key", "", "explicit source-save UUID for retry or intentional separate creation")
	return command
}
