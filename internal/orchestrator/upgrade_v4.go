// Package orchestrator — v4 subset upgrade (v4 Wave 2 Epic 7 Story 7.2).
//
// UpgradeAddonClustersV4 is the "one action, one PR" fleet-upgrade write:
// given an addon that is outdated on N of a fleet's M clusters, the caller
// picks exactly which of the N clusters to move, and Sharko writes ONE
// pull request that bumps the per-cluster version pin
// (cluster-addons/<cluster>.yaml, design doc §2.1's spec.addons.<name>.version)
// on those clusters only — every other cluster's file is untouched, so the
// diff is small and reviewable one block per cluster.
//
// This is deliberately narrower than UpgradeAddonGlobal/UpgradeAddonCluster
// (upgrade.go, the v3-format counterparts): those write the fleet-wide
// catalog default or a single cluster's override. This one is v4-only —
// there is no v3 equivalent of "pick a subset of clusters, one commit" —
// and it requires the addon to already be enabled on every selected
// cluster; it never enables an addon as a side effect of upgrading it.
package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/gitops"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/models"
)

// UpgradeAddonClustersV4Request is the input to UpgradeAddonClustersV4.
type UpgradeAddonClustersV4Request struct {
	Addon string `json:"addon"`
	// Clusters is the chosen subset to upgrade. Duplicates are dropped and
	// the set is sorted before writing, so the resulting PR diff and dry
	// run preview are deterministic regardless of request order.
	Clusters []string `json:"clusters"`
	// Version is the new pin, written identically to every selected
	// cluster's cluster-addons/<cluster>.yaml. Required and non-empty — this
	// endpoint always sets an explicit pin; use DisableAddonV4/
	// EnableAddonV4(version: nil) to remove a pin and fall back to the
	// catalog default.
	Version   string `json:"version"`
	DryRun    bool   `json:"dry_run,omitempty"`
	Yes       bool   `json:"yes"`
	AutoMerge *bool  `json:"auto_merge,omitempty"`
}

// clusterAddonsWrite is one cluster's before/after ClusterAddons file
// content, computed before any git write so DryRun and the real commit
// share identical diff-building logic.
type clusterAddonsWrite struct {
	cluster  string
	path     string
	existing []byte
	updated  []byte
}

// UpgradeAddonClustersV4 bumps req.Addon's version pin to req.Version on
// exactly req.Clusters, in a single PR. All-or-nothing: every selected
// cluster is validated (file exists, addon present and enabled) BEFORE any
// git write, so a bad cluster name in the middle of a large selection never
// leaves a partial PR — the same "sharpened pipeline" stance
// EnableAddonV4/addon_ops_v4.go established for the rest of the v4 write
// surface.
func (o *Orchestrator) UpgradeAddonClustersV4(ctx context.Context, req UpgradeAddonClustersV4Request) (*GitResult, error) {
	if req.Addon == "" {
		return nil, newUserFacingError(ErrUpgradeRequestInvalid, "addon name is required")
	}
	req.Version = strings.TrimSpace(req.Version)
	if req.Version == "" {
		return nil, newUserFacingError(ErrUpgradeRequestInvalid, "version is required")
	}

	clusters := dedupSortedClusters(req.Clusters)
	if len(clusters) == 0 {
		return nil, newUserFacingError(ErrUpgradeRequestInvalid, "at least one cluster is required")
	}

	// Same half-converted-repo refusal as EnableAddonV4 (review F4).
	if err := o.refuseOnMixedLayout(ctx); err != nil {
		return nil, err
	}

	// The catalog entry says where the chart lives and which version a
	// cluster with no pin of its own runs. An addon that is switched on
	// somewhere but missing from catalog.yaml (a hand edit) still upgrades
	// the way it always did; only the checks that need the entry are
	// skipped for it.
	//
	// "Missing from catalog.yaml" means exactly that: Sharko read the file
	// and the addon is not in it. A catalog Sharko could NOT read (Git did
	// not answer, or the file is broken) says nothing about the addon, so
	// it stops the upgrade instead of letting an unchecked version through.
	entry, entryErr := o.catalogAddonForV4(ctx, req.Addon)
	if entryErr != nil && !errors.Is(entryErr, ErrV4AddonNotInCatalog) {
		if errors.Is(entryErr, ErrCatalogFileEmpty) {
			return nil, entryErr
		}
		logging.LoggerFromContext(ctx).Warn("cluster upgrade: could not read the catalog", "addon", req.Addon, "error", entryErr)
		return nil, newUserFacingError(ErrUpgradeCatalogUnreadable, UpgradeCatalogUnreadableMessage(req.Addon, req.Version))
	}
	inCatalog := entryErr == nil

	type chosenCluster struct {
		cluster, path string
		existing      []byte
	}
	chosen := make([]chosenCluster, 0, len(clusters))
	// currentVersions holds the version each chosen cluster runs today.
	currentVersions := make(map[string]string, len(clusters))
	for _, cluster := range clusters {
		clusterPath, err := v4ClusterAddonsPath(cluster)
		if err != nil {
			return nil, newUserFacingError(ErrUpgradeRequestInvalid, err.Error())
		}
		existing, ok := o.readFileIfExists(ctx, clusterPath)
		if !ok {
			return nil, newUserFacingError(ErrUpgradeRequestInvalid,
				fmt.Sprintf("cluster %q has no assignment file at %s — nothing to upgrade", cluster, clusterPath))
		}
		spec, err := models.LoadClusterAddons(existing)
		if err != nil {
			logging.LoggerFromContext(ctx).Warn("cluster upgrade: a cluster file is not valid", "addon", req.Addon, "path", clusterPath, "error", err)
			return nil, newUserFacingError(ErrUpgradeClusterFileInvalid, UpgradeClusterFileInvalidMessage(clusterPath, req.Addon))
		}
		addonEntry, hasAddon := spec.Addons[req.Addon]
		if !hasAddon || !addonEntry.Enabled {
			return nil, newUserFacingError(ErrUpgradeRequestInvalid,
				fmt.Sprintf("addon %q is not enabled on cluster %q — enable it there first", req.Addon, cluster))
		}
		current := addonEntry.Version
		if current == "" && inCatalog {
			current = entry.Version
		}
		currentVersions[cluster] = current
		chosen = append(chosen, chosenCluster{cluster: cluster, path: clusterPath, existing: existing})
	}

	var warnings, notes []string
	var sharedWrite *clusterAddonsWrite
	if inCatalog {
		// Every chosen cluster already runs this version: there is no
		// change to make, and an empty pull request helps nobody.
		allSame := true
		for _, cluster := range clusters {
			if !sameChartVersion(currentVersions[cluster], req.Version) {
				allSame = false
				break
			}
		}
		if allSame {
			// Named the way the cluster file spells it ("v6.9.0" and
			// "6.9.0" are one version).
			return nil, newUserFacingError(ErrUpgradeNothingToDo, UpgradeClustersNothingToDoMessage(req.Addon, currentVersions[clusters[0]], clusters))
		}

		// The version has to exist before anything is written, and the pin
		// written is the version as the chart repository spells it.
		resolved, err := o.checkChartVersion(ctx, req.Addon, entry.RepoURL, entry.Chart, req.Version)
		if err != nil {
			return nil, err
		}
		req.Version = resolved

		spec, specErr := o.readCatalog(ctx)
		catEntry, found := spec.Addons[req.Addon]
		if specErr != nil || !found {
			logging.LoggerFromContext(ctx).Warn("cluster upgrade: could not read the catalog entry", "addon", req.Addon, "error", specErr)
			return nil, newUserFacingError(ErrUpgradeCatalogUnreadable, UpgradeCatalogUnreadableMessage(req.Addon, req.Version))
		}
		shared, err := o.sharedValuesStep(ctx, req.Addon, catEntry, currentVersions, req.Version)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, shared.warnings...)
		notes = shared.notes
		sharedWrite = shared.write
	}

	writes := make([]clusterAddonsWrite, 0, len(chosen))
	for _, c := range chosen {
		version := req.Version
		updated, err := gitops.SetClusterAddonsAddon(c.existing, c.cluster, req.Addon, true, &version, nil)
		if err != nil {
			return nil, fmt.Errorf("updating %s: %w", c.path, err)
		}
		writes = append(writes, clusterAddonsWrite{cluster: c.cluster, path: c.path, existing: c.existing, updated: updated})
	}
	// The shared values file, when removing the settings the new chart no
	// longer has changed it, goes in the same pull request.
	if sharedWrite != nil {
		writes = append(writes, *sharedWrite)
	}

	verb := "Upgrade"
	if allClustersGoDown(currentVersions, req.Version) {
		verb = "Downgrade"
	}
	title := fmt.Sprintf("%s %s to %s on %s", verb, req.Addon, req.Version, pluralCount(len(clusters), "cluster", "clusters"))
	// One text for the preview title, the commit message and the real pull
	// request title, so the preview never promises a different title.
	operation := fmt.Sprintf("%s addon %s to %s on clusters %s", strings.ToLower(verb), req.Addon, req.Version, strings.Join(clusters, ", "))

	if req.DryRun {
		previews := make([]FilePreview, 0, len(writes))
		for _, w := range writes {
			previews = append(previews, FilePreview{
				Path:   w.path,
				Action: "update",
				Diff:   o.buildFileDiff(w.path, w.existing, w.updated, "update"),
			})
		}
		return &GitResult{
			DryRun: &DryRunResult{
				EffectiveAddons: []string{req.Addon},
				FilesToWrite:    previews,
				PRTitle:         o.gitops.CommitPrefix + " " + operation,
				SecretsToCreate: []string{},
			},
			Warnings: warnings,
			Notes:    notes,
		}, nil
	}

	if !req.Yes {
		return nil, &ownWordsError{msg: "confirmation required: set yes: true in request body"}
	}

	files := make(map[string][]byte, len(writes))
	for _, w := range writes {
		files[w.path] = w.updated
	}

	// Cluster left "" on the tracked PR metadata (like UpgradeAddons'
	// multi-addon batch) because this PR spans multiple clusters — Addon
	// plus the PR body/title already disambiguate which upgrade this is.
	// One cluster is named, so the cluster page can show its pending PR.
	metaCluster := ""
	if len(clusters) == 1 {
		metaCluster = clusters[0]
	}
	meta := o.prMeta(req.AutoMerge, "addon-upgrade", title, metaCluster, req.Addon)
	meta.Notes = append(append([]string{}, notes...), warnings...)
	gitResult, err := o.commitChangesWithMeta(ctx, files, nil, operation, meta)
	if err != nil {
		return nil, fmt.Errorf("committing subset upgrade: %w", err)
	}
	gitResult.Warnings = append(gitResult.Warnings, warnings...)
	gitResult.Notes = append(gitResult.Notes, notes...)
	return gitResult, nil
}

// ErrUpgradeCatalogUnreadable marks an upgrade stopped because catalog.yaml
// could not be read (Git did not answer, or the file is broken). On a
// some-clusters upgrade the version could not be checked; on an all-clusters
// upgrade the version to change is in that file.
var ErrUpgradeCatalogUnreadable = errors.New("catalog could not be read")

// UpgradeCatalogUnreadableMessage is the sentence for
// ErrUpgradeCatalogUnreadable on a some-clusters upgrade.
func UpgradeCatalogUnreadableMessage(addon, version string) string {
	return fmt.Sprintf(
		"Sharko could not read catalog.yaml, so it could not check that version %s of %s exists. Nothing was changed. Check that catalog.yaml is in Git and is valid, and that Sharko can reach your Git host, then try again.",
		version, addon)
}

// UpgradeAllCatalogUnreadableMessage is the sentence for
// ErrUpgradeCatalogUnreadable on an all-clusters upgrade, which changes the
// version in catalog.yaml itself (PRE-UP-5). It used to answer with the raw
// "reading catalog.yaml: <parser error>".
func UpgradeAllCatalogUnreadableMessage(upgrades []UpgradeAddonV4Request) string {
	items := make([]string, 0, len(upgrades))
	for _, u := range upgrades {
		items = append(items, fmt.Sprintf("%s to %s", u.Addon, strings.TrimSpace(u.Version)))
	}
	return fmt.Sprintf(
		"Sharko could not read catalog.yaml, so it did not upgrade %s. Nothing was changed. Check that catalog.yaml is in Git and is valid, and that Sharko can reach your Git host, then try again.",
		joinWithAnd(items))
}

// ErrUpgradeClusterFileInvalid marks an upgrade stopped because one of the
// cluster files it has to read is not a valid cluster file. The person has
// to fix that file in Git; the parser's own words stay in the log.
var ErrUpgradeClusterFileInvalid = errors.New("a cluster file is not valid")

// UpgradeClusterFileInvalidMessage is the sentence for
// ErrUpgradeClusterFileInvalid.
func UpgradeClusterFileInvalidMessage(path, addon string) string {
	return fmt.Sprintf(
		"%s is not a valid cluster file, so Sharko did not upgrade %s. Nothing was changed. Fix that file in Git, then try again.",
		path, addon)
}

// UpgradeClustersNothingToDoMessage is said when every chosen cluster already
// runs the asked-for version.
func UpgradeClustersNothingToDoMessage(addon, version string, clusters []string) string {
	if len(clusters) == 1 {
		return fmt.Sprintf("%s is already on version %s on %s. Nothing to change.", addon, version, clusters[0])
	}
	return fmt.Sprintf("%s is already on version %s on every chosen cluster. Nothing to change.", addon, version)
}

// allClustersGoDown reports whether the change lowers the version on every
// chosen cluster — the only case the pull request is called a downgrade.
func allClustersGoDown(current map[string]string, target string) bool {
	if len(current) == 0 {
		return false
	}
	for _, cur := range current {
		cmp, ok := compareChartVersions(target, cur)
		if !ok || cmp >= 0 {
			return false
		}
	}
	return true
}

// sharedValuesResult is what sharedValuesStep hands back.
type sharedValuesResult struct {
	warnings []string
	// notes name the settings Sharko took out of the shared file.
	notes []string
	// write is the shared values file with those settings removed; nil when
	// the file stays as it is.
	write *clusterAddonsWrite
}

// sharedValuesStep covers what a some-clusters upgrade does to
// values/global/<addon>.yaml, which EVERY cluster shares, so it cannot follow
// the new chart's defaults while other clusters still run the old chart.
//
//   - When that file still sets one of the old chart's defaults (the image
//     tag is the usual one), the chosen clusters get the new chart with the
//     OLD setting. Sharko says so in a warning.
//   - Settings the new chart no longer has are handled by the same code as an
//     all-clusters upgrade (dropRemovedChartSettings). Dropping one is safe
//     for the clusters that stay on the old chart ONLY when its value is the
//     old chart's own default, which is what "nobody changed it" means: those
//     clusters then get exactly that value from the old chart. A setting a
//     person changed stays and is named. In a file a person wrote nothing is
//     removed.
//   - The resulting file is checked against the new chart's
//     values.schema.json (checkUpgradedValuesSchema). A refusal is the one
//     error returned: no pull request is opened.
func (o *Orchestrator) sharedValuesStep(ctx context.Context, addon string, entry config.AddonCatalogEntry, currentVersions map[string]string, target string) (sharedValuesResult, error) {
	var res sharedValuesResult
	if o.chartDefaultsFn == nil {
		return res, nil
	}
	gPath, err := v4GlobalValuesPath(addon)
	if err != nil {
		return res, nil
	}
	global, exists, readErr := o.readFileForRewrite(ctx, gPath)
	if readErr != nil {
		logging.LoggerFromContext(ctx).Warn("cluster upgrade: could not read the shared values file", "addon", addon, "path", gPath, "error", readErr)
		res.warnings = []string{ValuesNotComparedWarning(addon, gPath)}
		return res, nil
	}
	if !exists || yamlDocRoot(global) == nil {
		return res, nil
	}
	newDefaults, err := o.chartDefaultsFn(ctx, entry.RepoURL, entry.Chart, target)
	if err != nil {
		res.warnings = []string{ValuesNotComparedWarning(addon, gPath)}
		return res, nil
	}
	// One comparison per distinct version the chosen clusters run today.
	var olds []string
	seen := map[string]bool{}
	byPath := map[string]KeptDefault{}
	for _, cur := range currentVersions {
		if cur == "" || sameChartVersion(cur, target) || seen[cur] {
			continue
		}
		seen[cur] = true
		oldDefaults, oldErr := o.chartDefaultsFn(ctx, entry.RepoURL, entry.Chart, cur)
		if oldErr != nil {
			res.warnings = []string{ValuesNotComparedWarning(addon, gPath)}
			return res, nil
		}
		olds = append(olds, cur)
		for _, k := range staleDefaultsReport(global, oldDefaults, newDefaults) {
			byPath[k.Path] = k
		}
	}
	if len(byPath) > 0 {
		kept := make([]KeptDefault, 0, len(byPath))
		for _, k := range byPath {
			kept = append(kept, k)
		}
		sort.Slice(kept, func(i, j int) bool { return kept[i].Path < kept[j].Path })
		res.warnings = append(res.warnings, SharedValuesKeepOldDefaultsWarning(gPath, addon, kept))
	}

	// Settings the new chart no longer has. The reference for "nobody
	// changed it" is the chart the file was made from (its header, or the
	// catalog's version), as in an all-clusters upgrade.
	state := &upgradeV4State{chosenClusters: true}
	header := ParseSmartValuesHeader(global)
	baseVersion := FollowDefaultsBaseVersion(global, entry.Version)
	baseDefaults, baseErr := o.chartDefaultsFn(ctx, entry.RepoURL, entry.Chart, baseVersion)
	if baseErr != nil {
		res.warnings = append(res.warnings, ValuesNotComparedWarning(addon, gPath))
		return res, nil
	}
	updated := global
	if !header.Managed {
		if gone := removedSettingsReport(global, baseDefaults, newDefaults); len(gone) > 0 {
			state.warnings = append(state.warnings, ValuesRemovedSettingsKeptWarning(gPath, addon, target, gone, false))
		}
	} else {
		removed := dropRemovedChartSettings(global, baseDefaults, newDefaults)
		// Every cluster that stays on its current version shares this file.
		// A setting is removed only when it is also that version's own
		// default (or that chart does not have it): every cluster's pin,
		// the catalog's version (a cluster with no pin follows it), and
		// the version the file was made from. A cluster file or a chart
		// that cannot be read removes nothing.
		if len(removed.Dropped) > 0 {
			pins, pinPath, pinErr := o.pinnedVersionsOfAddon(ctx, addon, nil)
			if pinErr != nil {
				logging.LoggerFromContext(ctx).Warn("cluster upgrade: could not read the cluster files to check what removing settings would change", "addon", addon, "path", pinPath, "error", pinErr)
				removed = keepRemovedSettings(global, removed)
			} else {
				removed = o.keepSettingsOtherVersionsNeed(ctx, entry, global, removed, append(append(pins, entry.Version, baseVersion), olds...), target)
			}
		}
		if len(removed.Dropped) > 0 {
			state.prNotes = append(state.prNotes, ValuesRemovedSettingsNote(gPath, addon, target, removed.Dropped))
		}
		if len(removed.Changed) > 0 {
			state.warnings = append(state.warnings, ValuesRemovedSettingsKeptWarning(gPath, addon, target, removed.Changed, true))
		}
		if len(removed.NotDropped) > 0 {
			state.warnings = append(state.warnings, ValuesRemovedSettingsNotDroppedWarning(gPath, addon, target, removed.NotDropped))
		}
		updated = removed.File
	}

	if err := o.checkUpgradedValuesSchema(ctx, state, addon, entry, target, gPath, newDefaults, updated); err != nil {
		return res, err
	}
	res.warnings = append(res.warnings, state.warnings...)
	res.notes = state.prNotes
	if !bytes.Equal(updated, global) {
		res.write = &clusterAddonsWrite{path: gPath, existing: global, updated: updated}
	}
	return res, nil
}

// SharedValuesKeepOldDefaultsWarning is the sentence for sharedValuesWarnings.
func SharedValuesKeepOldDefaultsWarning(valuesPath, addon string, kept []KeptDefault) string {
	const maxListed = 5
	parts := make([]string, 0, maxListed)
	for i, k := range kept {
		if i == maxListed {
			break
		}
		parts = append(parts, fmt.Sprintf("%s (%s, new chart default %s)", k.Path, k.Old, k.New))
	}
	more := ""
	if len(kept) > maxListed {
		more = fmt.Sprintf(" and %d more", len(kept)-maxListed)
	}
	return fmt.Sprintf(
		"%s is shared by every cluster and still sets the old chart's value for: %s%s. The chosen clusters get the new chart but keep these old values. To move them too, upgrade %s for all clusters, or set them in the cluster's own values file.",
		valuesPath, strings.Join(parts, ", "), more, addon)
}

// dedupSortedClusters drops empty/duplicate entries and sorts the rest, so
// the resulting file-write set and PR diff never depend on request order or
// accidental repeats.
func dedupSortedClusters(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, c := range in {
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}
