// catalog_delete.go — DELETE /api/v1/catalog/addons/{name}, the removal
// door for an addon in catalog.yaml.
//
// LOCKED DESIGN DECISION: an addon still switched on anywhere refuses
// before any write — a delete pull request must never leave the repo
// semantically invalid, i.e. a cluster still pointing an enabled addon at a
// catalog entry that no longer exists.
package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/gitops"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/models"
)

// DeleteFromCatalogRequest is the input for DELETE /api/v1/catalog/addons/{name}.
type DeleteFromCatalogRequest struct {
	// Name is set by the handler from the path.
	Name string `json:"-"`

	// Yes is the caller's confirmation — the same word every other v4
	// write asks for. Without it (and without DryRun) DeleteFromCatalog
	// refuses with a *CatalogDeleteConfirmationError carrying the impact
	// report — deliberately mapped to 400 by the API layer, mirroring the
	// v3 DELETE /addons/{name} contract, unlike every other catalog-write
	// confirmation gate in this package (422): a client written against
	// the v3 delete confirms this door the same way.
	Yes    bool `json:"yes,omitempty"`
	DryRun bool `json:"dry_run,omitempty"`
	// AutoMerge mirrors every other v4/v3 write's per-request override.
	AutoMerge *bool `json:"auto_merge,omitempty"`
}

// CatalogDeleteBlockedError marks a delete request for an addon that is
// still switched on in at least one cluster-addons/<cluster>.yaml. A delete
// pull request must never leave the repo semantically invalid — a cluster
// still pointing an enabled addon at a catalog entry that no longer exists
// — so DeleteFromCatalog refuses BEFORE any write, rather than opening a PR
// whose merge would break the fleet. Callers map this to 409; Clusters
// names exactly which clusters to switch it off on first.
type CatalogDeleteBlockedError struct {
	Addon    string
	Clusters []string
}

func (e *CatalogDeleteBlockedError) Error() string {
	return fmt.Sprintf(
		"%s is still enabled on %s — switch it off there first (DELETE /api/v1/v4/clusters/{cluster}/addons/%s on each), then delete it from the catalog",
		e.Addon, strings.Join(e.Clusters, ", "), e.Addon)
}

// CatalogDeleteConfirmationError is DeleteFromCatalog's confirmation gate,
// returned when the request set neither Yes nor DryRun. It carries the
// impact report — every file the real delete would touch — computed by the
// same cluster-footprint check that already proved (by not returning
// *CatalogDeleteBlockedError first) the addon is not enabled anywhere: that
// gate always runs first, confirmed or not, so a preview or an impact
// report can never promise a delete the real call would then refuse.
type CatalogDeleteConfirmationError struct {
	Addon        string
	FilesRemoved []string
	// Warnings are the same sentences a dry run carries, for example that
	// another pull request that changes catalog.yaml is still open.
	Warnings []string
}

func (e *CatalogDeleteConfirmationError) Error() string {
	return fmt.Sprintf(
		"removing %s from the catalog is destructive — send yes: true to confirm (or dry_run: true to see the change first)",
		e.Addon)
}

// ErrCatalogDeleteClusterFileInvalid marks a catalog removal (or its
// preview) that stopped because one cluster-addons/<cluster>.yaml is not a
// valid cluster file, so Sharko could not tell which clusters use the
// add-on. The API answers it with 422 cluster_file_invalid.
var ErrCatalogDeleteClusterFileInvalid = errors.New("a cluster file is not valid")

// CatalogDeleteClusterFileInvalidMessage is the sentence for
// ErrCatalogDeleteClusterFileInvalid. Exported so tests pin it by exact text.
func CatalogDeleteClusterFileInvalidMessage(path, addon string) string {
	return fmt.Sprintf(
		"%s is not a valid cluster file, so Sharko could not check which clusters use %s. Nothing was changed. Fix that file in Git, then try again.",
		path, addon)
}

// CatalogDeleteClusterReadFailedMessage is the start of the answer when Git
// did not give back a cluster file (or the list of them) that the removal
// has to check. The reason from GitHostReason goes after it. Exported so
// tests pin it by exact text.
func CatalogDeleteClusterReadFailedMessage(path, branch, addon string) string {
	return fmt.Sprintf(
		"Sharko could not read %s from %s, so it could not check which clusters use %s. Nothing was changed. ",
		path, branchPhrase(branch), addon)
}

// v4AllClusterAddonsSpecs reads every cluster-addons/<cluster>.yaml in
// V4ClustersDir. An absent or empty directory returns an empty, nil slice
// rather than an error — mirrors the stance internal/service/v4addons.go's
// listClusterAddonsSpecs takes for the same directory; that helper cannot
// be reused here because internal/service depends on internal/orchestrator,
// never the other way around.
//
// addonName is only for the answer: a file Git did not give back, or a
// file that is not valid, stops the removal with a sentence that says
// Sharko was checking which clusters use that add-on and changed nothing.
// It used to fall through to "could not make the change in Git".
func (o *Orchestrator) v4AllClusterAddonsSpecs(ctx context.Context, addonName string) ([]models.ClusterAddonsSpec, error) {
	branch := o.gitops.BaseBranch
	entries, err := o.git.ListDirectory(ctx, V4ClustersDir, branch)
	if err != nil {
		if errors.Is(err, gitprovider.ErrFileNotFound) {
			return nil, nil
		}
		return nil, &stepError{
			sentence: CatalogDeleteClusterReadFailedMessage("the "+V4ClustersDir+"/ folder", branch, addonName) + GitHostReason(err),
			text:     fmt.Sprintf("listing %s: %v", V4ClustersDir, err), err: err}
	}

	var specs []models.ClusterAddonsSpec
	for _, name := range entries {
		if !strings.HasSuffix(name, ".yaml") {
			continue
		}
		p := path.Join(V4ClustersDir, name)
		data, err := o.git.GetFileContent(ctx, p, o.gitops.BaseBranch)
		if err != nil {
			if errors.Is(err, gitprovider.ErrFileNotFound) {
				continue
			}
			return nil, &stepError{
				sentence: CatalogDeleteClusterReadFailedMessage(p, branch, addonName) + GitHostReason(err),
				text:     fmt.Sprintf("reading %s: %v", p, err), err: err}
		}
		spec, err := models.LoadClusterAddons(data)
		if err != nil {
			logging.LoggerFromContext(ctx).Warn("catalog delete: a cluster file is not valid", "path", p, "error", err)
			return nil, newUserFacingError(ErrCatalogDeleteClusterFileInvalid, CatalogDeleteClusterFileInvalidMessage(p, addonName))
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

// v4ClusterFootprintForAddon reports every cluster where addonName is
// switched on (enabledOn) and every stray per-cluster values file it left
// behind — values/clusters/<cluster>/<addon>.yaml — across EVERY known
// cluster, not only the enabled ones: a cluster can carry a values file for
// an addon it once enabled and later switched off, and a delete should not
// leave that orphaned either.
func (o *Orchestrator) v4ClusterFootprintForAddon(ctx context.Context, addonName string) (enabledOn []string, strayValues []string, err error) {
	specs, err := o.v4AllClusterAddonsSpecs(ctx, addonName)
	if err != nil {
		return nil, nil, err
	}
	for _, spec := range specs {
		if a, ok := spec.Addons[addonName]; ok && a.Enabled {
			enabledOn = append(enabledOn, spec.Cluster)
		}
		p, pathErr := v4ClusterValuesPath(spec.Cluster, addonName)
		if pathErr != nil {
			// A cluster name that could not become a safe path here would
			// already have failed when its cluster-addons file was
			// written; treat it as "nothing to sweep" rather than
			// aborting the whole delete over an unrelated cluster's odd
			// name.
			continue
		}
		if _, exists := o.readFileIfExists(ctx, p); exists {
			strayValues = append(strayValues, p)
		}
	}
	sort.Strings(enabledOn)
	sort.Strings(strayValues)
	return enabledOn, strayValues, nil
}

// v4ClusterFileEditsForAddon returns, per cluster-addons/<cluster>.yaml path,
// the new file body with addonName's entry dropped. Files without an entry
// for the add-on are left out. Call it only after the add-on is known to be
// enabled nowhere.
func (o *Orchestrator) v4ClusterFileEditsForAddon(ctx context.Context, addonName string) (map[string][]byte, error) {
	specs, err := o.v4AllClusterAddonsSpecs(ctx, addonName)
	if err != nil {
		return nil, err
	}
	edits := map[string][]byte{}
	for _, spec := range specs {
		if _, ok := spec.Addons[addonName]; !ok {
			continue
		}
		p, err := v4ClusterAddonsPath(spec.Cluster)
		if err != nil {
			continue
		}
		data, exists := o.readFileIfExists(ctx, p)
		if !exists {
			continue
		}
		body, err := gitops.RemoveClusterAddonsAddon(data, spec.Cluster, addonName)
		if err != nil {
			return nil, fmt.Errorf("removing %s from %s: %w", addonName, p, err)
		}
		edits[p] = body
	}
	return edits, nil
}

// DeleteFromCatalog removes one addon's entry from catalog.yaml — and any
// values/global/<addon>.yaml, stray values/clusters/*/<addon>.yaml and the
// add-on's entries in cluster-addons/*.yaml alongside it — and commits the lot as one pull request.
func (o *Orchestrator) DeleteFromCatalog(ctx context.Context, req DeleteFromCatalogRequest) (*GitResult, error) {
	if req.Name == "" {
		return nil, fmt.Errorf("%w: addon name is required", ErrCatalogRequestInvalid)
	}
	if err := checkV4PathSegment("addon", req.Name); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrCatalogRequestInvalid, err.Error())
	}

	// A v3 repo has no catalog.yaml for this door to delete from — refuse
	// before anything happens, and point at the v3 doors that do exist
	// there.
	if err := o.refuseV4ShapedWriteOnV3Repo(ctx, "removing a catalog entry"); err != nil {
		return nil, err
	}
	if err := o.refuseOnMixedLayout(ctx); err != nil {
		return nil, err
	}

	existingCatalog, catalogExists, err := o.readFileForRewrite(ctx, config.AddonCatalogPath)
	if err != nil {
		return nil, err
	}
	if catalogExists && len(bytes.TrimSpace(existingCatalog)) == 0 {
		return nil, CatalogFileEmptyError()
	}
	spec, err := parseCatalogBody(existingCatalog)
	if err != nil {
		return nil, &catalogReadError{path: config.AddonCatalogPath, branch: o.gitops.BaseBranch, parse: true, err: err,
			text: fmt.Sprintf("reading %s: %v", config.AddonCatalogPath, err)}
	}
	if _, ok := spec.Addons[req.Name]; !ok {
		return nil, fmt.Errorf("%w: %s is not in your catalog", ErrV4AddonNotInCatalog, req.Name)
	}

	// The semantic-invalidity refusal always runs first, confirmed or not
	// and dry-run or not — a preview must never promise a delete the real
	// call would then reject.
	enabledOn, strayValues, err := o.v4ClusterFootprintForAddon(ctx, req.Name)
	if err != nil {
		// Already Sharko's own sentence, naming the file and the add-on.
		return nil, err
	}
	if len(enabledOn) > 0 {
		return nil, &CatalogDeleteBlockedError{Addon: req.Name, Clusters: enabledOn}
	}

	globalValuesPath, err := v4GlobalValuesPath(req.Name)
	if err != nil {
		return nil, err
	}
	var existingDeletePaths []string
	if _, exists := o.readFileIfExists(ctx, globalValuesPath); exists {
		existingDeletePaths = append(existingDeletePaths, globalValuesPath)
	}
	existingDeletePaths = append(existingDeletePaths, strayValues...)

	// A cluster that switched the add-on off still has an "enabled: false"
	// entry for it in cluster-addons/<cluster>.yaml. Drop those entries in
	// the same pull request so no entry is left behind. Only this add-on's
	// block goes; the rest of each file is kept as it is.
	clusterFileEdits, err := o.v4ClusterFileEditsForAddon(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	clusterFilePaths := make([]string, 0, len(clusterFileEdits))
	for p := range clusterFileEdits {
		clusterFilePaths = append(clusterFilePaths, p)
	}
	sort.Strings(clusterFilePaths)

	// Story A of epic NO-LEFTOVERS-2026-11-29, LO-09: two removals opened
	// at the same time both edit catalog.yaml, and once one was merged Git
	// could not merge the other, with nothing said before. Look for open
	// pull requests that change catalog.yaml first, and say so in the
	// impact report, the preview and the answer. Listed before this
	// removal's own pull request is opened, so it never names itself.
	clash := o.openCatalogPRs(ctx)
	var warnings []string
	if len(clash) > 0 {
		warnings = append(warnings, OpenCatalogPRsMessage(clash))
	}

	if !req.Yes && !req.DryRun {
		return nil, &CatalogDeleteConfirmationError{
			Addon:        req.Name,
			FilesRemoved: append(append([]string{config.AddonCatalogPath}, existingDeletePaths...), clusterFilePaths...),
			Warnings:     warnings,
		}
	}

	delete(spec.Addons, req.Name)
	catalogBody, reformatted, err := writeCatalogFileRemove(existingCatalog, spec, req.Name)
	if err != nil {
		return nil, fmt.Errorf("rendering %s: %w", config.AddonCatalogPath, err)
	}
	if reformatted {
		warnings = append(warnings, CatalogRewriteNote)
	}

	title := fmt.Sprintf("Remove %s from the catalog", req.Name)

	if req.DryRun {
		previews := []FilePreview{{
			Path:   config.AddonCatalogPath,
			Action: "update",
			Diff:   o.buildFileDiff(config.AddonCatalogPath, existingCatalog, catalogBody, "update"),
		}}
		for _, p := range existingDeletePaths {
			old, _ := o.readFileIfExists(ctx, p)
			previews = append(previews, FilePreview{
				Path:   p,
				Action: "delete",
				Diff:   o.buildFileDiff(p, old, nil, "delete"),
			})
		}
		for _, p := range clusterFilePaths {
			old, _ := o.readFileIfExists(ctx, p)
			previews = append(previews, FilePreview{
				Path:   p,
				Action: "update",
				Diff:   o.buildFileDiff(p, old, clusterFileEdits[p], "update"),
			})
		}
		return &GitResult{
			DryRun: &DryRunResult{
				EffectiveAddons: []string{},
				FilesToWrite:    previews,
				PRTitle:         o.gitops.CommitPrefix + " " + strings.ToLower(title),
				SecretsToCreate: []string{},
			},
			Warnings: warnings,
		}, nil
	}

	files := map[string][]byte{config.AddonCatalogPath: catalogBody}
	for p, body := range clusterFileEdits {
		files[p] = body
	}
	gitResult, err := o.commitChangesWithMeta(ctx, files, existingDeletePaths, strings.ToLower(title),
		o.prMeta(req.AutoMerge, OpCodeCatalogDelete, title, "", req.Name))
	if err != nil {
		return nil, fmt.Errorf("committing catalog removal to Git: %w", err)
	}
	// UPGRADES-2: once the removal is merged (auto-merge), "merge or close
	// it before you merge this removal" can no longer be followed. Say what
	// is true now instead. The clash sentence is always warnings[0].
	if gitResult.Merged && len(clash) > 0 {
		warnings[0] = OpenCatalogPRsMergedMessage(clash)
	}
	gitResult.Warnings = append(gitResult.Warnings, warnings...)
	return gitResult, nil
}

// openCatalogPRs lists the other pull requests that Sharko opened and that
// change catalog.yaml while they are still open, or nothing. A list that
// cannot be read only loses the warning: the removal itself does not depend
// on it.
func (o *Orchestrator) openCatalogPRs(ctx context.Context) []gitprovider.PullRequest {
	prs, err := o.git.ListPullRequests(ctx, "open")
	if err != nil {
		logging.LoggerFromContext(ctx).Warn("catalog removal: could not list open pull requests", "error", err)
		return nil
	}
	var clash []gitprovider.PullRequest
	for _, pr := range prs {
		if prChangesCatalog(pr, o.gitops.BaseBranch) {
			clash = append(clash, pr)
		}
	}
	return clash
}

// prChangesCatalog reports whether pr is a pull request Sharko opened
// against base whose list of changed files names catalog.yaml. buildPRBody
// writes that list into every pull request Sharko opens.
func prChangesCatalog(pr gitprovider.PullRequest, base string) bool {
	if pr.TargetBranch != "" && base != "" && pr.TargetBranch != base {
		return false
	}
	if !strings.Contains(pr.Description, prBodyFooter) {
		return false
	}
	for _, line := range strings.Split(pr.Description, "\n") {
		switch strings.TrimSpace(line) {
		case "- " + config.AddonCatalogPath, "- " + config.AddonCatalogPath + " (removed)":
			return true
		}
	}
	return false
}

// OpenCatalogPRsMessage is the sentence for open pull requests that also
// change catalog.yaml, while this removal is not merged yet.
func OpenCatalogPRsMessage(prs []gitprovider.PullRequest) string {
	names := catalogPRNames(prs)
	if len(names) == 1 {
		return "Pull request " + names[0] + " also changes catalog.yaml and is still open. " +
			"Once one of the two is merged, Git may not be able to merge the other. " +
			"Merge or close it before you merge this removal."
	}
	return "Pull requests " + joinCatalogPRNames(names) + " also change catalog.yaml and are still open. " +
		"Once one of them is merged, Git may not be able to merge the others. " +
		"Merge or close them before you merge this removal."
}

// OpenCatalogPRsMergedMessage is the same news once this removal is already
// merged (auto-merge): the other pull requests are the ones that may not
// merge now.
func OpenCatalogPRsMergedMessage(prs []gitprovider.PullRequest) string {
	names := catalogPRNames(prs)
	if len(names) == 1 {
		return "Pull request " + names[0] + " also changes catalog.yaml and is still open. " +
			"This removal is already merged, so Git may not be able to merge that pull request now. " +
			"Check it, and update it or close it."
	}
	return "Pull requests " + joinCatalogPRNames(names) + " also change catalog.yaml and are still open. " +
		"This removal is already merged, so Git may not be able to merge them now. " +
		"Check them, and update them or close them."
}

// catalogPRNames names each pull request by its number and title, or by its
// title alone when it has no number.
func catalogPRNames(prs []gitprovider.PullRequest) []string {
	names := make([]string, 0, len(prs))
	for _, pr := range prs {
		title := fmt.Sprintf("%q", pr.Title)
		if n := PRNumber(pr.ID, pr.URL); n > 0 {
			names = append(names, fmt.Sprintf("#%d (%s)", n, title))
		} else {
			names = append(names, title)
		}
	}
	return names
}

// joinCatalogPRNames reads two or more names as "a, b and c".
func joinCatalogPRNames(names []string) string {
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
