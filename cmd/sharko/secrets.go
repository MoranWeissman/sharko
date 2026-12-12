package main

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(refreshSecretsCmd)
	rootCmd.AddCommand(secretStatusCmd)
}

var refreshSecretsCmd = &cobra.Command{
	Use:   "refresh-secrets",
	Short: "Trigger secret reconciliation (every cluster, every add-on)",
	Args:  refreshSecretsArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		body, status, err := apiPost("/api/v1/secrets/reconcile", nil)
		if err != nil {
			return err
		}
		if status != 202 {
			// The server's own sentence says why (a viewer, or the
			// secrets part not running), so it is shown as is.
			return printAPIError(body, status)
		}
		fmt.Println("Secret reconciliation triggered.")
		return nil
	},
}

// RefreshSecretsTakesNoNameMessage is what refresh-secrets says when it is
// given a cluster name. The command refreshes everything; a name used to be
// ignored, so "refresh-secrets nonexist" said "triggered" (walk 8, L02).
// Exported so tests pin it by exact text.
const RefreshSecretsTakesNoNameMessage = "refresh-secrets does not take a cluster name. It refreshes the add-on secrets of every cluster. Run it with no name."

func refreshSecretsArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("%s", RefreshSecretsTakesNoNameMessage)
	}
	return nil
}

var secretStatusCmd = &cobra.Command{
	Use:   "secret-status",
	Short: "Show last secret reconciliation status",
	RunE: func(cmd *cobra.Command, args []string) error {
		body, status, err := apiGet("/api/v1/secrets/status")
		if err != nil {
			return err
		}
		if status != 200 {
			return printAPIError(body, status)
		}

		var stats struct {
			Checked  int    `json:"checked"`
			Created  int    `json:"created"`
			Updated  int    `json:"updated"`
			Deleted  int    `json:"deleted"`
			Skipped  int    `json:"skipped"`
			Errors   int    `json:"errors"`
			Duration string `json:"duration"`
			LastRun  string `json:"last_run"`
			// The plain reason for the first error, and the cluster it is about.
			LastError        string `json:"last_error"`
			LastErrorCluster string `json:"last_error_cluster"`
		}
		if err := json.Unmarshal(body, &stats); err != nil {
			return fmt.Errorf("invalid response: %w", err)
		}

		fmt.Println("Secret Reconciliation Status")
		fmt.Println("────────────────────────────")
		if stats.LastRun == "" {
			fmt.Println("Last run:  never. No run has finished since Sharko started.")
		} else {
			fmt.Printf("Last run:  %s (the numbers below are from that run only)\n", stats.LastRun)
		}
		fmt.Printf("Duration:  %s\n", stats.Duration)
		fmt.Printf("Checked:   %d\n", stats.Checked)
		fmt.Printf("Created:   %d\n", stats.Created)
		fmt.Printf("Updated:   %d\n", stats.Updated)
		fmt.Printf("Deleted:   %d\n", stats.Deleted)
		fmt.Printf("Skipped:   %d\n", stats.Skipped)
		fmt.Printf("Errors:    %d\n", stats.Errors)
		if stats.Errors > 0 && stats.LastError != "" {
			if stats.LastErrorCluster != "" {
				fmt.Printf("Reason:    %s (cluster %s)\n", stats.LastError, stats.LastErrorCluster)
			} else {
				fmt.Printf("Reason:    %s\n", stats.LastError)
			}
			if stats.Errors > 1 {
				fmt.Printf("           This is the first of %d errors.\n", stats.Errors)
			}
		}
		return nil
	},
}
