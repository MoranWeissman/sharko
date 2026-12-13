package orchestrator

// Review of launch readiness R2 (REVIEW-READY2.md, "Fix before ship"):
//
//  1. The values.schema.json check refused upgrades Helm accepts. It read
//     YAML 1.2 (gopkg.in/yaml.v3), where `yes` is a string, and it blamed
//     the global values file for values the chart wants set per cluster or
//     in extraHelmValues, which Helm lays over that file.
//  2. Changing the version by editing the catalog threw away the schema
//     refusal and the removed-settings note, and could lower the version
//     with no confirmation.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
)

// A chart that wants a cluster name set per cluster: its own default is
// empty, which its schema refuses.
const clusterNameSchema = `{
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "required": ["clusterName"],
  "properties": {
    "clusterName": {"type": "string", "minLength": 1},
    "replicas": {"type": "integer"}
  }
}`

const clusterNameDefaults = "clusterName: \"\"\nreplicas: 1\n"

// seedClusterNameChart is the demo repo, with chart 3.0.0 swapped for one
// whose schema needs clusterName, and a global values file a person wrote.
func seedClusterNameChart(t *testing.T, git *mockGitProvider, global string) (*Orchestrator, string) {
	t.Helper()
	orch, gPath := seedDemoV4Repo(t, git)
	git.files[gPath] = []byte(global)
	orch.SetChartDefaultsFetcher(func(_ context.Context, _, _, version string) ([]byte, error) {
		if version == "3.0.0" {
			return []byte(clusterNameDefaults), nil
		}
		return []byte(demoValues100), nil
	})
	orch.SetChartSchemaFetcher(func(_ context.Context, _, _, version string) ([]byte, bool, error) {
		if version == "3.0.0" {
			return []byte(clusterNameSchema), true, nil
		}
		return nil, false, nil
	})
	return orch, gPath
}

func hasWarning(ws []string, want string) bool {
	for _, w := range ws {
		if w == want {
			return true
		}
	}
	return false
}

// The review's first probe: the chart's own defaults already break the rule
// (clusterName is empty), and the global file does not touch it. That is
// never the global file's fault, so no refusal. The warning says it was not
// checked, and why.
func TestUpgradeAddon_V4_AllClusters_SchemaValueSetPerCluster_IsNotRefused(t *testing.T) {
	git := newMockGitProvider()
	orch, gPath := seedClusterNameChart(t, git, "replicas: 2\n")
	cPath, _ := v4ClusterValuesPath("spoke-1", "demo")
	git.files[cPath] = []byte("clusterName: spoke-1\n")

	result, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "3.0.0"})
	if err != nil {
		t.Fatalf("a value the chart wants per cluster must not stop the upgrade: %v", err)
	}
	if len(git.prs) != 1 {
		t.Fatalf("want one pull request, got %d", len(git.prs))
	}
	want := ValuesSchemaSettingsNotCheckedWarning("demo", "3.0.0", gPath,
		[]string{"clusterName: length must be >= 1, but got 0"}, SchemaNotCheckedReasonChartDefaults)
	if !hasWarning(result.Warnings, want) {
		t.Errorf("warnings = %q\nwant %q", result.Warnings, want)
	}
}

// The global file itself sets clusterName to "", which breaks the rule. A
// per-cluster file (or extraHelmValues) sets it too, and Helm lays those
// over the global file, so Sharko cannot know: a warning, not a refusal.
// With nothing over it, the same file is refused.
func TestUpgradeAddon_V4_AllClusters_SchemaProblemSetAgainLater_IsNotRefused(t *testing.T) {
	global := "clusterName: \"\"\nreplicas: 2\n"

	t.Run("per-cluster file", func(t *testing.T) {
		git := newMockGitProvider()
		orch, gPath := seedClusterNameChart(t, git, global)
		// The chart's defaults pass here; only the global file breaks it.
		orch.SetChartDefaultsFetcher(func(context.Context, string, string, string) ([]byte, error) {
			return []byte("clusterName: x\nreplicas: 1\n"), nil
		})
		cPath, _ := v4ClusterValuesPath("spoke-1", "demo")
		git.files[cPath] = []byte("clusterName: spoke-1\n")
		result, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "3.0.0"})
		if err != nil {
			t.Fatalf("a setting a per-cluster file also sets must not stop the upgrade: %v", err)
		}
		want := ValuesSchemaSettingsNotCheckedWarning("demo", "3.0.0", gPath,
			[]string{"clusterName: length must be >= 1, but got 0"}, SchemaNotCheckedReasonLaterFiles([]string{cPath}))
		if !hasWarning(result.Warnings, want) {
			t.Errorf("warnings = %q\nwant %q", result.Warnings, want)
		}
	})

	t.Run("extraHelmValues", func(t *testing.T) {
		git := newMockGitProvider()
		orch, _ := seedClusterNameChart(t, git, global)
		orch.SetChartDefaultsFetcher(func(context.Context, string, string, string) ([]byte, error) {
			return []byte("clusterName: x\nreplicas: 1\n"), nil
		})
		git.files[config.AddonCatalogPath] = mustSaveCatalog(t, config.AddonCatalogSpec{
			Addons: map[string]config.AddonCatalogEntry{
				"demo": {RepoURL: demoRepo, Chart: "demo", Version: "1.0.0", Namespace: "demo",
					ExtraHelmValues: map[string]string{"clusterName": "prod"}},
			},
		})
		if _, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "3.0.0"}); err != nil {
			t.Fatalf("a setting extraHelmValues also sets must not stop the upgrade: %v", err)
		}
	})

	t.Run("nothing over it", func(t *testing.T) {
		git := newMockGitProvider()
		orch, _ := seedClusterNameChart(t, git, global)
		orch.SetChartDefaultsFetcher(func(context.Context, string, string, string) ([]byte, error) {
			return []byte("clusterName: x\nreplicas: 1\n"), nil
		})
		// A per-cluster file that sets something else does not help.
		cPath, _ := v4ClusterValuesPath("spoke-1", "demo")
		git.files[cPath] = []byte("replicas: 3\n")
		_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "3.0.0"})
		if !errors.Is(err, ErrUpgradeValuesRefusedBySchema) {
			t.Fatalf("want ErrUpgradeValuesRefusedBySchema, got %v", err)
		}
		if len(git.prs) != 0 {
			t.Errorf("no pull request may open, got %d", len(git.prs))
		}
	})

	t.Run("per-cluster files unreadable", func(t *testing.T) {
		git := newMockGitProvider()
		orch, gPath := seedClusterNameChart(t, git, global)
		orch.SetChartDefaultsFetcher(func(context.Context, string, string, string) ([]byte, error) {
			return []byte("clusterName: x\nreplicas: 1\n"), nil
		})
		orch.SetChartSchemaFetcher(func(_ context.Context, _, _, version string) ([]byte, bool, error) {
			if version == "3.0.0" {
				// Only after the upgrade has read the cluster files.
				git.listDirErr = errors.New("the Git host did not answer")
				return []byte(clusterNameSchema), true, nil
			}
			return nil, false, nil
		})
		result, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "3.0.0", DryRun: true})
		if err != nil {
			t.Fatalf("Sharko cannot know, so it must not refuse: %v", err)
		}
		want := ValuesSchemaSettingsNotCheckedWarning("demo", "3.0.0", gPath,
			[]string{"clusterName: length must be >= 1, but got 0"}, SchemaNotCheckedReasonLaterFilesUnread)
		if !hasWarning(result.Warnings, want) {
			t.Errorf("warnings = %q\nwant %q", result.Warnings, want)
		}
	})
}

// The review's second probe: Helm reads values as YAML 1.1, where `yes` is
// a boolean. `enabled: yes` against a boolean rule passes Helm, so it must
// pass Sharko.
func TestUpgradeAddon_V4_AllClusters_YesIsABoolean(t *testing.T) {
	git := newMockGitProvider()
	orch, gPath := seedDemoV4Repo(t, git)
	git.files[gPath] = []byte("metrics:\n  enabled: yes\npodmonitor:\n  enabled: on\n")
	if _, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "3.0.0"}); err != nil {
		t.Fatalf("Helm reads `yes` as true; the upgrade must not be refused: %v", err)
	}
	if len(git.prs) != 1 {
		t.Fatalf("want one pull request, got %d", len(git.prs))
	}
}

func TestCheckValuesAgainstChartSchema_ReadsYAMLLikeHelm(t *testing.T) {
	schema := []byte(`{"type":"object","properties":{"enabled":{"type":"boolean"},"m":{"type":"object"}}}`)
	check, err := checkValuesAgainstChartSchema(schema, []byte("enabled: false\nm:\n  a: 1\n"), []byte("enabled: yes\n"))
	if err != nil || len(check.fromFile) != 0 {
		t.Errorf("`yes` is a boolean to Helm: check=%+v err=%v", check, err)
	}
	// Helm never lets a value that is not a map replace a map of the
	// chart's defaults; it keeps the map.
	check, err = checkValuesAgainstChartSchema(schema, []byte("m:\n  a: 1\n"), []byte("m: text\n"))
	if err != nil || len(check.fromFile) != 0 {
		t.Errorf("a scalar does not replace a map in Helm: check=%+v err=%v", check, err)
	}
	// A real type problem the file brings in is still found.
	check, err = checkValuesAgainstChartSchema(schema, []byte("enabled: false\n"), []byte("enabled: maybe\n"))
	if err != nil || len(check.fromFile) != 1 || !strings.HasPrefix(check.fromFile[0].text, "enabled: ") {
		t.Errorf("check=%+v err=%v", check, err)
	}
}

func TestHelmParameterPath(t *testing.T) {
	for in, want := range map[string]string{
		"clusterName":           "clusterName",
		"a.b.c":                 "a/b/c",
		"tolerations[0].key":    "tolerations",
		"a.list[2]":             "a/list",
		`annotations.foo\.io/x`: "annotations/foo.io/x",
	} {
		if got := strings.Join(helmParameterPath(in), "/"); got != want {
			t.Errorf("helmParameterPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// ---- 2. the catalog edit door ----

func demoPR(t *testing.T, git *mockGitProvider) string {
	t.Helper()
	if len(git.prs) != 1 {
		t.Fatalf("want one pull request, got %d", len(git.prs))
	}
	return git.prs[0].Description
}

// Editing the version is an upgrade on all clusters: the settings nobody
// changed that the new chart no longer has are removed, and the pull
// request and the answer say which.
func TestEditCatalogEntry_VersionMove_RemovesSettingsLikeTheUpgrade(t *testing.T) {
	git := newMockGitProvider()
	orch, gPath := seedDemoV4Repo(t, git)
	v := "2.0.0"
	result, err := orch.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{Name: "demo", Version: &v})
	if err != nil {
		t.Fatalf("EditCatalogEntry: %v", err)
	}
	m := decodeValues(t, git.files[gPath])
	for _, gone := range []string{"metrics.targetPort", "metrics.path", "podmonitor.path", "legacy"} {
		if hasSetting(m, gone) {
			t.Errorf("%s is not in chart 2.0.0 and nobody changed it; it must be removed:\n%s", gone, git.files[gPath])
		}
	}
	if !strings.Contains(string(git.files[gPath]), "# Generated by Sharko from demo@2.0.0 on ") {
		t.Errorf("the header must name the new chart version:\n%s", git.files[gPath])
	}
	note := ValuesRemovedSettingsNote(gPath, "demo", "2.0.0", []string{"legacy", "metrics.path", "metrics.targetPort", "podmonitor.path"})
	if body := demoPR(t, git); !strings.Contains(body, note) {
		t.Errorf("the pull request body must list the removed settings.\nwant: %s\nbody:\n%s", note, body)
	}
	if !hasWarning(result.Warnings, note) {
		t.Errorf("the answer must carry the note too: %q", result.Warnings)
	}
}

// The review's probe: demo 1.0.0 -> 3.0.0 with a setting a person changed
// that chart 3.0.0's schema does not allow. The edit used to open a pull
// request that changed only catalog.yaml (a stuck cluster). Now it is
// refused like the upgrade, for a dry run too, and nothing is written.
func TestEditCatalogEntry_VersionMove_SchemaRefusal(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		git := newMockGitProvider()
		orch, gPath := seedDemoV4Repo(t, git)
		git.files[gPath] = []byte(strings.Replace(string(git.files[gPath]), "targetPort: http-metrics", "targetPort: 9402", 1))
		before, catalogBefore := string(git.files[gPath]), string(git.files[config.AddonCatalogPath])
		v := "3.0.0"
		_, err := orch.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{Name: "demo", Version: &v, DryRun: dryRun})
		if !errors.Is(err, ErrUpgradeValuesRefusedBySchema) {
			t.Fatalf("dryRun=%v: want ErrUpgradeValuesRefusedBySchema, got %v", dryRun, err)
		}
		if !strings.Contains(err.Error(), "metrics.targetPort") && !strings.Contains(err.Error(), "targetPort") {
			t.Errorf("dryRun=%v: the message must name the setting: %s", dryRun, err)
		}
		if len(git.prs) != 0 {
			t.Errorf("dryRun=%v: no pull request may open, got %d", dryRun, len(git.prs))
		}
		if string(git.files[gPath]) != before || string(git.files[config.AddonCatalogPath]) != catalogBefore {
			t.Errorf("dryRun=%v: nothing may be written", dryRun)
		}
	}
}

// demo 1.0.0 -> 3.0.0 with nothing changed: the settings move, the cleaned
// file passes chart 3.0.0's schema, and the pull request carries both files.
func TestEditCatalogEntry_VersionMove_CleanFilePassesSchema(t *testing.T) {
	git := newMockGitProvider()
	orch, gPath := seedDemoV4Repo(t, git)
	before := string(git.files[gPath])
	v := "3.0.0"
	if _, err := orch.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{Name: "demo", Version: &v}); err != nil {
		t.Fatalf("EditCatalogEntry: %v", err)
	}
	demoPR(t, git)
	if string(git.files[gPath]) == before {
		t.Error("the values file must follow the new chart in the same pull request")
	}
	if hasSetting(decodeValues(t, git.files[gPath]), "metrics.targetPort") {
		t.Error("metrics.targetPort is not in chart 3.0.0 and nobody changed it")
	}
}

// A lower version through the edit needs the same confirmation as the
// upgrade. A dry run only warns.
func TestEditCatalogEntry_Downgrade_NeedsConfirmation(t *testing.T) {
	git := newMockGitProvider()
	orch, _ := seedDemoV4Repo(t, git)
	v := "0.9.0"
	_, err := orch.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{Name: "demo", Version: &v})
	if !errors.Is(err, ErrUpgradeDowngradeNeedsConfirmation) {
		t.Fatalf("want ErrUpgradeDowngradeNeedsConfirmation, got %v", err)
	}
	if got, want := err.Error(), CatalogEditDowngradeNeedsConfirmationMessage("demo", "1.0.0", "0.9.0"); got != want {
		t.Errorf("message:\n got %s\nwant %s", got, want)
	}
	if !strings.Contains(err.Error(), `"confirm_downgrade": true`) {
		t.Errorf("the message must say how to confirm: %s", err)
	}
	if len(git.prs) != 0 {
		t.Fatalf("no pull request may open, got %d", len(git.prs))
	}

	preview, err := orch.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{Name: "demo", Version: &v, DryRun: true})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if want := UpgradeDowngradePreviewWarning("demo", "1.0.0", "0.9.0"); !hasWarning(preview.Warnings, want) {
		t.Errorf("preview warnings = %q, want %q", preview.Warnings, want)
	}

	if _, err := orch.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{Name: "demo", Version: &v, ConfirmDowngrade: true}); err != nil {
		t.Fatalf("confirmed downgrade: %v", err)
	}
	demoPR(t, git)

	// Going up needs no confirmation.
	git2 := newMockGitProvider()
	orch2, _ := seedDemoV4Repo(t, git2)
	up := "2.0.0"
	if _, err := orch2.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{Name: "demo", Version: &up}); err != nil {
		t.Fatalf("an upgrade through the edit: %v", err)
	}
}

// Adding an addon that is already in the catalog with another version moves
// the chart too: the same schema refusal, and the note in the pull request.
func TestAddToCatalog_VersionMove_RunsTheSchemaCheckAndNotes(t *testing.T) {
	git := newMockGitProvider()
	orch, gPath := seedDemoV4Repo(t, git)
	git.files[gPath] = []byte(strings.Replace(string(git.files[gPath]), "targetPort: http-metrics", "targetPort: 9402", 1))
	_, err := orch.AddToCatalog(context.Background(), AddToCatalogRequest{
		Addons: []CatalogAddonInput{{Name: "demo", RepoURL: demoRepo, Chart: "demo", Version: "3.0.0", Namespace: "demo"}},
	})
	if !errors.Is(err, ErrUpgradeValuesRefusedBySchema) {
		t.Fatalf("want ErrUpgradeValuesRefusedBySchema, got %v", err)
	}
	if len(git.prs) != 0 {
		t.Fatalf("no pull request may open, got %d", len(git.prs))
	}

	git2 := newMockGitProvider()
	orch2, gPath2 := seedDemoV4Repo(t, git2)
	res, err := orch2.AddToCatalog(context.Background(), AddToCatalogRequest{
		Addons: []CatalogAddonInput{{Name: "demo", RepoURL: demoRepo, Chart: "demo", Version: "2.0.0", Namespace: "demo"}},
	})
	if err != nil {
		t.Fatalf("AddToCatalog: %v", err)
	}
	note := ValuesRemovedSettingsNote(gPath2, "demo", "2.0.0", []string{"legacy", "metrics.path", "metrics.targetPort", "podmonitor.path"})
	if body := demoPR(t, git2); !strings.Contains(body, note) {
		t.Errorf("the pull request body must list the removed settings.\nwant: %s\nbody:\n%s", note, body)
	}
	if res.GitResult == nil || !hasWarning(res.GitResult.Warnings, note) {
		t.Errorf("the answer must carry the note too: %+v", res.GitResult)
	}
}
