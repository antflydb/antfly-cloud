package main

import (
	"encoding/json"
	"errors"
	"fmt"
	sdk "github.com/antflydb/antfly-cloud/go/pkg/sdk"

	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"
)

func exchangeSQL(cmd *cobra.Command, stateFor stateFactory, args []string) (sdk.SQLCredential, error) {
	var result sdk.SQLCredential
	st, err := stateFor(true)
	if err != nil {
		return result, err
	}
	ctx := cmd.Context()
	org, err := resolveOrg(ctx, st)
	if err != nil {
		return result, err
	}
	ref := ""
	if len(args) > 0 {
		ref = args[0]
	}
	instance, err := resolveActiveInstance(ctx, st, org.ID, ref)
	if err != nil {
		return result, err
	}
	return st.client.DatabaseCredential(ctx, org.ID, instance.ID)
}

func addDatabaseCommands(root *cobra.Command, stateFor stateFactory) {
	db := &cobra.Command{Use: "db", Short: "Database access"}
	db.AddCommand(&cobra.Command{Use: "token [instance]", Short: "Print a short-lived PostgreSQL password for a signed-in user", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		cred, err := exchangeSQL(cmd, stateFor, args)
		if err != nil {
			return err
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(cred)
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), cred.Password)
		return err
	}})
	var host, dbName, port string
	sql := &cobra.Command{Use: "psql [instance]", Short: "Connect with a short-lived login over verified TLS", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if host == "" || strings.ContainsAny(host, "/ ,=") || strings.ContainsAny(dbName, "=:/") {
			return errors.New("provide one SQL gateway hostname with --host and a plain database name")
		}
		cred, err := exchangeSQL(cmd, stateFor, args)
		if err != nil {
			return err
		}
		child := exec.CommandContext(cmd.Context(), "psql", "-X", "-w", "-h", host, "-p", port, "-U", cred.Username, "-d", dbName)
		child.Stdin = cmd.InOrStdin()
		child.Stdout = cmd.OutOrStdout()
		child.Stderr = cmd.ErrOrStderr()
		for _, setting := range os.Environ() {
			if !strings.HasPrefix(setting, "PGSERVICE=") && !strings.HasPrefix(setting, "PGHOSTADDR=") {
				child.Env = append(child.Env, setting)
			}
		}
		child.Env = append(child.Env, "PGPASSWORD="+cred.Password, "PGSSLMODE=verify-full", "PGGSSENCMODE=disable")
		return child.Run()
	}}
	sql.Flags().StringVar(&host, "host", os.Getenv("PGHOST"), "SQL gateway DNS name (PGHOST)")
	sql.Flags().StringVar(&dbName, "database", "postgres", "Database name")
	sql.Flags().StringVar(&port, "port", "5432", "Gateway port")
	root.AddCommand(db, sql)
}
