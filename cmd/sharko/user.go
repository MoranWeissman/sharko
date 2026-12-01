package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

var userCmd = &cobra.Command{
	Use:   "user",
	Short: "Manage Sharko users",
}

var userListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all users",
	RunE: func(cmd *cobra.Command, args []string) error {
		respBody, status, err := apiGet("/api/v1/users")
		if err != nil {
			return err
		}
		if status != 200 {
			return printAPIError(respBody, status)
		}

		output, _ := cmd.Flags().GetString("output")
		if output == "json" {
			fmt.Println(string(respBody))
			return nil
		}

		var users []struct {
			Username string `json:"username"`
			Role     string `json:"role"`
			Enabled  bool   `json:"enabled"`
		}
		if err := json.Unmarshal(respBody, &users); err != nil {
			return fmt.Errorf("invalid response: %w", err)
		}

		if len(users) == 0 {
			fmt.Println("No users found.")
			return nil
		}

		nameW, roleW := 8, 4
		for _, u := range users {
			if len(u.Username) > nameW {
				nameW = len(u.Username)
			}
			if len(u.Role) > roleW {
				roleW = len(u.Role)
			}
		}

		fmt.Printf("%-*s  %-*s  %s\n", nameW, "USERNAME", roleW, "ROLE", "ENABLED")
		for _, u := range users {
			fmt.Printf("%-*s  %-*s  %v\n", nameW, u.Username, roleW, u.Role, u.Enabled)
		}

		return nil
	},
}

var userCreateCmd = &cobra.Command{
	Use:   "create <username>",
	Short: "Create a new user",
	Long:  "Create a new user. A user name can use letters, numbers, dots, dashes and underscores, with no spaces, up to 63 characters.",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		username := args[0]
		role, _ := cmd.Flags().GetString("role")

		body := map[string]string{
			"username": username,
			"role":     role,
		}

		respBody, status, err := apiPost("/api/v1/users", body)
		if err != nil {
			return err
		}
		if status != 201 {
			return printAPIError(respBody, status)
		}

		var result struct {
			Username     string `json:"username"`
			Role         string `json:"role"`
			TempPassword string `json:"temp_password"`
		}
		if err := json.Unmarshal(respBody, &result); err != nil {
			return fmt.Errorf("invalid response: %w", err)
		}

		fmt.Printf("User created:\n")
		fmt.Printf("  Username:       %s\n", result.Username)
		fmt.Printf("  Role:           %s\n", result.Role)
		fmt.Printf("  Temp password:  %s\n", result.TempPassword)
		fmt.Println()
		fmt.Println(userTempPasswordShareLine)

		return nil
	},
}

var userDeleteCmd = &cobra.Command{
	Use:   "delete <username>",
	Short: "Delete a user",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		username := args[0]
		yes, _ := cmd.Flags().GetBool("yes")

		if !yes {
			fmt.Printf("Delete user %q? This cannot be undone. [y/N]: ", username)
			var confirm string
			fmt.Scanln(&confirm)
			if confirm != "y" && confirm != "Y" {
				fmt.Println("Aborted.")
				return nil
			}
		}

		respBody, status, err := apiRequest("DELETE", "/api/v1/users/"+url.PathEscape(username), nil)
		if err != nil {
			return err
		}
		if status != 200 {
			return printAPIError(respBody, status)
		}

		fmt.Printf("User %q deleted.\n", username)
		return nil
	},
}

var userUpdateCmd = &cobra.Command{
	Use:   "update <username>",
	Short: "Update a user's role or enabled status",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		username := args[0]

		body := map[string]interface{}{}

		if cmd.Flags().Changed("role") {
			role, _ := cmd.Flags().GetString("role")
			body["role"] = role
		}
		if cmd.Flags().Changed("enabled") {
			enabled, _ := cmd.Flags().GetBool("enabled")
			body["enabled"] = enabled
		}

		if len(body) == 0 {
			return fmt.Errorf("at least one of --role or --enabled must be specified")
		}

		respBody, status, err := apiRequest("PUT", "/api/v1/users/"+url.PathEscape(username), body)
		if err != nil {
			return err
		}
		if status != 200 {
			return printAPIError(respBody, status)
		}

		var result struct {
			Username string `json:"username"`
			Role     string `json:"role"`
			Enabled  bool   `json:"enabled"`
		}
		if err := json.Unmarshal(respBody, &result); err != nil {
			return fmt.Errorf("invalid response: %w", err)
		}

		fmt.Printf("User updated:\n")
		fmt.Printf("  Username:  %s\n", result.Username)
		fmt.Printf("  Role:      %s\n", result.Role)
		fmt.Printf("  Enabled:   %v\n", result.Enabled)

		return nil
	},
}

// userTempPasswordShareLine is printed under every new temporary password.
// Since leftover LO-24 Sharko makes the user pick a new password when they
// log in, and the line says so.
const userTempPasswordShareLine = "Share the temporary password with the user. They must pick a new password when they log in."

// The help and output lines of `sharko user reset-password`.
const (
	userResetPasswordLong = "Reset a user's password. Sharko makes a new temporary password and shows it once. " +
		"The user is logged out everywhere. The API keys the user created are revoked too, unless you add --keep-api-keys."
	userResetKeepKeysHelp = "Keep the API keys this user created working. Left out, they are revoked."
	userResetKeysKeptLine = "The API keys this user created were kept."
	userResetNoKeysLine   = "This user had no API keys to revoke."
)

var userResetPasswordCmd = &cobra.Command{
	Use:   "reset-password <username>",
	Short: "Reset a user's password (admin only)",
	Long:  userResetPasswordLong,
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		username := args[0]
		keep, _ := cmd.Flags().GetBool("keep-api-keys")

		respBody, status, err := apiPost("/api/v1/users/"+url.PathEscape(username)+"/reset-password",
			map[string]bool{"revoke_api_keys": !keep})
		if err != nil {
			return err
		}
		if status != 200 {
			return printAPIError(respBody, status)
		}

		var result struct {
			Username       string   `json:"username"`
			TempPassword   string   `json:"temp_password"`
			RevokedAPIKeys []string `json:"revoked_api_keys"`
		}
		if err := json.Unmarshal(respBody, &result); err != nil {
			return fmt.Errorf("invalid response: %w", err)
		}

		fmt.Printf("Password reset:\n")
		fmt.Printf("  Username:       %s\n", result.Username)
		fmt.Printf("  Temp password:  %s\n", result.TempPassword)
		switch {
		case keep:
			fmt.Println(userResetKeysKeptLine)
		case len(result.RevokedAPIKeys) == 0:
			fmt.Println(userResetNoKeysLine)
		default:
			fmt.Printf("Revoked API keys: %s\n", strings.Join(result.RevokedAPIKeys, ", "))
		}
		fmt.Println()
		fmt.Println(userTempPasswordShareLine)
		return nil
	},
}

// The help and output lines of `sharko user passwd` (leftover LO-25).
const (
	userPasswdShort = "Change your own password"
	userPasswdLong  = "Change the password of the user you are logged in as. Sharko asks for your current password, " +
		"then for the new one twice. A new password needs at least 12 characters. You stay logged in here, " +
		"and every other place where you are logged in is logged out."
	userPasswdMismatch = "the two new passwords are not the same. Nothing was changed"
	userPasswdEmpty    = "the new password is empty. Nothing was changed"
	userPasswdDoneLine = "Password changed. You are still logged in here. Every other place where you were logged in is logged out."
)

var userPasswdCmd = &cobra.Command{
	Use:     "passwd",
	Aliases: []string{"change-password"},
	Short:   userPasswdShort,
	Long:    userPasswdLong,
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		// Check the saved login and the server address first, so nobody
		// types three passwords only to be told they are not logged in.
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		if cfg.Token == "" {
			return fmt.Errorf("not authenticated — run 'sharko login' first")
		}
		if _, err := effectiveServer(cfg.Server); err != nil {
			return err
		}

		// One reader for all three answers, so piped input
		// (printf "old\nnew\nnew\n" | sharko user passwd) does not lose
		// the lines a first read took into its buffer.
		reader := bufio.NewReader(os.Stdin)
		current, err := readPasswordSafeWithReader(reader, "Current password: ")
		if err != nil {
			return fmt.Errorf("failed to read password: %w", err)
		}
		next, err := readPasswordSafeWithReader(reader, "New password: ")
		if err != nil {
			return fmt.Errorf("failed to read password: %w", err)
		}
		again, err := readPasswordSafeWithReader(reader, "New password again: ")
		if err != nil {
			return fmt.Errorf("failed to read password: %w", err)
		}
		if next == "" {
			return errors.New(userPasswdEmpty)
		}
		if next != again {
			return errors.New(userPasswdMismatch)
		}

		respBody, status, err := apiPost("/api/v1/auth/update-password",
			map[string]string{"current_password": current, "new_password": next})
		if err != nil {
			return err
		}
		if status != 200 {
			return printAPIError(respBody, status)
		}
		fmt.Println(userPasswdDoneLine)
		return nil
	},
}

// userUpdateEnabledHelp is the help line of `sharko user update --enabled`.
const userUpdateEnabledHelp = "Turn the user on (true) or off (false). Left out, the saved state stays."

func init() {
	userListCmd.Flags().String("output", "table", "Output format (table, json)")

	userCreateCmd.Flags().String("role", "viewer", "User role (admin, operator, viewer)")

	userDeleteCmd.Flags().BoolP("yes", "y", false, "Skip confirmation prompt")

	userResetPasswordCmd.Flags().Bool("keep-api-keys", false, userResetKeepKeysHelp)

	userUpdateCmd.Flags().String("role", "", "New role (admin, operator, viewer)")
	// The default is false only so the help does not print "(default
	// true)": a left-out --enabled is never sent, so the saved state stays
	// (leftover LO-32). A bare --enabled still means true.
	userUpdateCmd.Flags().Bool("enabled", false, userUpdateEnabledHelp)

	userCmd.AddCommand(userListCmd)
	userCmd.AddCommand(userCreateCmd)
	userCmd.AddCommand(userDeleteCmd)
	userCmd.AddCommand(userUpdateCmd)
	userCmd.AddCommand(userResetPasswordCmd)
	userCmd.AddCommand(userPasswdCmd)

	rootCmd.AddCommand(userCmd)
}
