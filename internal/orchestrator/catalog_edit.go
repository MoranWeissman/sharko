// catalog_edit.go — PATCH /api/v1/catalog/addons/{name}, the merge-semantics
// edit door for an addon ALREADY in catalog.yaml.
//
// This is the third write path against catalog.yaml, alongside AddToCatalog
// (catalog_ops.go) and DeleteFromCatalog (catalog_delete.go). It shares
// AddToCatalog's validate-then-splice-then-PR pipeline but is narrowed to a
// single existing entry: no from_marketplace resolution, no enable-on-cluster
// combo, no batch. Editing an addon's chart, version or settings never
// switches it on or off anywhere by itself — that stays EnableAddonV4 /
// DisableAddonV4's job.
package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/MoranWeissman/sharko/internal/catalog"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/models"
)

// ErrCatalogEditNothingToChange marks an edit that asks for what the entry
// already has. No pull request is opened: it would carry no change.
var ErrCatalogEditNothingToChange = errors.New("nothing to change in the catalog entry")

// CatalogEditNothingToChangeMessage is the sentence for
// ErrCatalogEditNothingToChange.
func CatalogEditNothingToChangeMessage(name string) string {
	return fmt.Sprintf("Your catalog already has %s set this way. Nothing to change, and no pull request was opened.", name)
}

// catalogEntryShape is the entry as catalog.yaml would hold it, so two
// entries can be compared. An empty settings block is the same as none.
// It goes through config.SaveAddonCatalog, the checked catalog writer, under
// the entry's own name. The bytes are only compared, never written.
func catalogEntryShape(name string, e config.AddonCatalogEntry) ([]byte, error) {
	if e.Settings != nil && isEmptyAddonSettings(*e.Settings) {
		e.Settings = nil
	}
	return config.SaveAddonCatalog(config.AddonCatalogSpec{Addons: map[string]config.AddonCatalogEntry{name: e}})
}

func isEmptyAddonSettings(s config.AddonSettings) bool {
	return s.Namespace == "" && s.CreateNamespace == nil && len(s.SyncOptions) == 0 &&
		len(s.IgnoreDifferences) == 0 && s.Prune == nil && s.SelfHeal == nil &&
		s.PreserveResourcesOnDeletion == nil
}

// EditCatalogEntryRequest is the input for PATCH /api/v1/catalog/addons/{name}
// — a merge-semantics edit of one EXISTING catalog.yaml entry. Every field
// below is optional; a nil pointer (or a nil slice/map — the field absent
// from the request body) means "leave this alone".
//
// This is deliberately NOT CatalogAddonInput: that type builds a brand-new
// entry from scratch, where an empty string is a legitimate "not set yet"
// on the way to buildCatalogEntry filling it in. This type edits an entry
// that is already complete, so it has to tell "the caller sent an empty
// string on purpose" apart from "the caller didn't mention this field" —
// hence pointers on every scalar.
type EditCatalogEntryRequest struct {
	// Name is set by the handler from the path, never from the request body.
	Name string `json:"-"`

	RepoURL   *string `json:"repo_url,omitempty"`
	Chart     *string `json:"chart,omitempty"`
	Version   *string `json:"version,omitempty"`
	Namespace *string `json:"namespace,omitempty"`

	// Settings, when non-nil, is merged field-by-field onto the existing
	// entry's settings block via catalog.MergeAddonSettings — a field this
	// request does not set is left exactly as it was, even when the
	// existing settings block already has other fields populated. A nil
	// existing settings block is treated as empty (every field unset)
	// before the merge, so the first settings edit on an entry that has
	// none yet still only sets what was asked for.
	Settings *config.AddonSettings `json:"settings,omitempty"`

	// Secrets, AdditionalSources and ExtraHelmValues replace the existing
	// value WHOLE when non-nil — the same "list/map fields replace, never
	// merge element-by-element" rule the rest of the v4 format uses
	// (design doc §3.3 decision D12). nil (the field absent from the
	// request) leaves the existing value untouched.
	Secrets           []config.AddonSecretRequirement `json:"secrets,omitempty"`
	AdditionalSources []models.AddonSource            `json:"additional_sources,omitempty"`
	ExtraHelmValues   map[string]string               `json:"extra_helm_values,omitempty"`

	DryRun bool `json:"dry_run,omitempty"`
	// AutoMerge is the per-request auto-merge decision. nil falls back to
	// the connection-level default — same contract as every other
	// catalog-write request in this package.
	AutoMerge *bool `json:"auto_merge,omitempty"`
	// ConfirmDowngrade is the person's yes to a version lower than the one
	// in the catalog. Without it such an edit is refused (400
	// downgrade_needs_confirmation), the same as an upgrade for all
	// clusters. A dry run only warns.
	ConfirmDowngrade bool `json:"confirm_downgrade,omitempty"`
}

// CatalogEditDowngradeNeedsConfirmationMessage is the sentence for an edit
// that lowers the catalog version without confirm_downgrade.
func CatalogEditDowngradeNeedsConfirmationMessage(addon, catalogVersion, version string) string {
	return fmt.Sprintf(
		"%s %s is lower than the version in your catalog (%s), so this would move every cluster that follows the catalog down. Sharko did not open a pull request. Helm values may not work with an older chart. To go down on purpose, confirm the downgrade: send the edit again with \"confirm_downgrade\": true.",
		addon, version, catalogVersion)
}

// hasAnyField reports whether the request sets at least one field to
// change. An edit with nothing to change is a caller mistake, not a
// no-op PR — same stance ConfigureAddon (the v3 sibling) takes with its
// "no updatable fields provided" error.
func (req EditCatalogEntryRequest) hasAnyField() bool {
	return req.RepoURL != nil || req.Chart != nil || req.Version != nil || req.Namespace != nil ||
		req.Settings != nil || req.Secrets != nil || req.AdditionalSources != nil || req.ExtraHelmValues != nil
}

// EditCatalogEntry changes one or more fields of an addon ALREADY in
// catalog.yaml and opens a pull request with exactly that edit — the same
// validate-then-splice-then-PR pipeline AddToCatalog uses (readFileForRewrite
// fail-closed, catalog.ValidateCatalogEntry, writeCatalogFile's surgical
// splice with verified fallback), narrowed to a single existing entry.
//
// Merge semantics: fields left nil on the request are copied unchanged from
// the entry already on disk — this is an EDIT, never a rebuild from scratch
// the way AddToCatalog's buildCatalogEntry is. 404 (via ErrV4AddonNotInCatalog)
// when the name is not already in catalog.yaml — PATCH edits, it does not
// create; POST /catalog/addons is the door for a brand-new entry.
func (o *Orchestrator) EditCatalogEntry(ctx context.Context, req EditCatalogEntryRequest) (*GitResult, error) {
	if req.Name == "" {
		return nil, fmt.Errorf("%w: addon name is required", ErrCatalogRequestInvalid)
	}
	if err := checkV4PathSegment("addon", req.Name); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrCatalogRequestInvalid, err.Error())
	}
	if !req.hasAnyField() {
		return nil, fmt.Errorf("%w: no fields to update — the request body was empty", ErrCatalogRequestInvalid)
	}

	// A v3 repo has no catalog.yaml for this door to edit — refuse before
	// anything happens, and point at the v3 doors that do exist there.
	if err := o.refuseV4ShapedWriteOnV3Repo(ctx, "editing a catalog entry"); err != nil {
		return nil, err
	}
	// A repo carrying both layouts writes into the half nothing reads —
	// refuse before anything happens, same guard AddToCatalog runs.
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

	entry, ok := spec.Addons[req.Name]
	if !ok {
		return nil, fmt.Errorf("%w: %s is not in your catalog — add it first", ErrV4AddonNotInCatalog, req.Name)
	}

	before := entry
	// Taken now: the settings merge below writes into the same settings
	// block that before points at.
	beforeShape, beforeShapeErr := catalogEntryShape(req.Name, entry)
	if req.RepoURL != nil {
		entry.RepoURL = *req.RepoURL
	}
	if req.Chart != nil {
		entry.Chart = *req.Chart
	}
	if req.Version != nil {
		entry.Version = *req.Version
	}
	if req.Namespace != nil {
		entry.Namespace = *req.Namespace
	}
	if req.Settings != nil {
		merged := entry.Settings
		if merged == nil {
			merged = &config.AddonSettings{}
		}
		catalog.MergeAddonSettings(merged, req.Settings)
		entry.Settings = merged
	}
	if req.Secrets != nil {
		entry.Secrets = req.Secrets
	}
	if req.AdditionalSources != nil {
		entry.AdditionalSources = req.AdditionalSources
	}
	if req.ExtraHelmValues != nil {
		entry.ExtraHelmValues = req.ExtraHelmValues
	}

	if err := catalog.ValidateCatalogEntry(req.Name, entry); err != nil {
		return nil, err
	}
	spec.Addons[req.Name] = entry

	// A changed version (or a changed chart address, which changes what the
	// version means) has to exist before the pull request opens
	// (chart_version_check.go).
	// The entry keeps the version as the chart repository spells it.
	if entry.Version != before.Version || entry.RepoURL != before.RepoURL || entry.Chart != before.Chart {
		resolved, err := o.checkChartVersion(ctx, req.Name, entry.RepoURL, entry.Chart, entry.Version)
		if err != nil {
			return nil, err
		}
		entry.Version = resolved
		spec.Addons[req.Name] = entry
	}

	// The edit asks for what the entry already has: say so, and open no
	// pull request (it would carry no change). A dry run answers the same.
	if afterShape, err := catalogEntryShape(req.Name, entry); err == nil && beforeShapeErr == nil && bytes.Equal(beforeShape, afterShape) {
		return nil, newUserFacingError(ErrCatalogEditNothingToChange, CatalogEditNothingToChangeMessage(req.Name))
	}

	catalogBody, reformatted, err := writeCatalogFile(
		existingCatalog, spec,
		map[string]config.AddonCatalogEntry{req.Name: entry},
		[]string{req.Name},
	)
	if err != nil {
		return nil, fmt.Errorf("rendering %s: %w", config.AddonCatalogPath, err)
	}

	var warnings []string
	if reformatted {
		warnings = append(warnings, CatalogRewriteNote)
	}

	// A changed version moves the chart for every cluster, exactly like an
	// upgrade. So the global values file follows the new chart's defaults in
	// the same pull request, the way the upgrade does it. Without this the
	// chart moved and the old image tag Sharko had copied into that file kept
	// the old image running, with nothing said.
	var valuesMove valuesVersionMove
	if entry.Version != before.Version && entry.RepoURL == before.RepoURL && entry.Chart == before.Chart {
		// Going below the catalog's version is a downgrade for every
		// cluster that follows the catalog: the same confirmation as an
		// upgrade for all clusters. A preview only says so.
		if cmp, ok := compareChartVersions(entry.Version, before.Version); ok && cmp < 0 {
			if req.DryRun {
				warnings = append(warnings, UpgradeDowngradePreviewWarning(req.Name, before.Version, entry.Version))
			} else if !req.ConfirmDowngrade {
				return nil, newUserFacingError(ErrUpgradeDowngradeNeedsConfirmation, CatalogEditDowngradeNeedsConfirmationMessage(req.Name, before.Version, entry.Version))
			}
		}
		var err error
		valuesMove, err = o.globalValuesAfterVersionMove(ctx, req.Name, entry, before.Version, entry.Version)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, valuesMove.prNotes...)
		warnings = append(warnings, valuesMove.warnings...)
	}

	title := fmt.Sprintf("Edit %s in the catalog", req.Name)

	if req.DryRun {
		previews := []FilePreview{{
			Path:   config.AddonCatalogPath,
			Action: "update",
			Diff:   o.buildFileDiff(config.AddonCatalogPath, existingCatalog, catalogBody, "update"),
		}}
		if valuesMove.changed {
			previews = append(previews, FilePreview{
				Path:   valuesMove.path,
				Action: "update",
				Diff:   o.buildFileDiff(valuesMove.path, valuesMove.original, valuesMove.updated, "update"),
			})
		}
		return &GitResult{
			DryRun: &DryRunResult{
				EffectiveAddons: []string{req.Name},
				FilesToWrite:    previews,
				PRTitle:         o.gitops.CommitPrefix + " " + strings.ToLower(title),
				SecretsToCreate: []string{},
			},
			Warnings: warnings,
		}, nil
	}

	files := map[string][]byte{config.AddonCatalogPath: catalogBody}
	if valuesMove.changed {
		files[valuesMove.path] = valuesMove.updated
	}
	meta := o.prMeta(req.AutoMerge, OpCodeCatalogEdit, title, "", req.Name)
	meta.Notes = append(append([]string{}, valuesMove.prNotes...), valuesMove.warnings...)
	gitResult, err := o.commitChangesWithMeta(ctx, files, nil, strings.ToLower(title), meta)
	if err != nil {
		return nil, fmt.Errorf("committing catalog edit to Git: %w", err)
	}
	gitResult.Warnings = append(gitResult.Warnings, warnings...)
	return gitResult, nil
}
