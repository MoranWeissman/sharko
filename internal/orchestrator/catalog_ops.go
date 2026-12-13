package orchestrator

// catalog_ops.go — the one way an addon gets into the org's catalog.
//
// Design doc docs/design/2026-07-30-v4-data-file-format.md
// §3 and §4. There are three doors into catalog.yaml and they all end up
// here, producing the same pull request with the same full entry:
//
//  1. Pick one from the Marketplace (the entry is pre-filled from the
//     curated list — set from_marketplace).
//  2. Add your own chart (chart location, version, namespace typed in).
//  3. Hand-edit the file in git (no code involved).
//
// One call can carry many addons, and it still makes ONE pull request —
// that is what the first-run wizard needs when somebody ticks five things.
// One call can also enable the addons on a cluster at the same time, which
// makes one pull request touching both catalog.yaml and
// cluster-addons/<name>.yaml: the reviewer sees the whole change in one diff, and
// one merge makes both true.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/MoranWeissman/sharko/internal/catalog"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/gitops"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/models"
)

// CatalogAddonInput describes ONE addon being added to the org's catalog.
//
// The entry written to catalog.yaml is self-contained, so RepoURL, Chart
// and Version must all end up set. FromMarketplace fills the ones the
// curated list can supply (chart location, default namespace, the
// needed-secrets list) so the caller only has to choose a version.
type CatalogAddonInput struct {
	Name string `json:"name"`

	// FromMarketplace copies the chart location, default namespace and
	// needed-secrets list out of the Marketplace's curated entry for this
	// name. Anything set explicitly below still wins. An unknown name is
	// an error rather than a silent empty entry — a pre-filled shortcut
	// that quietly filled in nothing would produce a broken catalog.
	FromMarketplace bool `json:"from_marketplace,omitempty"`

	RepoURL           string                          `json:"repo_url,omitempty"`
	Chart             string                          `json:"chart,omitempty"`
	Version           string                          `json:"version,omitempty"`
	Namespace         string                          `json:"namespace,omitempty"`
	Settings          *config.AddonSettings           `json:"settings,omitempty"`
	Secrets           []config.AddonSecretRequirement `json:"secrets,omitempty"`
	AdditionalSources []models.AddonSource            `json:"additional_sources,omitempty"`
	ExtraHelmValues   map[string]string               `json:"extra_helm_values,omitempty"`

	// Values are settings for the cluster named in EnableOnCluster. They are
	// written into values/clusters/<cluster>/<addon>.yaml in the same pull
	// request (merged onto the file when it already exists), and they count
	// when Sharko checks the addon's required values. Without a cluster there
	// is nowhere to put them, so a request that sets them without
	// EnableOnCluster is refused.
	Values map[string]interface{} `json:"values,omitempty"`
}

// AddToCatalogRequest adds one or more addons to catalog.yaml, optionally
// switching them on for a cluster in the same pull request.
type AddToCatalogRequest struct {
	// Addons is the list to add. One element is the ordinary single add;
	// several elements still produce exactly ONE pull request.
	Addons []CatalogAddonInput `json:"addons"`

	// EnableOnCluster, when set, also switches every addon in this request
	// on for that cluster — one pull request touching catalog.yaml and
	// cluster-addons/<name>.yaml together. Empty means catalog only.
	EnableOnCluster string `json:"enable_on_cluster,omitempty"`

	// Yes is the caller's confirmation, and it is REQUIRED whenever
	// EnableOnCluster is set — the same word EnableAddonV4 asks for, for
	// the same reason: that half of the request changes what runs on a
	// real cluster. A catalog-only add needs no confirmation; it only
	// opens a pull request against a list.
	Yes bool `json:"yes,omitempty"`

	DryRun bool `json:"dry_run,omitempty"`
	// AutoMerge is the per-request auto-merge decision. nil falls back to
	// the connection-level default.
	AutoMerge *bool `json:"auto_merge,omitempty"`
}

// CatalogValuesNeedClusterMessage is the sentence said when settings are sent
// to add-to-catalog with no cluster to put them on.
const CatalogValuesNeedClusterMessage = "settings are written to the cluster's own values file, so name the cluster to switch the addon on for. Without a cluster there is nowhere to put them."

// AddToCatalogResult reports what the pull request will do.
type AddToCatalogResult struct {
	*GitResult
	// Added names the addons written into catalog.yaml, sorted.
	Added []string `json:"added"`
	// AlreadyInCatalog names the addons that were already in catalog.yaml
	// exactly as asked. When it is set nothing was written and no pull
	// request was opened.
	AlreadyInCatalog []string `json:"already_in_catalog,omitempty"`
	// Message is a plain sentence for the caller when there is something to
	// say that the other fields do not (today: AlreadyInCatalog).
	Message string `json:"message,omitempty"`
	// Enabled names the addons also switched on, and on which cluster.
	// Empty when the request was catalog-only.
	Enabled []string `json:"enabled,omitempty"`
	Cluster string   `json:"cluster,omitempty"`
	// ResolvedVersions maps each added addon name to the version that
	// actually landed in catalog.yaml — the caller's own version when one
	// was sent, or the version Sharko filled in when a from_marketplace
	// entry arrived with none (buildCatalogEntry's newest-known-version
	// fallback). Before this field existed, a Marketplace add with no
	// version sent had no way to tell the caller which pin it committed —
	// the diff had it, but the response only ever named the addon (PR #658
	// follow-up: "add response carries names not the resolved version pin").
	// Empty on a dry run's preview branch — nothing has been resolved into
	// a durable result at that point, and DryRunResult.FilesToWrite already
	// shows the pin in the diff.
	ResolvedVersions map[string]string `json:"resolved_versions,omitempty"`
}

// AlreadyInCatalogMessage is what an add says when the addon is already in
// the catalog exactly as asked. Exported so tests pin it by exact text.
func AlreadyInCatalogMessage(names []string) string {
	if len(names) == 1 {
		return fmt.Sprintf("%s is already in your catalog, with the same chart, version and namespace. Nothing to do, and no pull request was opened.", names[0])
	}
	return fmt.Sprintf("%s are already in your catalog, with the same chart, version and namespace. Nothing to do, and no pull request was opened.", strings.Join(names, ", "))
}

// The error sentinels below are the machine-readable half of the
// add-to-catalog contract. Every one of them means "the caller asked for
// something that cannot work", never "an upstream failed" — the API layer
// maps them to 400/422 with a `code` field the UI branches on, and keeps
// 502 for a git host that actually broke (review finding B-1: these used
// to fall through to 502 and the wizard dead-ended on them).
var (
	// ErrAddonNotInMarketplace marks a from_marketplace add naming an addon
	// the curated list does not carry. Code: not_in_marketplace.
	ErrAddonNotInMarketplace = errors.New("addon not in the Marketplace")

	// ErrCatalogVersionUnknown marks a Marketplace add with no version
	// where Sharko also has no version data for the chart, so it cannot
	// fill one in. Code: version_required.
	ErrCatalogVersionUnknown = errors.New("no version data for this addon")

	// ErrCatalogEntryIncomplete marks a request entry that does not carry
	// enough to write a self-contained catalog entry — no chart location,
	// no chart name, no version on the type-it-yourself door.
	// Code: incomplete_entry.
	ErrCatalogEntryIncomplete = errors.New("catalog entry is incomplete")

	// ErrCatalogRequestInvalid marks a malformed request — no addons, an
	// addon with no name, the same addon twice, a name that could escape
	// the data folders. Code: invalid_request, rendered as 400.
	ErrCatalogRequestInvalid = errors.New("request cannot be read")

	// ErrCatalogConfirmationRequired marks an add-and-enable request that
	// did not set yes: true. Code: confirmation_required.
	ErrCatalogConfirmationRequired = errors.New("confirmation required")

	// ErrCatalogFileEmpty marks a catalog.yaml that exists in the repo but
	// holds nothing — a file somebody created (or emptied) by hand. It is
	// NOT the same as a missing file, which is the ordinary day-zero state
	// and never an error. Code: empty_catalog_file.
	ErrCatalogFileEmpty = errors.New("catalog.yaml is empty")
)

// The two operation codes the catalog pull requests are tracked under.
// They mirror prtracker.OpCatalogAdd / OpCatalogAddEnable, which is where
// the canonical list lives; the orchestrator cannot import prtracker (see
// pr_tracker_adapter.go), so these are hand copies — pinned against the
// originals by internal/api's op-code lockstep test, the same way
// OpAddonEnable's literal is handled in addon_ops_v4.go. A drift here would
// drop every catalog pull request into the dashboard's gray "other" bucket.
const (
	OpCodeCatalogAdd       = "catalog-add"
	OpCodeCatalogAddEnable = "catalog-add-enable"
	// OpCodeCatalogEdit and OpCodeCatalogDelete are the same kind of hand
	// copy of prtracker.OpCatalogEdit / OpCatalogDelete (see catalog_edit.go
	// / catalog_delete.go), pinned by the same op-code lockstep test.
	OpCodeCatalogEdit   = "catalog-edit"
	OpCodeCatalogDelete = "catalog-delete"
)

// CatalogFileEmptyMessage is the whole sentence a present-but-empty
// catalog.yaml gets, on the list, the get, and the add. Shared so the three
// surfaces cannot drift (review finding L: this used to be a 502).
const CatalogFileEmptyMessage = "catalog.yaml is in your repo but has nothing in it — it needs the two header lines first: apiVersion: sharko.dev/v1 and kind: AddonCatalog. Delete the file if you meant to start from scratch; Sharko treats a missing catalog.yaml as an empty catalog."

// CatalogFileEmptyError is the one error every door returns for a
// catalog.yaml that is in the repo but blank. errors.Is(err,
// ErrCatalogFileEmpty) is true, so the API still answers 422
// empty_catalog_file, and err.Error() is CatalogFileEmptyMessage alone. It
// used to be built as "%w: %s", which read "catalog.yaml is empty:
// catalog.yaml is in your repo but has nothing in it ..." (PRE-UP-8).
func CatalogFileEmptyError() error {
	return newUserFacingError(ErrCatalogFileEmpty, CatalogFileEmptyMessage)
}

// AddToCatalog writes the given addons into catalog.yaml — and, when
// EnableOnCluster is set, into cluster-addons/<name>.yaml too — and commits the
// lot as one pull request.
//
// A missing catalog.yaml is not an error: a fresh repo has no approved
// addons on purpose, and this call creates the file. An addon already in
// the catalog is overwritten in place, so re-adding is an update rather
// than a duplicate.
//
// Nothing is written unless everything checks out. A name that could escape
// the data folders, an entry missing its chart location, an unknown cluster
// or an addon whose required values are not set all fail before any branch
// exists.
func (o *Orchestrator) AddToCatalog(ctx context.Context, req AddToCatalogRequest) (*AddToCatalogResult, error) {
	if len(req.Addons) == 0 {
		return nil, fmt.Errorf("%w: name at least one addon to add to the catalog", ErrCatalogRequestInvalid)
	}
	// Switching an addon on changes what runs on a real cluster, so the
	// combined form asks for the same confirmation EnableAddonV4 asks for.
	// A catalog-only add does not: it opens a pull request against a list,
	// and the merge is the decision.
	if req.EnableOnCluster != "" && !req.Yes && !req.DryRun {
		return nil, fmt.Errorf(
			"%w: this also switches the addon on for %s, so send yes: true to confirm (or dry_run: true to see the change first)",
			ErrCatalogConfirmationRequired, req.EnableOnCluster)
	}

	// A repo carrying both layouts writes into the half nothing reads —
	// refuse before anything happens (review finding F4).
	if err := o.refuseOnMixedLayout(ctx); err != nil {
		return nil, err
	}

	// Resolve every entry first — no git reads, no writes, so a bad
	// request costs nothing.
	entries := make(map[string]config.AddonCatalogEntry, len(req.Addons))
	inputs := make(map[string]CatalogAddonInput, len(req.Addons))
	names := make([]string, 0, len(req.Addons))
	for _, in := range req.Addons {
		if len(in.Values) > 0 && req.EnableOnCluster == "" {
			return nil, fmt.Errorf("%w: %s", ErrCatalogRequestInvalid, CatalogValuesNeedClusterMessage)
		}
		if in.Name == "" {
			return nil, fmt.Errorf("%w: every addon in the request needs a name", ErrCatalogRequestInvalid)
		}
		// The addon name becomes a values/global/<addon>.yaml path segment
		// and a Kubernetes label key the moment it is enabled anywhere, so
		// it is checked at the point it enters the repo — the only place
		// that covers both.
		if err := checkV4PathSegment("addon", in.Name); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrCatalogRequestInvalid, err.Error())
		}
		if _, dup := entries[in.Name]; dup {
			return nil, fmt.Errorf("%w: addon %q is listed twice in the same request", ErrCatalogRequestInvalid, in.Name)
		}
		entry, err := o.buildCatalogEntry(ctx, in)
		if err != nil {
			return nil, err
		}
		entries[in.Name] = entry
		inputs[in.Name] = in
		names = append(names, in.Name)
	}
	sort.Strings(names)

	// Refuse an unknown cluster before any write, same as EnableAddonV4.
	var clusterPath string
	if req.EnableOnCluster != "" {
		var err error
		clusterPath, err = v4ClusterAddonsPath(req.EnableOnCluster)
		if err != nil {
			return nil, err
		}
		if !o.v4ClusterExists(ctx, req.EnableOnCluster) {
			return nil, fmt.Errorf("%w: %q", ErrV4ClusterNotFound, req.EnableOnCluster)
		}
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
		// A file that will not parse at all IS a hard stop — Sharko cannot
		// rewrite what it cannot read without losing somebody's entries.
		return nil, &catalogReadError{path: config.AddonCatalogPath, branch: o.gitops.BaseBranch, parse: true, err: err,
			text: fmt.Sprintf("reading %s: %v", config.AddonCatalogPath, err)}
	}
	if spec.Addons == nil {
		spec.Addons = make(map[string]config.AddonCatalogEntry)
	}
	// Is every entry in this request already in the catalog exactly as asked?
	// Then there is nothing to approve: no pull request is opened (walk 1,
	// L10: a second add of the same addon opened a pull request with no
	// changes in it and said "added").
	//
	// An addon that is already in the catalog keeps every part of its entry
	// this request did not set. The entry used to be replaced whole by one
	// built from the request, so adding an addon a second time deleted its
	// settings, its secrets (with the push block), its extra sources and its
	// extra Helm values, and the compare below called that a change.
	for name, entry := range entries {
		if old, there := spec.Addons[name]; there {
			entries[name] = keepUnsetCatalogFields(old, entry, inputs[name])
		}
	}

	// Check ONLY what this request is adding (review finding M2). The old
	// whole-file check meant one half-finished hand-edited entry — the kind
	// the read path happily shows as deployable: false — refused every
	// unrelated add, and named an addon the caller never mentioned. The
	// file's own structure is still checked, by the parse above and by
	// SaveAddonCatalog's schema validation below.
	for _, name := range names {
		if err := catalog.ValidateCatalogEntry(name, entries[name]); err != nil {
			return nil, err
		}
	}

	// Every version this request adds has to exist in its chart repository
	// (chart_version_check.go) — on the preview as well, so a preview never
	// passes what the real call would refuse. A repository Sharko cannot
	// reach does NOT stop an add: Sharko may simply have no route to a
	// repository that ArgoCD can reach, and the add never depended on that
	// route before. It is said out loud instead.
	//
	// The entry keeps the version as the chart repository spells it, and
	// this runs BEFORE the "already in your catalog" compare below, so
	// adding "v6.8.0" to a catalog that has "6.8.0" is "already there".
	var versionWarnings []string
	for _, name := range names {
		entry := entries[name]
		resolved, err := o.checkChartVersion(ctx, name, entry.RepoURL, entry.Chart, entry.Version)
		if err != nil {
			if errors.Is(err, ErrChartVersionLookupFailed) {
				versionWarnings = append(versionWarnings, catalogAddVersionNotCheckedWarningFor(err, name, entry.Version))
				continue
			}
			return nil, err
		}
		entry.Version = resolved
		entries[name] = entry
	}

	allAlreadyThere := true
	// versionMoves lists the addons this request moves to another chart
	// version, with the entry as it was. Their global values file follows.
	versionMoves := make(map[string]config.AddonCatalogEntry)
	for name, entry := range entries {
		old, there := spec.Addons[name]
		if there && entry.Version != old.Version && entry.RepoURL == old.RepoURL && entry.Chart == old.Chart {
			versionMoves[name] = old
		}
		if !there || !reflect.DeepEqual(old, entry) {
			allAlreadyThere = false
		}
	}
	for name, entry := range entries {
		spec.Addons[name] = entry
	}

	catalogBody, reformatted, err := writeCatalogFile(existingCatalog, spec, entries, names)
	if err != nil {
		return nil, fmt.Errorf("rendering %s: %w", config.AddonCatalogPath, err)
	}

	files := map[string][]byte{config.AddonCatalogPath: catalogBody}

	warnings := versionWarnings
	if reformatted {
		warnings = append(warnings, CatalogRewriteNote)
	}

	// Global-values scaffold (v4-walkfix W1 item 5, upgraded to real
	// smart-values generation in the v4 smartvalues wave): every addon
	// this request adds also gets values/global/<addon>.yaml written in
	// the SAME pull request — generated from the chart's official
	// values.yaml when a fetcher is wired (v4GenerateGlobalValues), a
	// comment-only stub otherwise — so the fleet-wide override file
	// exists from day one instead of only ever appearing the first time
	// somebody happens to set a value. A file that already exists
	// (hand-created, or from a previous add) is left completely
	// untouched: readFileForRewrite (not the lenient readFileIfExists) is
	// used for the existence check specifically so a transient read error
	// can never be misread as "does not exist" and clobber real content
	// with a blank stub.
	type valuesScaffold struct {
		path     string
		content  []byte
		original []byte // set when the file already exists and is being updated
	}
	var globalScaffolds []valuesScaffold
	var movedValues []valuesVersionMove
	// bodyNotes are the sentences about moved values files that the pull
	// request body carries, the same as an upgrade's.
	var bodyNotes []string
	// gPathByName is kept around for the combo's cluster-values seeding
	// below, so it can find each addon's global-values commit path
	// without recomputing it — and, more importantly, so it can look at
	// `files[gPath]` first: when this SAME request just generated the
	// global file (the common combo case — add-and-enable in one PR),
	// that freshly-generated content lives only in `files` until the
	// commit at the end, not in git yet. A git read at that point would
	// see nothing and the template block would go unseeded even though
	// the global file with the template IS part of this same pull
	// request.
	gPathByName := make(map[string]string, len(names))
	for _, name := range names {
		gPath, err := v4GlobalValuesPath(name)
		if err != nil {
			return nil, err
		}
		gPathByName[name] = gPath
		_, exists, err := o.readFileForRewrite(ctx, gPath)
		if err != nil {
			return nil, err
		}
		if exists {
			// The file is there already. It is only touched when this
			// request moves the addon to another chart version: then the
			// settings Sharko copied from the old chart follow the new one,
			// the same way an upgrade does it. Without this the chart moved
			// and the old image tag in this file kept the old image running.
			if before, moved := versionMoves[name]; moved {
				move, err := o.globalValuesAfterVersionMove(ctx, name, entries[name], before.Version, entries[name].Version)
				if err != nil {
					return nil, err
				}
				warnings = append(warnings, move.prNotes...)
				warnings = append(warnings, move.warnings...)
				bodyNotes = append(bodyNotes, move.prNotes...)
				bodyNotes = append(bodyNotes, move.warnings...)
				if move.changed {
					files[gPath] = move.updated
					movedValues = append(movedValues, move)
				}
			}
			continue
		}
		entry := entries[name]
		stub := o.v4GenerateGlobalValues(ctx, name, entry.RepoURL, entry.Chart, entry.Version)
		files[gPath] = stub
		globalScaffolds = append(globalScaffolds, valuesScaffold{path: gPath, content: stub})
	}

	var existingClusterAddons, updatedClusterAddons []byte
	var clusterValuesScaffolds []valuesScaffold
	// The Secrets Sharko would create on the cluster for the enable half
	// (names only). Stays [] for a catalog-only add: nothing runs anywhere.
	secretsToCreate := []string{}
	if req.EnableOnCluster != "" {
		// The assignment file is rewritten whole, so a swallowed read
		// error would open a pull request wiping every other addon on this
		// cluster.
		var readErr error
		existingClusterAddons, _, readErr = o.readFileForRewrite(ctx, clusterPath)
		if readErr != nil {
			return nil, readErr
		}
		updatedClusterAddons = existingClusterAddons

		view := catalog.BuildCatalogView(o.curated, spec)
		for _, name := range names {
			addonWarnings, err := o.checkEnableReady(ctx, req.EnableOnCluster, name, view[name], files[gPathByName[name]], inputs[name].Values)
			if err != nil {
				return nil, err
			}
			warnings = append(warnings, addonWarnings...)
			secretsToCreate = append(secretsToCreate, v4PushSecretsToCreate(view[name], req.EnableOnCluster)...)

			updatedClusterAddons, err = gitops.SetClusterAddonsAddon(
				updatedClusterAddons, req.EnableOnCluster, name, true, nil, nil)
			if err != nil {
				return nil, fmt.Errorf("updating %s: %w", clusterPath, err)
			}

			// Per-cluster values scaffold (v4-walkfix W1 item 6), symmetric
			// with the global scaffold above: the combo's enable half also
			// creates values/clusters/<cluster>/<addon>.yaml when it does
			// not exist yet, so both layers the engine reads exist from the
			// moment an addon starts running on a cluster. Same
			// never-overwrite rule via readFileForRewrite.
			cPath, err := v4ClusterValuesPath(req.EnableOnCluster, name)
			if err != nil {
				return nil, err
			}
			cRaw, cExists, err := o.readFileForRewrite(ctx, cPath)
			if err != nil {
				return nil, err
			}
			if sent := inputs[name].Values; len(sent) > 0 {
				// The caller sent settings for this cluster: they go into the
				// cluster's values file, merged onto what is there (never
				// replacing it), the same as a plain enable with values.
				cur, perr := parseYAMLMap(cRaw)
				if perr != nil {
					return nil, fmt.Errorf("parsing existing %s: %w", cPath, perr)
				}
				merged := deepCopyYAMLMap(cur)
				deepMergeYAMLMaps(merged, sent)
				body, merr := marshalYAMLMap(merged)
				if merr != nil {
					return nil, fmt.Errorf("rendering %s: %w", cPath, merr)
				}
				files[cPath] = body
				sc := valuesScaffold{path: cPath, content: body}
				if cExists {
					sc.original = cRaw
				}
				clusterValuesScaffolds = append(clusterValuesScaffolds, sc)
			} else if !cExists {
				// Prefer the global content this same request just wrote
				// (still only in `files`, not yet committed); fall back to
				// a git read for the ordinary case — the global file
				// already existed from an earlier add.
				globalContent := files[gPathByName[name]]
				if len(globalContent) == 0 {
					globalContent, _ = o.readFileIfExists(ctx, gPathByName[name])
				}
				cStub := seedV4ClusterValuesStubFromGlobal(name, req.EnableOnCluster, globalContent)
				files[cPath] = cStub
				clusterValuesScaffolds = append(clusterValuesScaffolds, valuesScaffold{path: cPath, content: cStub})
			}
		}
		files[clusterPath] = updatedClusterAddons
	}

	title := addToCatalogTitle(names, req.EnableOnCluster)

	// Nothing would change: every entry is already there as asked, no new
	// values file is needed, and (for add-and-enable) the cluster already has
	// the addon on. Say so and open nothing.
	if allAlreadyThere && len(globalScaffolds) == 0 && len(clusterValuesScaffolds) == 0 &&
		(req.EnableOnCluster == "" || bytes.Equal(existingClusterAddons, updatedClusterAddons)) {
		return &AddToCatalogResult{
			GitResult:        &GitResult{Warnings: warnings},
			Added:            []string{},
			AlreadyInCatalog: names,
			Message:          AlreadyInCatalogMessage(names),
			Enabled:          nil,
			Cluster:          req.EnableOnCluster,
		}, nil
	}

	if req.DryRun {
		previews := []FilePreview{{
			Path:   config.AddonCatalogPath,
			Action: fileActionFromExists(existingCatalog),
			Diff:   o.buildFileDiff(config.AddonCatalogPath, existingCatalog, catalogBody, fileActionFromExists(existingCatalog)),
		}}
		for _, s := range globalScaffolds {
			previews = append(previews, FilePreview{
				Path:   s.path,
				Action: "create",
				Diff:   o.buildFileDiff(s.path, nil, s.content, "create"),
			})
		}
		for _, m := range movedValues {
			previews = append(previews, FilePreview{
				Path:   m.path,
				Action: "update",
				Diff:   o.buildFileDiff(m.path, m.original, m.updated, "update"),
			})
		}
		if req.EnableOnCluster != "" {
			previews = append(previews, FilePreview{
				Path:   clusterPath,
				Action: fileActionFromExists(existingClusterAddons),
				Diff:   o.buildFileDiff(clusterPath, existingClusterAddons, updatedClusterAddons, fileActionFromExists(existingClusterAddons)),
			})
			for _, s := range clusterValuesScaffolds {
				action := "create"
				if s.original != nil {
					action = "update"
				}
				previews = append(previews, FilePreview{
					Path:   s.path,
					Action: action,
					Diff:   o.buildFileDiff(s.path, s.original, s.content, action),
				})
			}
		}
		return &AddToCatalogResult{
			GitResult: &GitResult{
				DryRun: &DryRunResult{
					EffectiveAddons: names,
					FilesToWrite:    previews,
					PRTitle:         o.gitops.CommitPrefix + " " + strings.ToLower(title),
					SecretsToCreate: secretsToCreate,
				},
				Warnings: warnings,
			},
			Added:   names,
			Enabled: enabledNames(names, req.EnableOnCluster),
			Cluster: req.EnableOnCluster,
		}, nil
	}

	// One addon in the request gets its name on the tracked pull request so
	// the dashboard can show it; a batch has no single addon to name.
	trackedAddon := ""
	if len(names) == 1 {
		trackedAddon = names[0]
	}
	opCode := OpCodeCatalogAdd
	if req.EnableOnCluster != "" {
		opCode = OpCodeCatalogAddEnable
	}

	meta := o.prMeta(req.AutoMerge, opCode, title, req.EnableOnCluster, trackedAddon)
	meta.Notes = bodyNotes
	gitResult, err := o.commitChangesWithMeta(ctx, files, nil, strings.ToLower(title), meta)
	if err != nil {
		return nil, fmt.Errorf("committing catalog change to Git: %w", err)
	}
	gitResult.Warnings = append(gitResult.Warnings, warnings...)

	resolvedVersions := make(map[string]string, len(names))
	for _, name := range names {
		resolvedVersions[name] = entries[name].Version
	}

	return &AddToCatalogResult{
		GitResult:        gitResult,
		Added:            names,
		Enabled:          enabledNames(names, req.EnableOnCluster),
		Cluster:          req.EnableOnCluster,
		ResolvedVersions: resolvedVersions,
	}, nil
}

// chartRepoSchemeOK reports whether a chart repository address starts with a
// scheme Helm can pull from: https, oci, or plain http (an in-house chart
// museum). ftp://, file://, ssh:// and the like were accepted and opened a pull
// request that could never install (walk 8, L01).
func chartRepoSchemeOK(repo string) bool {
	r := strings.ToLower(strings.TrimSpace(repo))
	return strings.HasPrefix(r, "https://") || strings.HasPrefix(r, "oci://") || strings.HasPrefix(r, "http://")
}

// enabledNames returns names when a cluster was named, nil otherwise.
func enabledNames(names []string, cluster string) []string {
	if cluster == "" {
		return nil
	}
	return names
}

// addToCatalogTitle writes the pull-request title in plain words.
func addToCatalogTitle(names []string, cluster string) string {
	var what string
	switch {
	case len(names) == 1:
		what = fmt.Sprintf("Add %s to the catalog", names[0])
	default:
		what = fmt.Sprintf("Add %d addons to the catalog", len(names))
	}
	if cluster == "" {
		return what
	}
	if len(names) == 1 {
		return fmt.Sprintf("%s and enable it on %s", what, cluster)
	}
	return fmt.Sprintf("%s and enable them on %s", what, cluster)
}

// buildCatalogEntry turns one request item into the entry written to
// catalog.yaml, filling from the Marketplace's curated list when asked.
func (o *Orchestrator) buildCatalogEntry(ctx context.Context, in CatalogAddonInput) (config.AddonCatalogEntry, error) {
	entry := config.AddonCatalogEntry{
		RepoURL:           in.RepoURL,
		Chart:             in.Chart,
		Version:           in.Version,
		Namespace:         in.Namespace,
		Settings:          in.Settings,
		Secrets:           in.Secrets,
		AdditionalSources: in.AdditionalSources,
		ExtraHelmValues:   in.ExtraHelmValues,
	}

	if in.FromMarketplace {
		curatedEntry, ok := o.curatedEntry(in.Name)
		if !ok {
			return config.AddonCatalogEntry{}, fmt.Errorf(
				"%w: %q — the Marketplace has no entry to copy, so give the chart location and version yourself",
				ErrAddonNotInMarketplace, in.Name)
		}
		if entry.RepoURL == "" {
			entry.RepoURL = curatedEntry.Repo
		}
		if entry.Chart == "" {
			entry.Chart = curatedEntry.Chart
		}
		if entry.Namespace == "" {
			entry.Namespace = curatedEntry.DefaultNamespace
		}
		if len(entry.Secrets) == 0 {
			entry.Secrets = catalog.CuratedSecretsForEntry(curatedEntry.Secrets)
		}
	}

	// A namespace the cluster would refuse must not get as far as a pull
	// request: it would be approved in Git and then never deploy.
	if entry.Namespace != "" && !models.IsValidNamespaceName(entry.Namespace) {
		return config.AddonCatalogEntry{}, fmt.Errorf(
			"%w: the namespace %q does not fit. %s", ErrCatalogRequestInvalid, entry.Namespace, models.InvalidNamespaceMessage)
	}

	if entry.RepoURL == "" {
		return config.AddonCatalogEntry{}, fmt.Errorf(
			"%w: addon %q needs a chart repository URL (https:// or oci://)", ErrCatalogEntryIncomplete, in.Name)
	}
	if !chartRepoSchemeOK(entry.RepoURL) {
		return config.AddonCatalogEntry{}, fmt.Errorf(
			"%w: addon %q has a chart repository address that is not one Sharko can use. It must start with https:// or oci://",
			ErrCatalogEntryIncomplete, in.Name)
	}
	if entry.Chart == "" {
		return config.AddonCatalogEntry{}, fmt.Errorf(
			"%w: addon %q needs a chart name", ErrCatalogEntryIncomplete, in.Name)
	}

	// The Marketplace deliberately ships no version — a version baked into
	// a signed artefact goes stale — so the curated entry cannot supply one.
	// The version still has to LAND in catalog.yaml, because an approved
	// entry is complete and the reviewer of the pull request has to see
	// exactly what enters the org (design doc §1).
	//
	// So when the Marketplace door sends no version, Sharko fills in the
	// newest version it knows for the chart — the same freshness data the
	// version picker shows — and that resolved pin is what goes in the diff.
	// Before this, the wizard's Marketplace pick and the add-and-enable
	// combo both sent no version and dead-ended on a 502 (review B-1).
	if entry.Version == "" && in.FromMarketplace && o.latestVersionFn != nil {
		if v, ok := o.latestVersionFn(ctx, in.Name, entry.RepoURL, entry.Chart); ok {
			entry.Version = strings.TrimSpace(v)
		}
	}
	if entry.Version == "" {
		if in.FromMarketplace {
			// Sharko genuinely has nothing to fill in — an oci:// registry
			// it cannot read an index from, or a chart repo that was down
			// the last time it looked. Say so, and ask.
			return config.AddonCatalogEntry{}, fmt.Errorf(
				"%w: pick a version — Sharko has no version data for %s", ErrCatalogVersionUnknown, in.Name)
		}
		return config.AddonCatalogEntry{}, fmt.Errorf(
			"%w: addon %q needs a version — pick one from the chart's available versions", ErrCatalogEntryIncomplete, in.Name)
	}

	return entry, nil
}

// curatedEntry looks one addon up in the Marketplace's curated list.
func (o *Orchestrator) curatedEntry(name string) (catalog.CatalogEntry, bool) {
	if o.curated == nil {
		return catalog.CatalogEntry{}, false
	}
	for _, e := range o.curated.Entries() {
		if e.Name == name {
			return e, true
		}
	}
	return catalog.CatalogEntry{}, false
}

// checkEnableReady runs the same semantic validation EnableAddonV4 runs, so
// the combined add-and-enable pull request cannot promise something the
// plain enable would refuse. Returns the non-blocking warnings.
//
// pendingGlobal is the addon's global values file as this same pull request
// writes it, when it writes one: that file is not in git yet, but once the
// pull request is merged it is what a plain enable would read. submitted is
// the settings the caller sent for the cluster.
func (o *Orchestrator) checkEnableReady(ctx context.Context, clusterName, addonName string, entry catalog.CatalogAddon, pendingGlobal []byte, submitted map[string]interface{}) ([]string, error) {
	if !entry.Deployable {
		return nil, &V4SemanticValidationError{
			Cluster:  clusterName,
			Addon:    addonName,
			Problems: incompleteEntryProblems(addonName, entry.MissingFields),
			Code:     CodeIncompleteEntry,
		}
	}

	globalValuesPath, err := v4GlobalValuesPath(addonName)
	if err != nil {
		return nil, err
	}
	clusterValuesPath, err := v4ClusterValuesPath(clusterName, addonName)
	if err != nil {
		return nil, err
	}

	globalRaw := pendingGlobal
	if len(globalRaw) == 0 {
		globalRaw, _ = o.readFileIfExists(ctx, globalValuesPath)
	}
	clusterRaw, _ := o.readFileIfExists(ctx, clusterValuesPath)

	globalValues, err := parseYAMLMap(globalRaw)
	if err != nil {
		return nil, fmt.Errorf("parsing existing %s: %w", globalValuesPath, err)
	}
	clusterValues, err := parseYAMLMap(clusterRaw)
	if err != nil {
		return nil, fmt.Errorf("parsing existing %s: %w", clusterValuesPath, err)
	}

	mergedValues := deepCopyYAMLMap(globalValues)
	deepMergeYAMLMaps(mergedValues, clusterValues)
	if len(submitted) > 0 {
		deepMergeYAMLMaps(mergedValues, submitted)
	}

	problems, warnings := o.validateV4AddonInputs(entry, mergedValues)
	// Same order as EnableAddonV4: the secret-delivery checks only run when
	// nothing else is wrong.
	if len(problems) == 0 {
		problems = o.v4SecretDeliveryProblems(ctx, entry, clusterName)
	}
	if len(problems) > 0 {
		return nil, &V4SemanticValidationError{Cluster: clusterName, Addon: addonName, Problems: problems}
	}
	return warnings, nil
}

// CatalogAddVersionNotCheckedWarning is said when an addon is added while
// Sharko cannot reach its chart repository to confirm the version.
func CatalogAddVersionNotCheckedWarning(addon, version string) string {
	return fmt.Sprintf(
		"Sharko could not reach the chart repository of %s, so it did not check that version %s exists. If the version is wrong, ArgoCD will not be able to install it.",
		addon, version)
}

// CatalogAddVersionNotCheckedNeedsLoginWarning is said when an addon is
// added while its chart repository asks for a sign-in. Sharko did reach the
// repository, so "could not reach" would not be true.
func CatalogAddVersionNotCheckedNeedsLoginWarning(addon, version string) string {
	return fmt.Sprintf(
		"The chart repository of %s asks for a sign-in, and Sharko cannot sign in to a chart repository yet, so it did not check that version %s exists. If the version is wrong, ArgoCD will not be able to install it.",
		addon, version)
}

// CatalogAddVersionNotCheckedTooLargeWarning is said when an addon is added
// while its chart repository's list of versions is too big to read.
func CatalogAddVersionNotCheckedTooLargeWarning(addon, version string) string {
	return fmt.Sprintf(
		"The list of versions in the chart repository of %s is bigger than %s, the most Sharko reads, so it did not check that version %s exists. If the version is wrong, ArgoCD will not be able to install it.",
		addon, ChartIndexMaxSizeText, version)
}

// catalogAddVersionNotCheckedWarningFor picks the warning that says why the
// version could not be checked.
func catalogAddVersionNotCheckedWarningFor(err error, addon, version string) string {
	switch {
	case errors.Is(err, ErrChartRepoNeedsLogin):
		return CatalogAddVersionNotCheckedNeedsLoginWarning(addon, version)
	case errors.Is(err, ErrChartIndexTooLarge):
		return CatalogAddVersionNotCheckedTooLargeWarning(addon, version)
	}
	return CatalogAddVersionNotCheckedWarning(addon, version)
}

// readCatalog reads and parses the org's catalog.yaml. A file that does not
// exist yet is NOT an error — a fresh repo has approved nothing, and the
// first add creates the file.
//
// A file that DOES exist but holds nothing is a different story: somebody
// made it (or emptied it) and it is missing the two header lines. That gets
// ErrCatalogFileEmpty and plain words about what to put in it, instead of
// the loader's "missing apiVersion" wrapped up as a gateway error.
func (o *Orchestrator) readCatalog(ctx context.Context) (config.AddonCatalogSpec, error) {
	data, err := o.git.GetFileContent(ctx, config.AddonCatalogPath, o.gitops.BaseBranch)
	if err != nil {
		if errors.Is(err, gitprovider.ErrFileNotFound) {
			return config.AddonCatalogSpec{}, nil
		}
		return config.AddonCatalogSpec{}, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return config.AddonCatalogSpec{}, CatalogFileEmptyError()
	}
	spec, err := config.LoadAddonCatalog(data)
	if err != nil {
		// Git gave the file back; it is the file that is wrong (a YAML
		// error or a break of the catalog schema). The answer says the
		// file is not valid, not that Sharko could not read it.
		return config.AddonCatalogSpec{}, &catalogReadError{path: config.AddonCatalogPath, branch: o.gitops.BaseBranch, parse: true, err: err,
			text: fmt.Sprintf("reading %s: %v", config.AddonCatalogPath, err)}
	}
	return spec, nil
}

// keepUnsetCatalogFields is what makes a second add of an addon safe. old is
// the entry already in catalog.yaml, built is the entry made from the request
// (with anything the Marketplace filled in), in is the request itself. Every
// part the REQUEST did not set comes back from old; a part the request did set
// wins.
//
// The Marketplace fill-ins count as "not set": they are Sharko's guess for a
// brand-new entry and must not overwrite what the catalog already says, and
// a second add must not quietly move the version to the newest one.
func keepUnsetCatalogFields(old, built config.AddonCatalogEntry, in CatalogAddonInput) config.AddonCatalogEntry {
	if in.RepoURL == "" {
		built.RepoURL = old.RepoURL
	}
	if in.Chart == "" {
		built.Chart = old.Chart
	}
	if in.Version == "" {
		built.Version = old.Version
	}
	if in.Namespace == "" {
		built.Namespace = old.Namespace
	}
	if in.Settings == nil {
		built.Settings = old.Settings
	}
	if len(in.Secrets) == 0 {
		built.Secrets = old.Secrets
	}
	if len(in.AdditionalSources) == 0 {
		built.AdditionalSources = old.AdditionalSources
	}
	if len(in.ExtraHelmValues) == 0 {
		built.ExtraHelmValues = old.ExtraHelmValues
	}
	return built
}

// valuesVersionMove is what happened to an addon's global values file when
// its catalog version was moved by a door other than the upgrade.
type valuesVersionMove struct {
	path     string
	original []byte
	updated  []byte
	changed  bool
	warnings []string
	// prNotes are the sentences only the pull request body needs (the
	// settings the move removed). They go to the answer's warnings too.
	prNotes []string
}

// globalValuesAfterVersionMove runs the upgrade's "values follow the chart
// defaults" step (followDefaultsInGlobalValues) for a version change made
// through catalog edit or add-to-catalog. Those two doors move the chart for
// every cluster exactly like an upgrade does, so they owe the same care: a
// setting Sharko copied from the old chart moves to the new chart's default,
// a setting the new chart no longer has and nobody changed is removed, a
// setting a person changed is kept and named in a warning, and a file Sharko
// did not write is never edited.
//
// The error is the new chart's values.schema.json refusing the result
// (ErrUpgradeValuesRefusedBySchema): the caller opens no pull request, the
// same as the upgrade.
func (o *Orchestrator) globalValuesAfterVersionMove(ctx context.Context, addon string, entry config.AddonCatalogEntry, oldVersion, newVersion string) (valuesVersionMove, error) {
	gPath, err := v4GlobalValuesPath(addon)
	if err != nil {
		return valuesVersionMove{}, nil
	}
	state := &upgradeV4State{
		valuesOriginal: map[string][]byte{},
		valuesCurrent:  map[string][]byte{},
	}
	if err := o.followDefaultsInGlobalValues(ctx, state, addon, entry, oldVersion, newVersion); err != nil {
		return valuesVersionMove{}, err
	}
	move := valuesVersionMove{
		path:     gPath,
		original: state.valuesOriginal[gPath],
		updated:  state.valuesCurrent[gPath],
		warnings: state.warnings,
		prNotes:  state.prNotes,
	}
	move.changed = move.updated != nil && !bytes.Equal(move.original, move.updated)
	return move, nil
}
