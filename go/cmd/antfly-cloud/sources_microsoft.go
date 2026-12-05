package main

import (
	"fmt"
	"strings"
	"time"

	sdk "github.com/antflydb/antfly-cloud/go/pkg/sdk"
)

func microsoftPreviewRequest(service string, selected []string) (map[string]any, error) {
	config := map[string]any{"service": service, "publication": "text"}
	switch service {
	case "sharepoint":
		if len(selected) != 1 || strings.TrimSpace(selected[0]) == "" {
			return nil, fmt.Errorf("provide one SharePoint browser URL with --select")
		}
		config["source_url"] = strings.TrimSpace(selected[0])
	case "onedrive":
		if len(selected) != 0 {
			return nil, fmt.Errorf("OneDrive selects the connected user's work drive; omit --select")
		}
	default:
		return nil, fmt.Errorf("choose --resource sharepoint or onedrive")
	}
	return config, nil
}

func microsoftSaveConfig(st *appState, preview sdk.SourcePreview, permissionTTL time.Duration) (map[string]any, error) {
	selection := preview.Selection
	if selection == nil {
		return nil, fmt.Errorf("the server did not return a Microsoft source selection")
	}
	if selection.NeedsLibrary {
		if err := st.out.Print(preview, func() error {
			fmt.Fprintln(st.out.W, "Choose a library and repeat with its URL:")
			for _, library := range selection.Libraries {
				fmt.Fprintf(st.out.W, "%s\t%s\n", library.Name, library.WebURL)
			}
			return nil
		}); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("the SharePoint link identifies a site; choose a library with --select")
	}
	driveID, _ := selection.Config["drive_id"].(string)
	folderID, _ := selection.Config["folder_item_id"].(string)
	if selection.Config["resource"] != "drive" || driveID == "" || folderID == "" {
		return nil, fmt.Errorf("Microsoft did not resolve a complete drive and folder selection")
	}
	config := map[string]any{
		"resource": "drive", "drive_id": driveID, "folder_item_id": folderID,
		"publication": "text", "permission_ttl_seconds": int(permissionTTL / time.Second),
	}
	for _, key := range []string{"site_id", "source_url"} {
		if value, ok := selection.Config[key].(string); ok && value != "" {
			config[key] = value
		}
	}
	return config, nil
}
