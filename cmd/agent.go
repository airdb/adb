//go:build darwin || linux

package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/airdb/adb/internal/agent"
	"github.com/spf13/cobra"
)

func initAgent() {
	home, _ := os.UserHomeDir()
	a := agent.Agent{Dir: filepath.Join(home, ".adb")}
	group := &cobra.Command{Use: "agent", Short: "Manage the local network agent"}
	group.AddCommand(
		&cobra.Command{Use: "start", Short: "Start or reuse the background agent", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			status, err := a.Start()
			fmt.Fprint(cmd.OutOrStdout(), status)
			return err
		}},
		&cobra.Command{Use: "ping", Short: "Print pong if the local agent responds", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := a.Ping(); err != nil {
				return err
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "pong")
			return err
		}},
		&cobra.Command{Use: "status", Short: "Show the running agent", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			status, err := a.Ping()
			fmt.Fprint(cmd.OutOrStdout(), status)
			return err
		}},
		&cobra.Command{Use: "stop", Short: "Stop the background agent", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			return a.Stop()
		}},
		&cobra.Command{Use: "run [log-file]", Short: "Run the agent in the foreground", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if len(args) > 0 {
				f, err := os.OpenFile(args[0], os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
				if err != nil {
					return err
				}
				defer f.Close()
				out = f
			}
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			return a.Run(ctx, out)
		}},
	)
	rootCmd.AddCommand(group)
	rootCmd.RunE = func(cmd *cobra.Command, _ []string) error { return cmd.Help() }
	rootCmd.PersistentPreRun = func(cmd *cobra.Command, _ []string) {
		if cmd.Parent() == group || cmd == group || os.Getenv("ADB_NO_AGENT") == "1" {
			return
		}
		switch cmd.Name() {
		case "help", "completion", "__complete", "__completeNoDesc":
			return
		}
		if cmd.Parent() != nil && cmd.Parent().Name() == "completion" {
			return
		}
		if _, err := a.Start(); err != nil {
			fmt.Fprintln(cmd.ErrOrStderr(), "adb agent:", err)
		}
	}
}
