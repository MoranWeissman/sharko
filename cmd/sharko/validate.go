package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func init() {
	rootCmd.AddCommand(validateCmd)
}

var validateCmd = &cobra.Command{
	Use:   "validate [path]",
	Short: "Validate Sharko configuration files",
	Long: `Validates addons-catalog.yaml and managed-clusters.yaml schema.

A repo in the v4 layout (catalog.yaml, managed-clusters.yaml and a
cluster-addons folder at its root) is checked the same way as
"sharko validate-config" checks it.

If a path is supplied the files are read from disk.  Each entry is checked for
required fields and all errors are printed before exiting with a non-zero status
if any validation failed.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		repoPath := "."
		if len(args) == 1 {
			repoPath = args[0]
		}

		// Resolve the two canonical file locations.
		// Try managed-clusters.yaml first; fall back to cluster-addons.yaml for
		// repositories that have not yet been migrated.
		catalogPath := filepath.Join(repoPath, "configuration", "addons-catalog.yaml")
		managedClustersPath := filepath.Join(repoPath, "configuration", "managed-clusters.yaml")
		if _, statErr := os.Stat(managedClustersPath); os.IsNotExist(statErr) {
			legacyPath := filepath.Join(repoPath, "configuration", "cluster-addons.yaml")
			if _, legacyErr := os.Stat(legacyPath); legacyErr == nil {
				managedClustersPath = legacyPath
			}
		}

		// A repo in the v4 layout has none of the old files. Check it the
		// way validate-config does instead of saying nothing was found.
		if !fileExists(catalogPath) && !fileExists(managedClustersPath) && isV4Layout(repoPath) {
			fmt.Println("This folder uses the v4 layout, so it is checked the way validate-config checks it.")
			if err := runValidateConfig(cmd.OutOrStdout(), repoPath, false); err != nil {
				if errors.Is(err, errValidationFailed) {
					return fmt.Errorf("validation failed")
				}
				return err
			}
			return nil
		}

		allOK := true
		checked := 0

		// --- addons-catalog.yaml ---
		catalogData, err := os.ReadFile(catalogPath)
		if err != nil {
			fmt.Printf("  [SKIP] %s: %v\n", catalogPath, err)
		} else {
			checked++
			errs := validateCatalog(catalogData)
			if len(errs) == 0 {
				fmt.Printf("  [OK]  %s\n", catalogPath)
			} else {
				fmt.Printf("  [FAIL] %s\n", catalogPath)
				for _, e := range errs {
					fmt.Printf("         - %s\n", e)
				}
				allOK = false
			}
		}

		// --- managed-clusters.yaml ---
		clusterData, err := os.ReadFile(managedClustersPath)
		if err != nil {
			fmt.Printf("  [SKIP] %s: %v\n", managedClustersPath, err)
		} else {
			checked++
			errs := validateClusterAddons(clusterData)
			if len(errs) == 0 {
				fmt.Printf("  [OK]  %s\n", managedClustersPath)
			} else {
				fmt.Printf("  [FAIL] %s\n", managedClustersPath)
				for _, e := range errs {
					fmt.Printf("         - %s\n", e)
				}
				allOK = false
			}
		}

		if !allOK {
			return fmt.Errorf("validation failed")
		}
		// Both files skipped means nothing was looked at. "No error" would then
		// read as "all good" (walk 8, L03: exit 0 after two [SKIP] lines).
		if checked == 0 {
			return fmt.Errorf("%s", ValidateNothingCheckedMessage)
		}
		return nil
	},
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// isV4Layout says whether the folder holds the v4 files at its root.
func isV4Layout(dir string) bool {
	for _, f := range []string{"catalog.yaml", "managed-clusters.yaml"} {
		if fileExists(filepath.Join(dir, f)) {
			return true
		}
	}
	st, err := os.Stat(filepath.Join(dir, "cluster-addons"))
	return err == nil && st.IsDir()
}

// ValidateNothingCheckedMessage is what validate says when it found neither
// file. Exported so tests pin it by exact text.
const ValidateNothingCheckedMessage = "nothing was checked: neither configuration/addons-catalog.yaml nor configuration/managed-clusters.yaml was found. Give the folder that holds the configuration folder, not a file. For a repo in the v4 layout, use: sharko validate-config"

// addonsCatalogFile mirrors the structure used by the config parser.
type addonsCatalogFile struct {
	ApplicationSets []struct {
		Name    string `yaml:"name"`
		RepoURL string `yaml:"repoURL"`
		Chart   string `yaml:"chart"`
		Version string `yaml:"version"`
	} `yaml:"applicationsets"`
}

// clusterAddonsFile mirrors the structure used by the config parser.
type clusterAddonsFile struct {
	Clusters []struct {
		Name string `yaml:"name"`
	} `yaml:"clusters"`
}

// validateCatalog parses addons-catalog.yaml and returns a list of validation
// error strings.  An empty slice means the file is valid.
func validateCatalog(data []byte) []string {
	var file addonsCatalogFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return []string{"YAML parse error: " + err.Error()}
	}

	var errs []string
	if len(file.ApplicationSets) == 0 {
		errs = append(errs, "no applicationsets entries found")
		return errs
	}

	for i, entry := range file.ApplicationSets {
		label := entry.Name
		if label == "" {
			label = fmt.Sprintf("entry[%d]", i)
		}
		var missing []string
		if strings.TrimSpace(entry.Name) == "" {
			missing = append(missing, "name")
		}
		if strings.TrimSpace(entry.RepoURL) == "" {
			missing = append(missing, "repoURL")
		}
		if strings.TrimSpace(entry.Chart) == "" {
			missing = append(missing, "chart")
		}
		if strings.TrimSpace(entry.Version) == "" {
			missing = append(missing, "version")
		}
		if len(missing) > 0 {
			errs = append(errs, fmt.Sprintf("%s: missing required fields: %s", label, strings.Join(missing, ", ")))
		}
	}
	return errs
}

// validateClusterAddons parses managed-clusters.yaml and returns a list of
// validation error strings.  An empty slice means the file is valid.
func validateClusterAddons(data []byte) []string {
	var file clusterAddonsFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return []string{"YAML parse error: " + err.Error()}
	}

	var errs []string
	if len(file.Clusters) == 0 {
		errs = append(errs, "no clusters entries found")
		return errs
	}

	for i, entry := range file.Clusters {
		if strings.TrimSpace(entry.Name) == "" {
			errs = append(errs, fmt.Sprintf("clusters[%d]: missing required field: name", i))
		}
	}
	return errs
}
