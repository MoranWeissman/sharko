package main

// catalog_add.go — the command-line door into the org's catalog.
//
// Adding an addon to catalog.yaml is the approval step: it opens a pull
// request somebody reviews, exactly like the button in the UI and exactly
// like hand-editing the file. Same operation behind all three
// (POST /api/v1/catalog/addons — internal/api/catalog_org.go).

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// confirmAddAndEnableNote is what the command says when --enable-on is typed
// without --yes. The server would refuse too; saying it here costs nothing
// and gives the exact next step.
func confirmAddAndEnableNote(cluster string) string {
	return fmt.Sprintf("this also switches the addon on for %s, which changes what runs on a real cluster. Run it again with --yes to confirm.", cluster)
}

// setNeedsClusterNote is said when --set is typed without --enable-on: the
// settings are written to the cluster's own values file.
const setNeedsClusterNote = "--set writes settings into the cluster's own values file, so it needs --enable-on <cluster>. Without a cluster there is nowhere to put them."

// parseSetFlags turns repeated key=value pairs into a nested map, the way
// helm --set does: a.b=c nests, true/false become booleans, whole numbers
// become numbers, anything else stays text.
func parseSetFlags(pairs []string) (map[string]interface{}, error) {
	out := map[string]interface{}{}
	for _, pair := range pairs {
		key, val, ok := strings.Cut(pair, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, fmt.Errorf("--set %q is not key=value, for example --set installCRDs=true", pair)
		}
		var typed interface{} = val
		if val == "true" || val == "false" {
			typed = val == "true"
		} else if n, err := strconv.ParseInt(val, 10, 64); err == nil {
			typed = n
		}
		parts := strings.Split(key, ".")
		cur := out
		for i, part := range parts {
			if part == "" {
				return nil, fmt.Errorf("--set %q has an empty part in its name", pair)
			}
			if i == len(parts)-1 {
				cur[part] = typed
				break
			}
			next, isMap := cur[part].(map[string]interface{})
			if !isMap {
				next = map[string]interface{}{}
				cur[part] = next
			}
			cur = next
		}
	}
	return out, nil
}

func init() {
	addToCatalogCmd.Flags().String("chart", "", "Chart name inside the repo (required unless --from-marketplace)")
	addToCatalogCmd.Flags().String("repo", "", "Chart repository URL — https:// or oci:// (required unless --from-marketplace)")
	addToCatalogCmd.Flags().String("version", "", "Chart version (always required)")
	addToCatalogCmd.Flags().String("namespace", "", "Namespace to install into")
	addToCatalogCmd.Flags().Bool("from-marketplace", false, "Copy the chart location, namespace and needed-secrets list from the Marketplace entry of the same name")
	addToCatalogCmd.Flags().String("enable-on", "", "Also switch the addon on for this cluster, in the same pull request")
	addToCatalogCmd.Flags().StringArray("set", nil, "A setting for the cluster named in --enable-on, as key=value (repeatable, like helm --set). Written to the cluster's own values file in the same pull request")
	addToCatalogCmd.Flags().BoolP("yes", "y", false, "Confirm switching the addon on for the --enable-on cluster")
	addToCatalogCmd.MarkFlagRequired("version")
	rootCmd.AddCommand(addToCatalogCmd)
}

var addToCatalogCmd = &cobra.Command{
	Use:   "add-to-catalog <name>",
	Short: "Add an addon to your org's catalog (catalog.yaml)",
	Long: `Adds an addon to catalog.yaml — the list of addons your org allows on
its clusters — and opens a pull request. Nothing runs anywhere until the
addon is in that file, so this is the approval step.

The entry written is self-contained: chart, chart repo, version, namespace.
Use --from-marketplace to copy the chart location and needed-secrets list
from the Marketplace entry of the same name; you still choose the version,
because the Marketplace deliberately carries none.

  sharko add-to-catalog cert-manager --from-marketplace --version 1.14.5
  sharko add-to-catalog billing-api --repo oci://your-registry/charts \
      --chart billing-api --version 2.4.0 --namespace billing

Add --enable-on <cluster> to switch it on for a cluster at the same time —
one pull request touching both files, so the reviewer sees the whole change
in one diff. That changes what runs on a real cluster, so it also needs
--yes. Some addons need a setting before they can be switched on; pass it
with --set key=value (repeatable):

  sharko add-to-catalog cert-manager --from-marketplace --version 1.14.5 \
      --enable-on my-cluster --set installCRDs=true --yes`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]
		chart, _ := cmd.Flags().GetString("chart")
		repo, _ := cmd.Flags().GetString("repo")
		ver, _ := cmd.Flags().GetString("version")
		namespace, _ := cmd.Flags().GetString("namespace")
		fromMarketplace, _ := cmd.Flags().GetBool("from-marketplace")
		enableOn, _ := cmd.Flags().GetString("enable-on")
		yes, _ := cmd.Flags().GetBool("yes")
		setPairs, _ := cmd.Flags().GetStringArray("set")

		if len(setPairs) > 0 && enableOn == "" {
			return fmt.Errorf("%s", setNeedsClusterNote)
		}
		if enableOn != "" && !yes {
			return fmt.Errorf("%s", confirmAddAndEnableNote(enableOn))
		}
		values, err := parseSetFlags(setPairs)
		if err != nil {
			return err
		}

		addon := map[string]interface{}{
			"name":             name,
			"version":          ver,
			"from_marketplace": fromMarketplace,
		}
		if chart != "" {
			addon["chart"] = chart
		}
		if repo != "" {
			addon["repo_url"] = repo
		}
		if namespace != "" {
			addon["namespace"] = namespace
		}
		if len(values) > 0 {
			addon["values"] = values
		}
		body := map[string]interface{}{"addons": []interface{}{addon}}
		if enableOn != "" {
			body["enable_on_cluster"] = enableOn
			body["yes"] = true
		}

		fmt.Printf("Adding %s to your catalog... ", name)
		respBody, status, err := apiPost("/api/v1/catalog/addons", body)
		if err != nil {
			fmt.Println("failed")
			return err
		}
		// With no personal token the server wraps the answer as
		// {"result": ..., "attribution_warning": ...}. Unwrap it first, so
		// both the "already there" and the pull request answers read the
		// same either way.
		respBody, note := unwrapAttribution(respBody)
		// 200 is "already there, nothing opened"; 201 is a pull request.
		if status == 200 {
			var already struct {
				AlreadyInCatalog []string `json:"already_in_catalog"`
				Message          string   `json:"message"`
			}
			if json.Unmarshal(respBody, &already) == nil && len(already.AlreadyInCatalog) > 0 {
				fmt.Println("nothing to do")
				fmt.Println(already.Message)
				return nil
			}
		}
		if status != 201 {
			fmt.Println("failed")
			return printAPIError(respBody, status)
		}
		fmt.Println("done")

		var flat struct {
			PRUrl  string `json:"pr_url"`
			Branch string `json:"branch"`
		}
		_ = json.Unmarshal(respBody, &flat)

		if enableOn != "" {
			fmt.Printf("%s added to catalog.yaml and switched on for %s.\n", name, enableOn)
		} else {
			fmt.Printf("%s added to catalog.yaml.\n", name)
		}
		if flat.PRUrl != "" {
			fmt.Printf("  Review and merge: %s\n", flat.PRUrl)
		}
		if note != "" {
			fmt.Printf("  Note: %s\n", note)
		}
		return nil
	},
}
