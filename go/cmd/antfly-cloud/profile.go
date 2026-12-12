package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
)

type connectionProfile struct {
	RequirePublicationProofs bool     `json:"require_publication_proofs"`
	URL                      string   `json:"url"`
	CredentialCommand        []string `json:"credential_command"`
}

func newUseCommand(stateFor stateFactory, configFile *string) *cobra.Command {
	var name string
	cmd := &cobra.Command{Use: "use <instance-id-or-slug>", Short: "Select an Antfly connection profile for source tools", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		_, ctx, err := antflyContextForCommand(cmd, stateFor, args)
		if err != nil {
			return err
		}
		if name == "" {
			name = ctx.Instance
		}
		if !regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,127}$`).MatchString(name) {
			return fmt.Errorf("invalid profile name")
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		config, err := configPath(*configFile)
		if err != nil {
			return err
		}
		config, err = filepath.Abs(config)
		if err != nil {
			return err
		}
		cli, err := os.Executable()
		if err != nil {
			return err
		}
		url := strings.TrimSuffix(ctx.URL, "/db/v1") + "/db/v1"
		profile := connectionProfile{RequirePublicationProofs: true, URL: url, CredentialCommand: []string{cli, "context", ctx.Instance, "--org", ctx.Org, "--config", config, "--json"}}
		data, err := json.MarshalIndent(profile, "", "  ")
		if err != nil {
			return err
		}
		dir := filepath.Join(home, ".config", "antfly")
		if err = os.MkdirAll(filepath.Join(dir, "profiles"), 0700); err != nil {
			return err
		}
		path := filepath.Join(dir, "profiles", name+".json")
		if err = installProfile(path, append(data, '\n')); err != nil {
			return err
		}
		if err = writeCurrentProfile(dir, name); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Selected Antfly profile %s\n", name)
		return nil
	}}
	cmd.Flags().StringVar(&name, "profile", "", "Connection profile name (defaults to instance slug)")
	return cmd
}

// A helper is bound to its endpoint. Reusing an unrelated profile name
// must never replace another connection's credential command.
func installProfile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".connection-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = os.Link(file.Name(), path); os.IsExist(err) {
		prior, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if string(prior) != string(data) {
			return fmt.Errorf("profile already exists with a different configuration; choose another --profile name")
		}
		return nil
	}
	return err
}

func writeCurrentProfile(dir, name string) error {
	file, err := os.CreateTemp(dir, ".current-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.WriteString(name + "\n"); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, "current"))
}
