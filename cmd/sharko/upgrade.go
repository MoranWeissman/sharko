package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func init() {
	upgradeAddonCmd.Flags().String("version", "", "Target version (required)")
	upgradeAddonCmd.Flags().String("cluster", "", "Upgrade on this one cluster only (the other clusters stay as they are)")
	upgradeAddonCmd.Flags().Bool("dry-run", false, "Show the files the pull request would change, without opening it")
	upgradeAddonCmd.Flags().Bool("auto-merge", false, "Auto-merge the PR (overrides the server default; only sent when you set this flag)")
	upgradeAddonCmd.Flags().Bool("allow-downgrade", false, "Allow a version lower than the catalog's, without the DOWNGRADE question")
	upgradeAddonCmd.MarkFlagRequired("version")
	rootCmd.AddCommand(upgradeAddonCmd)

	upgradeAddonsCmd.Flags().Bool("auto-merge", false, "Auto-merge the PR (overrides the server default; only sent when you set this flag)")
	upgradeAddonsCmd.Flags().Bool("allow-downgrade", false, "Allow versions lower than the catalog's, without the DOWNGRADE question")
	rootCmd.AddCommand(upgradeAddonsCmd)
}

// UpgradeAddonLong is the --help text of upgrade-addon. A test pins it,
// because it is the only place the command line says what "for all
// clusters" changes.
const UpgradeAddonLong = `Upgrades one addon in one pull request.

Without --cluster the addon is upgraded for ALL clusters: the version in the
catalog changes, and a cluster that had its own version for this addon goes
back to following the catalog. A cluster that is already on a newer version
is left as it is.

With --cluster only that cluster moves. The catalog and the other clusters
stay as they are. To move several clusters at once, use 'sharko
upgrade-clusters'.

The version must exist in the addon's chart repository. A version that is
not there is refused and no pull request is opened.

A version lower than the catalog's moves the clusters down. Sharko asks you
to type DOWNGRADE first; --allow-downgrade skips that question.`

// codeDowngradeNeedsConfirmation is the server's code for an all-clusters
// upgrade to a version lower than the catalog's, sent without the
// confirmation (api.CodeDowngradeNeedsConfirmation).
const codeDowngradeNeedsConfirmation = "downgrade_needs_confirmation"

// upgradeStdin is where the DOWNGRADE answer is read from; a variable so a
// test can hand it an answer.
var upgradeStdin io.Reader = os.Stdin

// upgradeStdinIsTerminal says whether a person is at the keyboard. Without
// one there is nobody to ask, and the command says to use --allow-downgrade.
var upgradeStdinIsTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// DowngradeQuestion is what the command asks before moving clusters down. It
// is the same typed word the UI asks for.
const DowngradeQuestion = "Type DOWNGRADE to go ahead: "

// DowngradeNoTerminalSentence is said when the server asks for the
// confirmation and nobody is at the keyboard to give it.
const DowngradeNoTerminalSentence = "This is a downgrade, and nobody is at the keyboard to confirm it. Nothing was changed. Run the command again with --allow-downgrade to go down on purpose."

// DowngradeNotConfirmedSentence is said when the answer was not DOWNGRADE.
const DowngradeNotConfirmedSentence = "Not confirmed. Nothing was changed."

// errorCode reads the "code" of an error answer from the server.
func errorCode(respBody []byte) (code, message string) {
	var e struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	_ = json.Unmarshal(respBody, &e)
	return e.Code, e.Error
}

// postUpgradeConfirmingDowngrade sends an upgrade. When the server answers
// that it is a downgrade needing confirmation, the person is asked to type
// DOWNGRADE (unless --allow-downgrade was given), and the same request goes
// again with confirm_downgrade. confirmed=false with a nil error means the
// person said no; that is not a failure of the command.
func postUpgradeConfirmingDowngrade(path string, body map[string]interface{}) (respBody []byte, status int, confirmed bool, err error) {
	respBody, status, err = apiPost(path, body)
	if err != nil || status == 200 {
		return respBody, status, true, err
	}
	code, msg := errorCode(respBody)
	if code != codeDowngradeNeedsConfirmation {
		return respBody, status, true, nil
	}
	if body["confirm_downgrade"] == true {
		// Already confirmed and still refused: show the server's answer.
		return respBody, status, true, nil
	}
	fmt.Println()
	if msg != "" {
		fmt.Println(msg)
	}
	if !upgradeStdinIsTerminal() {
		return nil, 0, false, fmt.Errorf("%s", DowngradeNoTerminalSentence)
	}
	fmt.Print(DowngradeQuestion)
	answer, _ := bufio.NewReader(upgradeStdin).ReadString('\n')
	if strings.TrimSpace(answer) != "DOWNGRADE" {
		fmt.Println(DowngradeNotConfirmedSentence)
		return nil, 0, false, nil
	}
	body["confirm_downgrade"] = true
	respBody, status, err = apiPost(path, body)
	return respBody, status, true, err
}

var upgradeAddonCmd = &cobra.Command{
	Use:   "upgrade-addon <name>",
	Short: "Upgrade an addon version (all clusters, or one with --cluster)",
	Long:  UpgradeAddonLong,
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]
		ver, _ := cmd.Flags().GetString("version")
		cluster, _ := cmd.Flags().GetString("cluster")
		dryRun, _ := cmd.Flags().GetBool("dry-run")
		allowDowngrade, _ := cmd.Flags().GetBool("allow-downgrade")

		// One route for every repo layout. The server decides what an
		// upgrade writes; the command line used to guess the layout first
		// and, on the current layout, refuse an all-clusters upgrade.
		body := map[string]interface{}{
			"version": ver,
		}
		if cluster != "" {
			body["cluster"] = cluster
		}
		if dryRun {
			body["dry_run"] = true
		}
		if allowDowngrade {
			body["confirm_downgrade"] = true
		}
		if cmd.Flags().Changed("auto-merge") {
			v, _ := cmd.Flags().GetBool("auto-merge")
			body["auto_merge"] = v
		}

		target := "on all clusters"
		if cluster != "" {
			target = fmt.Sprintf("on cluster %s", cluster)
		}
		if dryRun {
			fmt.Printf("Dry-run: previewing upgrade of %s to %s %s...\n", name, ver, target)
		} else {
			fmt.Printf("Upgrading addon %s to %s %s... ", name, ver, target)
		}

		path := "/api/v1/addons/" + url.PathEscape(name) + "/upgrade"
		respBody, status, confirmed, err := postUpgradeConfirmingDowngrade(path, body)
		if err == nil && !confirmed {
			return nil
		}
		if err != nil {
			if !dryRun {
				fmt.Println("failed")
			}
			return err
		}
		if status != 200 {
			if !dryRun {
				fmt.Println("failed")
			}
			return printAPIError(respBody, status)
		}
		if !dryRun {
			fmt.Println("done")
		}
		return printGitWriteResponse(respBody)
	},
}

var upgradeAddonsCmd = &cobra.Command{
	Use:   "upgrade-addons <addon=version,...>",
	Short: "Upgrade multiple addons for all clusters in one PR",
	Long:  "Upgrade multiple addons at once, each for all clusters. Format: cert-manager=v1.21.3,metrics-server=3.13.0",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		upgrades := make(map[string]string)

		pairs := strings.Split(args[0], ",")
		for _, pair := range pairs {
			parts := strings.SplitN(pair, "=", 2)
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				return fmt.Errorf("invalid format %q: expected addon=version", pair)
			}
			upgrades[parts[0]] = parts[1]
		}

		body := map[string]interface{}{
			"upgrades": upgrades,
		}
		if allow, _ := cmd.Flags().GetBool("allow-downgrade"); allow {
			body["confirm_downgrade"] = true
		}
		if cmd.Flags().Changed("auto-merge") {
			v, _ := cmd.Flags().GetBool("auto-merge")
			body["auto_merge"] = v
		}

		fmt.Printf("Upgrading %d addons on all clusters... ", len(upgrades))
		respBody, status, confirmed, err := postUpgradeConfirmingDowngrade("/api/v1/addons/upgrade-batch", body)
		if err == nil && !confirmed {
			return nil
		}
		if err != nil {
			fmt.Println("failed")
			return err
		}

		if status != 200 {
			fmt.Println("failed")
			return printAPIError(respBody, status)
		}

		fmt.Println("done")
		return printGitWriteResponse(respBody)
	},
}

// printGitWriteResponse prints what an upgrade, enable or disable call
// answered: the preview or the pull request, then any warnings (for an
// upgrade: settings left on the old chart's values), then the
// shared-credential note when there is one. A wrapped answer
// ({"result": ..., "attribution_warning": ...}) is read from the inside;
// reading only the outside loses the pull request link (F8).
func printGitWriteResponse(respBody []byte) error {
	unwrapped, note := unwrapAttribution(respBody)
	var result cliGitResult
	if err := json.Unmarshal(unwrapped, &result); err != nil {
		return fmt.Errorf("invalid response: %w", err)
	}
	fmt.Println()
	printGitResult(&result)
	if note != "" {
		fmt.Printf("  Note: %s\n", note)
	}
	return nil
}

// uniqueSorted drops repeats and empty names, so a cluster named twice on
// the command line is counted once.
func uniqueSorted(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}
