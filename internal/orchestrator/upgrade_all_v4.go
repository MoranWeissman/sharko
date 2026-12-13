// Package orchestrator — "upgrade this addon for all clusters" on a v4 repo.
//
// WHY THIS FILE EXISTS (pre-release walk 4). The main Upgrade button, the
// `sharko upgrade-addon` command and POST /addons/{name}/upgrade all ended in
// "operation not supported on a v4 repo". The only upgrade that worked wrote
// a version pin into each chosen cluster's file and left catalog.yaml on the
// old version — so after a fleet-wide upgrade every screen compared the
// clusters with a catalog that never moved, called them "behind", and offered
// "Downgrade".
//
// WHAT AN ALL-CLUSTERS UPGRADE IS, on a v4 repo. One pull request that:
//
//  1. sets the addon's version in catalog.yaml — the version every cluster
//     without its own pin runs;
//  2. removes the addon's own version pin from every cluster that has it
//     switched on, so "all clusters" really means all of them, and a cluster
//     that was moved ahead earlier does not stay behind on its old pin. One
//     exception: a cluster whose own pin is NEWER than the version asked
//     for keeps it, and is named in a warning — an upgrade never moves a
//     cluster down;
//  3. moves the settings in values/global/<addon>.yaml that are still the old
//     chart's defaults to the new chart's defaults (values_follow_defaults.go)
//     — only in a file Sharko generated, and never a setting a person changed.
//
// A cluster where the addon is switched off is not touched.
//
// The one-cluster and some-clusters upgrade stays UpgradeAddonClustersV4
// (upgrade_v4.go): it writes a pin into those clusters' files and leaves the
// catalog alone, which is what "move these clusters ahead of the rest" means.
package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/MoranWeissman/sharko/internal/catalog"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/gitops"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/models"
	"gopkg.in/yaml.v3"
)

// ErrUpgradeNothingToDo marks an upgrade that would change nothing: the
// catalog is already on that version and no cluster has its own pin. A
// 400-class answer — there is no pull request to open.
var ErrUpgradeNothingToDo = errors.New("nothing to upgrade")

// UpgradeNothingToDoMessage is the sentence for ErrUpgradeNothingToDo.
func UpgradeNothingToDoMessage(addon, version string) string {
	return fmt.Sprintf("%s is already on version %s on every cluster. Nothing to change.", addon, version)
}

// UpgradeNothingToDoClustersAheadMessage is the sentence for
// ErrUpgradeNothingToDo when every cluster is on version except the named
// ones, which run something newer. "On every cluster" would not be true.
func UpgradeNothingToDoClustersAheadMessage(addon, version string, ahead []string) string {
	verb := "runs"
	if len(ahead) > 1 {
		verb = "run"
	}
	return fmt.Sprintf(
		"%s is already on version %s on every cluster except %s, which %s a newer version. An upgrade for all clusters never moves a cluster down, so there is nothing to change.",
		addon, version, joinWithAnd(ahead), verb)
}

// joinWithAnd joins names as a person would say them: "a", "a and b",
// "a, b and c".
func joinWithAnd(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// yamlFileHasNoDocument reports whether data is empty, comments only, or a
// bare "---" / null document: a file that says nothing. A file that does not
// parse is NOT empty — that is a real problem and is reported as one.
func yamlFileHasNoDocument(data []byte) bool {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return false
	}
	if doc.Kind == 0 {
		return true
	}
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 &&
		doc.Content[0].Kind == yaml.ScalarNode && doc.Content[0].Tag == "!!null" {
		return true
	}
	return doc.Kind == yaml.DocumentNode && len(doc.Content) == 0
}

// ErrUpgradeRequestInvalid marks a request Sharko cannot act on as written
// (no version, no cluster, an addon that is not switched on there). The
// caller's mistake — a 400-class answer, never "bad gateway".
var ErrUpgradeRequestInvalid = errors.New("upgrade request cannot be done as written")

// UpgradeAddonV4Request is the input to UpgradeAddonsV4: one addon, one
// version, for all clusters.
type UpgradeAddonV4Request struct {
	Addon   string
	Version string
	// AllowDowngrade is the person's confirmation that a version LOWER
	// than the catalog's is meant. Without it such a request is refused
	// (ErrUpgradeDowngradeNeedsConfirmation); a dry run only warns.
	AllowDowngrade bool
}

// ErrUpgradeDowngradeNeedsConfirmation marks an all-clusters upgrade to a
// version lower than the catalog's, sent without the downgrade
// confirmation. A 400-class answer: the caller confirms and sends it again.
//
// Why (launch readiness walk R2, D4): the docs' own example
// (`upgrade-addon cert-manager --version 1.15.0`) is a downgrade on a fresh
// catalog, and the command just did it, while the UI asks for a typed
// DOWNGRADE before the same change.
var ErrUpgradeDowngradeNeedsConfirmation = errors.New("a downgrade needs confirmation")

// UpgradeDowngradeNeedsConfirmationMessage is the sentence for
// ErrUpgradeDowngradeNeedsConfirmation.
func UpgradeDowngradeNeedsConfirmationMessage(addon, catalogVersion, version string) string {
	return fmt.Sprintf(
		"%s %s is lower than the version in your catalog (%s), so this would move every cluster that follows the catalog down. Sharko did not open a pull request. Helm values may not work with an older chart. To go down on purpose, confirm the downgrade: type DOWNGRADE when Sharko asks, or add --allow-downgrade to the sharko command.",
		addon, version, catalogVersion)
}

// UpgradeDowngradePreviewWarning is said by a dry run of a downgrade, so the
// preview does not look like a plain upgrade.
func UpgradeDowngradePreviewWarning(addon, catalogVersion, version string) string {
	return fmt.Sprintf(
		"This is a downgrade: %s goes from %s down to %s on every cluster that follows the catalog. The real run asks you to confirm it.",
		addon, catalogVersion, version)
}

// upgradeV4State is the set of files an all-clusters upgrade works on. It is
// read once and then edited in memory, so several addons upgraded in one
// request (the batch) build on each other's edits and still end in ONE pull
// request.
type upgradeV4State struct {
	catalogOriginal []byte
	catalogBody     []byte
	spec            config.AddonCatalogSpec
	reformatted     bool

	// clusterFiles holds every cluster-addons/<cluster>.yaml, original and
	// current bytes, keyed by path.
	clusterOriginal map[string][]byte
	clusterCurrent  map[string][]byte
	clusterNames    map[string]string // path -> cluster name

	valuesOriginal map[string][]byte
	valuesCurrent  map[string][]byte

	warnings []string
	// chosenClusters is set by an upgrade of chosen clusters: only the
	// refusal sentence differs.
	chosenClusters bool
	// prNotes are sentences only the pull request body carries (the
	// settings an upgrade removed from a values file). Warnings are added
	// to the body as well.
	prNotes []string
	// perAddon is filled as each addon is planned; used for titles.
	planned []plannedUpgrade
}

type plannedUpgrade struct {
	addon      string
	oldVersion string
	newVersion string
	unpinned   []string // clusters whose own pin was removed
}

// UpgradeAddonsV4 upgrades one or more addons for ALL clusters in a single
// pull request. dryRun returns the exact files and diffs the pull request
// would carry and writes nothing.
func (o *Orchestrator) UpgradeAddonsV4(ctx context.Context, reqs []UpgradeAddonV4Request, dryRun bool, autoMerge *bool) (*GitResult, error) {
	if len(reqs) == 0 {
		return nil, newUserFacingError(ErrUpgradeRequestInvalid, "name at least one addon to upgrade")
	}
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].Addon < reqs[j].Addon })
	seen := map[string]bool{}
	for _, r := range reqs {
		if r.Addon == "" {
			return nil, newUserFacingError(ErrUpgradeRequestInvalid, "addon name is required")
		}
		if err := checkV4PathSegment("addon", r.Addon); err != nil {
			return nil, newUserFacingError(ErrUpgradeRequestInvalid, err.Error())
		}
		if strings.TrimSpace(r.Version) == "" {
			return nil, newUserFacingError(ErrUpgradeRequestInvalid, fmt.Sprintf("a version is required for %s", r.Addon))
		}
		if seen[r.Addon] {
			return nil, newUserFacingError(ErrUpgradeRequestInvalid, fmt.Sprintf("%s is listed twice", r.Addon))
		}
		seen[r.Addon] = true
	}

	if err := o.refuseOnMixedLayout(ctx); err != nil {
		return nil, err
	}

	state, err := o.loadUpgradeV4State(ctx, reqs)
	if err != nil {
		return nil, err
	}
	for _, r := range reqs {
		if err := o.planUpgradeAddonV4(ctx, state, r.Addon, strings.TrimSpace(r.Version), r.AllowDowngrade, dryRun); err != nil {
			return nil, err
		}
	}

	if state.reformatted {
		state.warnings = append(state.warnings, CatalogRewriteNote)
	}

	title := upgradeAllTitle(state.planned)

	// Every changed file, in a fixed order: catalog, cluster files, values.
	type change struct {
		path     string
		old, new []byte
	}
	var changes []change
	if !bytes.Equal(state.catalogOriginal, state.catalogBody) {
		changes = append(changes, change{config.AddonCatalogPath, state.catalogOriginal, state.catalogBody})
	}
	for _, p := range sortedByteMapKeys(state.clusterCurrent) {
		if !bytes.Equal(state.clusterOriginal[p], state.clusterCurrent[p]) {
			changes = append(changes, change{p, state.clusterOriginal[p], state.clusterCurrent[p]})
		}
	}
	for _, p := range sortedByteMapKeys(state.valuesCurrent) {
		if !bytes.Equal(state.valuesOriginal[p], state.valuesCurrent[p]) {
			changes = append(changes, change{p, state.valuesOriginal[p], state.valuesCurrent[p]})
		}
	}

	if dryRun {
		previews := make([]FilePreview, 0, len(changes))
		effective := make([]string, 0, len(state.planned))
		for _, c := range changes {
			previews = append(previews, FilePreview{Path: c.path, Action: "update", Diff: o.buildFileDiff(c.path, c.old, c.new, "update")})
		}
		for _, p := range state.planned {
			effective = append(effective, p.addon)
		}
		return &GitResult{
			DryRun: &DryRunResult{
				EffectiveAddons: effective,
				FilesToWrite:    previews,
				PRTitle:         o.gitops.CommitPrefix + " " + upgradeAllOperation(state.planned),
				SecretsToCreate: []string{},
			},
			Warnings: state.warnings,
			Notes:    state.prNotes,
		}, nil
	}

	files := make(map[string][]byte, len(changes))
	for _, c := range changes {
		files[c.path] = c.new
	}
	addonForMeta := ""
	if len(state.planned) == 1 {
		addonForMeta = state.planned[0].addon
	}
	meta := o.prMeta(autoMerge, "addon-upgrade", title, "", addonForMeta)
	meta.Notes = append(append([]string{}, state.prNotes...), state.warnings...)
	gitResult, err := o.commitChangesWithMeta(ctx, files, nil, upgradeAllOperation(state.planned), meta)
	if err != nil {
		return nil, fmt.Errorf("committing the upgrade to Git: %w", err)
	}
	gitResult.Warnings = append(gitResult.Warnings, state.warnings...)
	gitResult.Notes = append(gitResult.Notes, state.prNotes...)
	return gitResult, nil
}

// loadUpgradeV4State reads catalog.yaml and every cluster-addons file. Fail
// closed: these files are rewritten, so a read that fails stops the upgrade
// rather than rewriting a file from nothing.
//
// A catalog.yaml that Git did not hand over, or that does not parse, stops
// the upgrade with one plain sentence and 502 catalog_unreadable, the same
// as the one-cluster upgrade (PRE-UP-5). The real reason goes to the log.
func (o *Orchestrator) loadUpgradeV4State(ctx context.Context, reqs []UpgradeAddonV4Request) (*upgradeV4State, error) {
	existingCatalog, catalogExists, err := o.readFileForRewrite(ctx, config.AddonCatalogPath)
	if err != nil {
		logging.LoggerFromContext(ctx).Warn("all-clusters upgrade: could not read the catalog from Git", "error", err)
		return nil, newUserFacingError(ErrUpgradeCatalogUnreadable, UpgradeAllCatalogUnreadableMessage(reqs))
	}
	if catalogExists && len(bytes.TrimSpace(existingCatalog)) == 0 {
		return nil, CatalogFileEmptyError()
	}
	spec, err := parseCatalogBody(existingCatalog)
	if err != nil {
		logging.LoggerFromContext(ctx).Warn("all-clusters upgrade: the catalog does not parse", "error", err)
		return nil, newUserFacingError(ErrUpgradeCatalogUnreadable, UpgradeAllCatalogUnreadableMessage(reqs))
	}
	if spec.Addons == nil {
		spec.Addons = make(map[string]config.AddonCatalogEntry)
	}
	state := &upgradeV4State{
		catalogOriginal: existingCatalog,
		catalogBody:     existingCatalog,
		spec:            spec,
		clusterOriginal: map[string][]byte{},
		clusterCurrent:  map[string][]byte{},
		clusterNames:    map[string]string{},
		valuesOriginal:  map[string][]byte{},
		valuesCurrent:   map[string][]byte{},
	}

	entries, err := o.git.ListDirectory(ctx, V4ClustersDir, o.gitops.BaseBranch)
	if err != nil {
		if errors.Is(err, gitprovider.ErrFileNotFound) {
			return state, nil
		}
		return nil, fmt.Errorf("could not list %s, so Sharko stopped before changing any version: %w", V4ClustersDir, err)
	}
	for _, name := range entries {
		if !strings.HasSuffix(name, ".yaml") {
			continue
		}
		p := path.Join(V4ClustersDir, name)
		data, exists, readErr := o.readFileForRewrite(ctx, p)
		if readErr != nil {
			return nil, readErr
		}
		if !exists {
			continue
		}
		state.clusterOriginal[p] = data
		state.clusterCurrent[p] = data
		state.clusterNames[p] = strings.TrimSuffix(name, ".yaml")
	}
	return state, nil
}

// planUpgradeAddonV4 applies one addon's all-clusters upgrade to state.
func (o *Orchestrator) planUpgradeAddonV4(ctx context.Context, state *upgradeV4State, addon, version string, allowDowngrade, dryRun bool) error {
	entry, ok := state.spec.Addons[addon]
	if !ok {
		return fmt.Errorf("%w: %s is not in your catalog — add it first", ErrV4AddonNotInCatalog, addon)
	}
	oldVersion := entry.Version

	// Which clusters carry their own pin for this addon while it is on?
	//
	// A cluster whose own pin is NEWER than the version asked for keeps it.
	// "Upgrade all clusters to 6.8.0" must not quietly move a cluster that
	// somebody already put on 6.9.0 back down; that cluster is named in a
	// warning instead. Going down on purpose is still possible: the
	// some-clusters upgrade does it behind a typed confirmation.
	type pinned struct{ path, cluster string }
	var pins []pinned
	var keptAhead []string
	for _, p := range sortedByteMapKeys(state.clusterCurrent) {
		if yamlFileHasNoDocument(state.clusterCurrent[p]) {
			// An empty or comments-only cluster file has no addon switched
			// on, so it has nothing to upgrade. It used to stop the upgrade
			// of this addon for EVERY cluster with "not a Sharko document".
			// A file that is broken is still a hard stop below.
			continue
		}
		spec, err := models.LoadClusterAddons(state.clusterCurrent[p])
		if err != nil {
			logging.LoggerFromContext(ctx).Warn("all-clusters upgrade: a cluster file is not valid", "addon", addon, "path", p, "error", err)
			return newUserFacingError(ErrUpgradeClusterFileInvalid, UpgradeClusterFileInvalidMessage(p, addon))
		}
		a, has := spec.Addons[addon]
		if !has || !a.Enabled || a.Version == "" {
			continue
		}
		if cmp, ok := compareChartVersions(a.Version, version); ok && cmp > 0 {
			keptAhead = append(keptAhead, fmt.Sprintf("%s (%s)", state.clusterNames[p], a.Version))
			continue
		}
		pins = append(pins, pinned{path: p, cluster: state.clusterNames[p]})
	}

	// "v6.8.0" and "6.8.0" are one version. The sentence names it the way
	// catalog.yaml spells it.
	if sameChartVersion(oldVersion, version) && len(pins) == 0 {
		if len(keptAhead) > 0 {
			// Not "every cluster": some run a newer version, and an
			// upgrade for all clusters never moves them down.
			return newUserFacingError(ErrUpgradeNothingToDo, UpgradeNothingToDoClustersAheadMessage(addon, oldVersion, keptAhead))
		}
		return newUserFacingError(ErrUpgradeNothingToDo, UpgradeNothingToDoMessage(addon, oldVersion))
	}

	// The version has to exist before anything is written, and what is
	// written is the version as the chart repository spells it.
	version, err := o.checkChartVersion(ctx, addon, entry.RepoURL, entry.Chart, version)
	if err != nil {
		return err
	}

	// Going below the catalog's version is a downgrade for every cluster
	// that follows the catalog. It needs the same confirmation the UI asks
	// for (a typed DOWNGRADE). A preview only says so.
	if cmp, ok := compareChartVersions(version, oldVersion); ok && cmp < 0 {
		if dryRun {
			state.warnings = append(state.warnings, UpgradeDowngradePreviewWarning(addon, oldVersion, version))
		} else if !allowDowngrade {
			return newUserFacingError(ErrUpgradeDowngradeNeedsConfirmation, UpgradeDowngradeNeedsConfirmationMessage(addon, oldVersion, version))
		}
	}

	// 1. catalog.yaml
	if oldVersion != version {
		entry.Version = version
		if err := catalog.ValidateCatalogEntry(addon, entry); err != nil {
			return err
		}
		state.spec.Addons[addon] = entry
		body, reformatted, err := writeCatalogFile(state.catalogBody, state.spec,
			map[string]config.AddonCatalogEntry{addon: entry}, []string{addon})
		if err != nil {
			return fmt.Errorf("rendering %s: %w", config.AddonCatalogPath, err)
		}
		state.catalogBody = body
		state.reformatted = state.reformatted || reformatted
	}

	// 2. every cluster's own pin goes, so the cluster follows the catalog.
	var unpinned []string
	for _, pin := range pins {
		updated, err := gitops.ClearClusterAddonsAddonVersion(state.clusterCurrent[pin.path], addon)
		if err != nil {
			return fmt.Errorf("updating %s: %w", pin.path, err)
		}
		state.clusterCurrent[pin.path] = updated
		unpinned = append(unpinned, pin.cluster)
	}

	// 3. the seeded global values file follows the chart's defaults, and
	// is checked against the new chart's rules.
	if oldVersion != version {
		if err := o.followDefaultsInGlobalValues(ctx, state, addon, entry, oldVersion, version); err != nil {
			return err
		}
	}

	if len(keptAhead) > 0 {
		state.warnings = append(state.warnings, ClustersKeptAheadWarning(addon, version, keptAhead))
	}

	state.planned = append(state.planned, plannedUpgrade{addon: addon, oldVersion: oldVersion, newVersion: version, unpinned: unpinned})
	return nil
}

// followDefaultsInGlobalValues is step 3 of an all-clusters upgrade. In a
// file Sharko generated it moves the settings nobody changed to the new
// chart's defaults and removes the settings the new chart no longer has
// (values_removed_keys.go). It names, in a warning, every setting it leaves
// on the old chart's value or that the new chart does not have. When it
// cannot compare the two chart versions it leaves the file alone and says
// so.
//
// The one error it returns is the new chart's values.schema.json refusing
// the result (values_chart_schema.go): then no pull request is opened.
func (o *Orchestrator) followDefaultsInGlobalValues(ctx context.Context, state *upgradeV4State, addon string, entry config.AddonCatalogEntry, oldVersion, newVersion string) error {
	gPath, err := v4GlobalValuesPath(addon)
	if err != nil {
		return nil
	}
	current, exists := state.valuesCurrent[gPath]
	if !exists {
		data, found, readErr := o.readFileForRewrite(ctx, gPath)
		if readErr != nil || !found {
			return nil
		}
		state.valuesOriginal[gPath] = data
		state.valuesCurrent[gPath] = data
		current = data
	}
	if yamlDocRoot(current) == nil {
		// Comments only, or empty: the chart's own defaults already apply.
		return nil
	}
	if o.chartDefaultsFn == nil {
		return nil
	}

	header := ParseSmartValuesHeader(current)
	baseVersion := FollowDefaultsBaseVersion(current, oldVersion)
	oldDefaults, oldErr := o.chartDefaultsFn(ctx, entry.RepoURL, entry.Chart, baseVersion)
	newDefaults, newErr := o.chartDefaultsFn(ctx, entry.RepoURL, entry.Chart, newVersion)
	if oldErr != nil || newErr != nil {
		state.warnings = append(state.warnings, ValuesNotComparedWarning(addon, gPath))
		return nil
	}

	updated := current
	if !header.Managed {
		// Not a file Sharko generated. A person wrote it, so nothing in it
		// is changed — but a setting that pins the old chart's default, or
		// that the new chart no longer has, is still worth one plain
		// sentence.
		if kept := staleDefaultsReport(current, oldDefaults, newDefaults); len(kept) > 0 {
			state.warnings = append(state.warnings, ValuesKeptOldDefaultsWarning(gPath, kept))
		}
		if gone := removedSettingsReport(current, oldDefaults, newDefaults); len(gone) > 0 {
			state.warnings = append(state.warnings, ValuesRemovedSettingsKeptWarning(gPath, addon, newVersion, gone, false))
		}
	} else {
		res := followChartDefaults(current, oldDefaults, newDefaults)
		if len(res.Kept) > 0 {
			state.warnings = append(state.warnings, ValuesKeptOldDefaultsWarning(gPath, res.Kept))
		}
		removed := dropRemovedChartSettings(res.File, oldDefaults, newDefaults)
		// Clusters that keep their own pin stay on that chart (a cluster
		// ahead of an all-clusters upgrade; every pinned cluster after a
		// catalog edit). The file's settings must not change for them.
		if len(removed.Dropped) > 0 {
			pins, pinPath, pinErr := o.pinnedVersionsOfAddon(ctx, addon, state.clusterCurrent)
			if pinErr != nil {
				logging.LoggerFromContext(ctx).Warn("could not read the cluster files to check what removing settings would change", "addon", addon, "path", pinPath, "error", pinErr)
				removed = keepRemovedSettings(res.File, removed)
			} else {
				removed = o.keepSettingsOtherVersionsNeed(ctx, entry, res.File, removed, pins, newVersion, baseVersion)
			}
		}
		if len(removed.Dropped) > 0 {
			state.prNotes = append(state.prNotes, ValuesRemovedSettingsNote(gPath, addon, newVersion, removed.Dropped))
		}
		if len(removed.Changed) > 0 {
			state.warnings = append(state.warnings, ValuesRemovedSettingsKeptWarning(gPath, addon, newVersion, removed.Changed, true))
		}
		if len(removed.NotDropped) > 0 {
			state.warnings = append(state.warnings, ValuesRemovedSettingsNotDroppedWarning(gPath, addon, newVersion, removed.NotDropped))
		}
		// The header line says which chart version the file's defaults now
		// match.
		updated = restampSmartValuesHeaderVersion(removed.File, header, newVersion)
	}

	if err := o.checkUpgradedValuesSchema(ctx, state, addon, entry, newVersion, gPath, newDefaults, updated); err != nil {
		return err
	}
	if !bytes.Equal(updated, current) {
		state.valuesCurrent[gPath] = updated
	}
	return nil
}

// checkUpgradedValuesSchema checks the upgraded values file against the new
// chart's values.schema.json, when the chart has one. A refusal stops the
// upgrade; a schema Sharko could not get or read only adds a warning.
func (o *Orchestrator) checkUpgradedValuesSchema(ctx context.Context, state *upgradeV4State, addon string, entry config.AddonCatalogEntry, newVersion, gPath string, newDefaults, file []byte) error {
	if o.chartSchemaFn == nil {
		return nil
	}
	schema, found, err := o.chartSchemaFn(ctx, entry.RepoURL, entry.Chart, newVersion)
	if err != nil {
		logging.LoggerFromContext(ctx).Warn("all-clusters upgrade: could not download the chart's values.schema.json", "addon", addon, "version", newVersion, "error", err)
		state.warnings = append(state.warnings, ValuesSchemaNotCheckedWarning(addon, newVersion, gPath))
		return nil
	}
	if !found || len(bytes.TrimSpace(schema)) == 0 {
		return nil
	}
	check, err := checkValuesAgainstChartSchema(schema, newDefaults, file)
	if err != nil {
		logging.LoggerFromContext(ctx).Warn("all-clusters upgrade: could not check the values against the chart's values.schema.json", "addon", addon, "version", newVersion, "error", err)
		state.warnings = append(state.warnings, ValuesSchemaNotCheckedWarning(addon, newVersion, gPath))
		return nil
	}
	if len(check.fromDefaults) > 0 {
		state.warnings = append(state.warnings, ValuesSchemaSettingsNotCheckedWarning(addon, newVersion, gPath, problemTexts(check.fromDefaults), SchemaNotCheckedReasonChartDefaults))
	}
	if len(check.fromFile) == 0 {
		return nil
	}

	// Helm lays the per-cluster values files and extraHelmValues over the
	// global file. A problem about a setting one of them also sets may be
	// fixed there, so it is named, not refused.
	layers, err := o.valuesLaidOverGlobal(ctx, addon, entry)
	if err != nil {
		logging.LoggerFromContext(ctx).Warn("all-clusters upgrade: could not read the per-cluster values files", "addon", addon, "error", err)
		state.warnings = append(state.warnings, ValuesSchemaSettingsNotCheckedWarning(addon, newVersion, gPath, problemTexts(check.fromFile), SchemaNotCheckedReasonLaterFilesUnread))
		return nil
	}
	var refused []string
	var excused []string
	var excusedBy []string
	seenSource := map[string]bool{}
	for _, p := range check.fromFile {
		sources := layers.sourcesTouching(p.paths)
		if len(sources) == 0 {
			refused = append(refused, p.text)
			continue
		}
		excused = append(excused, p.text)
		for _, src := range sources {
			if !seenSource[src] {
				seenSource[src] = true
				excusedBy = append(excusedBy, src)
			}
		}
	}
	if len(excused) > 0 {
		state.warnings = append(state.warnings, ValuesSchemaSettingsNotCheckedWarning(addon, newVersion, gPath, excused, SchemaNotCheckedReasonLaterFiles(sortedCopy(excusedBy))))
	}
	if len(refused) > 0 {
		if state.chosenClusters {
			return newUserFacingError(ErrUpgradeValuesRefusedBySchema, UpgradeValuesRefusedBySchemaChosenMessage(addon, newVersion, gPath, refused))
		}
		return newUserFacingError(ErrUpgradeValuesRefusedBySchema, UpgradeValuesRefusedBySchemaMessage(addon, newVersion, gPath, refused))
	}
	return nil
}

func sortedCopy(in []string) []string {
	out := append([]string{}, in...)
	sort.Strings(out)
	return out
}

// valuesLayers are the settings that the files Helm lays over an addon's
// global values file set: each per-cluster values file, and the catalog's
// extraHelmValues.
type valuesLayers struct {
	// bySource maps a source ("values/clusters/<c>/<addon>.yaml" or
	// "extraHelmValues") to every setting it sets, blocks included.
	bySource map[string][][]string
}

// sourcesTouching names the sources that set one of paths, a setting
// inside it, or a block around it.
func (l valuesLayers) sourcesTouching(paths [][]string) []string {
	var out []string
	for src, set := range l.bySource {
		hit := false
		for _, p := range paths {
			for _, q := range set {
				if keyPathsOverlap(p, q) {
					hit = true
					break
				}
			}
			if hit {
				break
			}
		}
		if hit {
			out = append(out, src)
		}
	}
	sort.Strings(out)
	return out
}

// keyPathsOverlap is true when one key path starts with the other. An empty
// path (the whole file) overlaps nothing: a file that sets anything at all
// does not make every problem of the global file unknown.
func keyPathsOverlap(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// valuesLaidOverGlobal reads what Helm lays over values/global/<addon>.yaml:
// values/clusters/<cluster>/<addon>.yaml for every cluster in
// cluster-addons/, and the entry's extraHelmValues. A file that is not there
// is skipped; any other read failure is an error (the caller then says the
// settings were not checked, and does not refuse).
func (o *Orchestrator) valuesLaidOverGlobal(ctx context.Context, addon string, entry config.AddonCatalogEntry) (valuesLayers, error) {
	layers := valuesLayers{bySource: map[string][][]string{}}
	for k := range entry.ExtraHelmValues {
		if p := helmParameterPath(k); len(p) > 0 {
			layers.bySource["extraHelmValues"] = append(layers.bySource["extraHelmValues"], p)
		}
	}
	names, err := o.git.ListDirectory(ctx, V4ClustersDir, o.gitops.BaseBranch)
	if err != nil {
		if errors.Is(err, gitprovider.ErrFileNotFound) {
			return layers, nil
		}
		return layers, err
	}
	for _, name := range names {
		if !strings.HasSuffix(name, ".yaml") {
			continue
		}
		cPath, err := v4ClusterValuesPath(strings.TrimSuffix(name, ".yaml"), addon)
		if err != nil {
			continue
		}
		data, found, err := o.readFileForRewrite(ctx, cPath)
		if err != nil {
			return layers, err
		}
		if !found {
			continue
		}
		vals, err := readHelmValues(data)
		if err != nil {
			// Helm cannot read it either; it sets nothing we can match.
			continue
		}
		if set := valueKeyPaths(vals, nil); len(set) > 0 {
			layers.bySource[cPath] = set
		}
	}
	return layers, nil
}

// valueKeyPaths lists every key path in vals, blocks included.
func valueKeyPaths(vals map[string]interface{}, prefix []string) [][]string {
	var out [][]string
	for k, v := range vals {
		p := append(append([]string{}, prefix...), k)
		out = append(out, p)
		if m, ok := v.(map[string]interface{}); ok {
			out = append(out, valueKeyPaths(m, p)...)
		}
	}
	return out
}

// helmParameterPath turns a Helm parameter name ("a.b[0].c") into the key
// path of the block it sets ("a", "b"). An escaped dot ("a\.b") is one key.
func helmParameterPath(name string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(name); i++ {
		switch c := name[i]; {
		case c == '\\' && i+1 < len(name):
			i++
			cur.WriteByte(name[i])
		case c == '.':
			out = append(out, cur.String())
			cur.Reset()
		case c == '[':
			// A list item: the setting is the list itself.
			return append(out, cur.String())
		default:
			cur.WriteByte(c)
		}
	}
	return append(out, cur.String())
}

// ValuesRemovedSettingsNote is the pull request note for the settings an
// upgrade removed from a generated values file.
func ValuesRemovedSettingsNote(valuesPath, addon, version string, paths []string) string {
	return fmt.Sprintf(
		"Sharko removed these settings from %s because the %s chart %s no longer has them and nobody had changed them: %s.",
		valuesPath, addon, version, listSettings(paths))
}

// ValuesRemovedSettingsKeptWarning names the settings the new chart no
// longer has that the upgrade left in the file. changedByPerson is true for
// a file Sharko generated (the settings were changed by a person); false for
// a file a person wrote.
func ValuesRemovedSettingsKeptWarning(valuesPath, addon, version string, paths []string, changedByPerson bool) string {
	why := "because someone changed them"
	if !changedByPerson {
		why = "because a person wrote this file"
	}
	return fmt.Sprintf(
		"The %s chart %s no longer has these settings, but %s still sets them: %s. Sharko did not remove them %s. Helm may refuse the file or ignore them; remove or move them in that file.",
		addon, version, valuesPath, listSettings(paths), why)
}

// ValuesRemovedSettingsNotDroppedWarning names settings nobody changed that
// the new chart no longer has, which Sharko could not remove safely.
func ValuesRemovedSettingsNotDroppedWarning(valuesPath, addon, version string, paths []string) string {
	return fmt.Sprintf(
		"The %s chart %s no longer has these settings, and Sharko could not remove them from %s by itself: %s. Helm may refuse the file or ignore them; remove them in that file.",
		addon, version, valuesPath, listSettings(paths))
}

// listSettings joins setting paths for a sentence, at most ten of them.
func listSettings(paths []string) string {
	const maxListed = 10
	if len(paths) <= maxListed {
		return strings.Join(paths, ", ")
	}
	return strings.Join(paths[:maxListed], ", ") + fmt.Sprintf(" and %d more", len(paths)-maxListed)
}

// FollowDefaultsBaseVersion is the chart version whose defaults a global
// values file is compared with when an all-clusters upgrade moves the
// settings nobody changed to the new chart's defaults. A file Sharko
// generated says in its header which chart version it was made from, and
// holds a copy of THAT version's defaults, so that version is the one to
// compare with, even when catalog.yaml was moved since (by hand in Git, or
// by an upgrade that could not download the charts to compare). Any other
// file is compared with the catalog version.
//
// The real upgrade (followDefaultsInGlobalValues) and the Analyze screen
// (service.UpgradeService.CheckUpgrade) both call this, so the list Analyze
// shows is the list the pull request really moves (epic NO-LEFTOVERS
// LO-04: Analyze used the catalog version, the upgrade the header version,
// and Analyze showed a red conflict for a setting the pull request moved).
func FollowDefaultsBaseVersion(file []byte, catalogVersion string) string {
	header := ParseSmartValuesHeader(file)
	if header.Managed && header.Version != "" {
		return header.Version
	}
	return catalogVersion
}

// ClustersKeptAheadWarning names the clusters an all-clusters upgrade did not
// touch because they already run something newer.
func ClustersKeptAheadWarning(addon, version string, clusters []string) string {
	return fmt.Sprintf(
		"These clusters already run a newer version of %s than %s and were left as they are: %s.",
		addon, version, strings.Join(clusters, ", "))
}

// ValuesNotComparedWarning is said when the old and new chart could not be
// downloaded to compare their default settings.
func ValuesNotComparedWarning(addon, valuesPath string) string {
	return fmt.Sprintf(
		"Sharko could not compare the old and new chart of %s, so it left %s as it is. If that file still sets the old chart's image tag, the old image keeps running after this upgrade. Check the file.",
		addon, valuesPath)
}

// ValuesKeptOldDefaultsWarning names the settings that still hold the old
// chart's default after the upgrade.
func ValuesKeptOldDefaultsWarning(valuesPath string, kept []KeptDefault) string {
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
		"%s still sets the old chart's value for: %s%s. Sharko did not change these. They stay as they are after the upgrade until you edit that file.",
		valuesPath, strings.Join(parts, ", "), more)
}

// restampSmartValuesHeaderVersion rewrites the "Generated by Sharko from
// <chart>@<version>" line to the new version, so the file says which chart
// version its defaults now match. Only that one line changes.
func restampSmartValuesHeaderVersion(file []byte, header ParsedHeader, newVersion string) []byte {
	if header.Chart == "" || header.Version == "" {
		return file
	}
	oldRef := "# Generated by Sharko from " + header.Chart + "@" + header.Version + " on "
	newRef := "# Generated by Sharko from " + header.Chart + "@" + newVersion + " on "
	lines := strings.SplitN(string(file), "\n", 12)
	for i, l := range lines {
		if i == len(lines)-1 && len(lines) == 12 {
			break
		}
		if strings.HasPrefix(l, oldRef) {
			lines[i] = newRef + strings.TrimPrefix(l, oldRef)
			return []byte(strings.Join(lines, "\n"))
		}
	}
	return file
}

// upgradeAllTitle is the pull request title. It says "Downgrade" when that
// is what the change is, so a reviewer is not told an upgrade is coming when
// the version goes down.
func upgradeAllTitle(planned []plannedUpgrade) string {
	if len(planned) == 1 {
		p := planned[0]
		return fmt.Sprintf("%s %s to %s on all clusters", versionChangeVerb(p.oldVersion, p.newVersion), p.addon, p.newVersion)
	}
	parts := make([]string, 0, len(planned))
	for _, p := range planned {
		parts = append(parts, p.addon+" to "+p.newVersion)
	}
	return "Upgrade addons on all clusters: " + strings.Join(parts, ", ")
}

// upgradeAllOperation is the commit message and pull request title text.
// The preview and the real pull request both use it, so they always match.
func upgradeAllOperation(planned []plannedUpgrade) string {
	if len(planned) == 1 {
		p := planned[0]
		return fmt.Sprintf("%s addon %s to %s on all clusters", strings.ToLower(versionChangeVerb(p.oldVersion, p.newVersion)), p.addon, p.newVersion)
	}
	parts := make([]string, 0, len(planned))
	for _, p := range planned {
		parts = append(parts, p.addon+" to "+p.newVersion)
	}
	return "upgrade addons on all clusters: " + strings.Join(parts, ", ")
}

// versionChangeVerb is "Upgrade" unless the new version is clearly lower
// than the old one.
func versionChangeVerb(oldVersion, newVersion string) string {
	if cmp, ok := compareChartVersions(newVersion, oldVersion); ok && cmp < 0 {
		return "Downgrade"
	}
	return "Upgrade"
}

// compareChartVersions compares two chart versions by their numbers
// (major.minor.patch, a leading "v" ignored). A version with a suffix
// ("-beta.1") is lower than the same numbers without one. ok is false when
// either is not a version Sharko can read.
func compareChartVersions(a, b string) (cmp int, ok bool) {
	an, asuf, aok := splitChartVersion(a)
	bn, bsuf, bok := splitChartVersion(b)
	if !aok || !bok {
		return 0, false
	}
	for i := 0; i < 3; i++ {
		if an[i] != bn[i] {
			if an[i] < bn[i] {
				return -1, true
			}
			return 1, true
		}
	}
	switch {
	case asuf == bsuf:
		return 0, true
	case asuf == "":
		return 1, true
	case bsuf == "":
		return -1, true
	case asuf < bsuf:
		return -1, true
	default:
		return 1, true
	}
}

func splitChartVersion(v string) (nums [3]int, suffix string, ok bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		if v[i] == '-' {
			suffix = v[i+1:]
			if j := strings.Index(suffix, "+"); j >= 0 {
				suffix = suffix[:j]
			}
		}
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) == 0 || len(parts) > 3 || parts[0] == "" {
		return nums, "", false
	}
	for i, p := range parts {
		n := 0
		if p == "" {
			return nums, "", false
		}
		for _, r := range p {
			if r < '0' || r > '9' {
				return nums, "", false
			}
			n = n*10 + int(r-'0')
		}
		nums[i] = n
	}
	return nums, suffix, true
}

func sortedByteMapKeys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
