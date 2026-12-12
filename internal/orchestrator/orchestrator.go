package orchestrator

import (
	"context"
	"io/fs"
	"sync"
	"time"

	"github.com/MoranWeissman/sharko/internal/appsets"
	"github.com/MoranWeissman/sharko/internal/catalog"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/providers"
)

// ArgocdClient is the subset of ArgoCD operations the orchestrator needs.
type ArgocdClient interface {
	ListClusters(ctx context.Context) ([]models.ArgocdCluster, error)
	RegisterCluster(ctx context.Context, name, server string, caData []byte, token string, labels map[string]string) error
	DeleteCluster(ctx context.Context, serverURL string) error
	UpdateClusterLabels(ctx context.Context, serverURL string, labels map[string]string) error
	SyncApplication(ctx context.Context, appName string) error
	CreateProject(ctx context.Context, projectJSON []byte) error
	CreateApplication(ctx context.Context, appJSON []byte) error
	AddRepository(ctx context.Context, repoURL, username, password string) error
	GetApplication(ctx context.Context, name string) (*models.ArgocdApplication, error)
	// ListApplications returns all applications visible to the token. Used by
	// the bootstrap-app probe (V2-cleanup-11.2): ArgoCD answers GET on a
	// non-existent app with 403 (not 404) for apiKey tokens, so the probe
	// LISTs and filters by name instead of GET-by-name — a missing app is then
	// an empty filter result (offer init), not a phantom permission error.
	ListApplications(ctx context.Context) ([]models.ArgocdApplication, error)
}

// ArgoSecretManager is the interface the orchestrator uses for ArgoCD
// cluster-secret metadata operations that are NOT covered by the cluster
// reconciler — i.e. adopt / unadopt label + annotation manipulation. It is
// defined here (not in internal/argosecrets) to avoid an import cycle:
// orchestrator must not import argosecrets. The adapter in internal/api
// bridges the two packages.
//
// The orchestrator does NOT create or update cluster Secrets pre-merge —
// the reconciler owns Secret lifecycle. Adopt / unadopt remain
// orchestrator concerns because they mutate ArgoCD-side metadata
// (managed-by label + adopted annotation) on a per-operation basis that
// the periodic reconciler does not own.
type ArgoSecretManager interface {
	SetAnnotation(ctx context.Context, name, key, value string) error
	GetAnnotation(ctx context.Context, name, key string) (string, error)
	GetManagedByLabel(ctx context.Context, name string) (string, error)
	Unadopt(ctx context.Context, name string) error
	// Ensure creates or updates the ArgoCD cluster Secret for spec. Used by
	// the kubeconfig registration path to write the Secret directly from the
	// pasted credentials (V2-cleanup-8.2) — those credentials never reach the
	// secrets backend the reconciler reads from, so the reconciler can never
	// create the Secret for them. Returns (changed, error).
	Ensure(ctx context.Context, spec ArgoSecretSpec) (bool, error)

	// GetClusterSecretDetail reads the live ArgoCD cluster Secret's metadata
	// (never its credential material) so a v4 write can run the takeover
	// preflight before it touches anything. Mirrors
	// argosecrets.Manager.GetClusterSecretDetail; the api-layer adapter
	// converts argosecrets.ClusterSecretDetail to ClusterSecretDetail.
	GetClusterSecretDetail(ctx context.Context, name string) (ClusterSecretDetail, error)

	// TakeOverClusterSecret makes Sharko the owner of an ArgoCD cluster
	// Secret somebody else (or nobody) set up — the same in-place relabel
	// TakeoverClusterGit's Git write pairs with, and what AdoptClusters'
	// v4 branch uses for the ownership swap after its adoption PR merges.
	// Mirrors argosecrets.Manager.TakeOverClusterSecret; the api-layer
	// adapter converts argosecrets.TakeOverResult to TakeOverResult.
	TakeOverClusterSecret(ctx context.Context, name string, preserveLegacyLabels bool, takenOverAt string, legacyKeyFn func(key string) bool) (TakeOverResult, error)
}

// ClusterSecretDetail mirrors argosecrets.ClusterSecretDetail (the
// read-only view of a live ArgoCD cluster Secret the takeover preflight
// works from) but is defined locally so the orchestrator stays free of an
// argosecrets import — same pattern as ArgoSecretSpec mirrors
// argosecrets.ClusterSecretSpec. Credential material ("config" in the
// Secret's Data) is never read into this type, only metadata.
type ClusterSecretDetail struct {
	// Found is false when no Secret with that name exists.
	Found bool
	// Name / Server are the cluster's identity as ArgoCD records it.
	Name   string
	Server string
	// Labels / Annotations are the live metadata, copied.
	Labels      map[string]string
	Annotations map[string]string
	// ManagedBy is the app.kubernetes.io/managed-by value ("" when unset).
	ManagedBy string
	// Adopted reports whether the Secret carries an adopted marker under
	// any of the three historical key spellings.
	Adopted bool
	// ForeignOwner* mirror argosecrets.DetectForeignOwner for this same
	// object. Confidence is "hard" or "soft" (plain string here — the
	// orchestrator cannot import argosecrets.OwnerConfidence).
	ForeignOwnerAppName    string
	ForeignOwnerConfidence string
	ForeignOwnerFound      bool
}

// TakeOverResult mirrors argosecrets.TakeOverResult — what the ownership
// swap on a live ArgoCD cluster Secret actually did.
type TakeOverResult struct {
	// Found is false when there is no Secret to take over.
	Found bool
	// AlreadyOwned is true when Sharko already owned the connection, so the
	// call did nothing. Re-running is safe.
	AlreadyOwned bool
	// Changed is true when a write was issued.
	Changed bool
	// PreservedLabels are the previous owner's labels carried over verbatim.
	PreservedLabels map[string]string
	// DroppedLabels are the previous owner's labels removed because the
	// caller explicitly asked not to preserve them.
	DroppedLabels map[string]string
	// ProtectionRepaired is true when Sharko already owned the connection
	// but the record of which labels came from the previous owner was
	// missing, and this call wrote it back.
	ProtectionRepaired bool
	// Server is the cluster's API address, unchanged by the swap.
	Server string
}

// ArgoSecretSpec mirrors argosecrets.ClusterSecretSpec but is defined locally
// to keep the orchestrator free from argosecrets imports. The api-layer
// adapter (api/argo_adapter.go) converts it to argosecrets.ClusterSecretSpec.
type ArgoSecretSpec struct {
	Name    string
	Server  string
	Region  string
	RoleARN string
	// CAData is the base64-encoded PEM CA bundle (same encoding the
	// reconciler uses). Written into tlsClientConfig.caData.
	CAData string
	// Token is a static bearer token. When set, the Secret is written in
	// ArgoCD's bearerToken shape (the kubeconfig registration path).
	Token string
	// CertData / KeyData are the base64-encoded PEM client certificate pair
	// (same encoding as CAData). When BOTH are set, the Secret is written in
	// ArgoCD's plain-TLS shape — cert pair takes precedence over Token
	// (V2-cleanup-56.1, kind / kubeadm / on-prem kubeconfigs).
	CertData    string
	KeyData     string
	Labels      map[string]string
	Annotations map[string]string
}

// PRTracker is the subset of prtracker.Tracker needed by the orchestrator.
// Defined locally (not in internal/prtracker) to avoid importing prtracker
// from orchestrator — the API layer wires the concrete implementation in
// via SetPRTracker. Following the same adapter pattern used for
// ArgoSecretManager.
type PRTracker interface {
	TrackPR(ctx context.Context, pr TrackedPR) error
}

// PRTrackLookup is an optional extra a PRTracker can have: it says whether a
// pull request is recorded already, so a re-run of an adopt or take over
// records only a pull request that was lost, and never overwrites one.
type PRTrackLookup interface {
	IsTracked(ctx context.Context, prID int) (bool, error)
}

// EventEmitter is the subset of events.EventRecorder the orchestrator needs
// to emit a Kubernetes Warning event on a genuine operational failure (V3 E1).
// Defined locally (not importing internal/events) to keep the orchestrator
// decoupled, mirroring the PRTracker / ArgoSecretManager adapter pattern.
// The API layer wires the concrete recorder in via SetEventEmitter; nil is a
// silent no-op (out-of-cluster / dev mode), so every call site is nil-safe.
type EventEmitter interface {
	// Emit records one event. eventType is "Normal" or "Warning"; reason is a
	// stable UpperCamelCase constant; message is plain-English (NEVER any
	// secret material).
	Emit(reason, message, eventType string)
}

// TrackedPR is the orchestrator-side mirror of prtracker.PRInfo. We
// declare it locally so the orchestrator stays free of an import on
// internal/prtracker. The API-side adapter converts this to PRInfo.
type TrackedPR struct {
	PRID       int
	PRUrl      string
	PRBranch   string
	PRTitle    string
	PRBase     string
	Cluster    string
	Addon      string
	Operation  string
	User       string
	Source     string
	CreatedAt  time.Time
	LastStatus string
	// FollowUp mirrors prtracker.PRInfo.FollowUp: the after-merge work a
	// remove or un-adopt pull request carries. nil for every other PR.
	FollowUp *ClusterFollowUp
}

// ClusterFollowUp is the orchestrator-side mirror of
// prtracker.ClusterFollowUp. See there for what each field means.
type ClusterFollowUp struct {
	Cleanup           string
	KeepConnection    bool
	CredentialKey     string
	CredentialsSource string
	CredentialRoleARN string
	// Finish is FinishAdopt or FinishTakeover for an adopt or take over
	// pull request, empty otherwise. PreserveLegacyLabels is the take over
	// choice to keep the old owner's labels.
	Finish               string
	PreserveLegacyLabels bool
	// AlsoClusters lists the other clusters a batch adopt pull request
	// brings in, besides the one in the tracked pull request's Cluster.
	AlsoClusters []string
	// PRID is the pull request this follow-up finishes. Not stored with
	// the tracked PR (the PR has its own number); the finish sets it so a
	// hand-back only takes off its own pull request's keep mark (EP3 dry
	// run round S, S4). 0 when there is no pull request.
	PRID int
}

// Finish kinds for ClusterFollowUp.Finish. Kept in lockstep with
// prtracker.FinishAdopt and prtracker.FinishTakeover.
const (
	FinishAdopt    = "adopt"
	FinishTakeover = "takeover"
)

// PRMetadata describes the PR-level metadata needed to track a PR
// once commitChanges creates it. Filled in by the orchestrator
// operation (RegisterCluster, AddAddon, etc.) so a single TrackPR
// call is made centrally rather than scattered across handlers.
type PRMetadata struct {
	OperationCode string // canonical enum — see prtracker.Op* constants
	Cluster       string
	Addon         string
	Title         string // human-readable PR title (defaults to commitMsg when empty)
	User          string // author/actor (set by handler-derived ctx; "system" when unknown)
	Source        string // ui, cli, api — defaults to "api" in handlers

	// AutoMergeOverride lets a single operation override the connection-
	// level PRAutoMerge default for THIS PR only. nil means "fall back
	// to o.gitops.PRAutoMerge"; non-nil wins. Resolved inside
	// commitChangesWithMeta via resolveAutoMerge — never mutate
	// o.gitops.PRAutoMerge (shared state across concurrent requests).
	AutoMergeOverride *bool

	// FollowUp is the after-merge work this PR carries (remove-cluster and
	// unadopt-cluster only). Copied onto the tracked PR so the merge hook
	// can finish the job when a person merges the PR later.
	FollowUp *ClusterFollowUp

	// BeforeTrack runs once the pull request exists and before it is
	// recorded in the PR tracker. Adopt and take over put their waiting
	// mark on here, so a crash between the two leaves a mark that names the
	// pull request (EP3 dry run round S, S7). An error does not stop the
	// tracking; it stops the auto-merge and comes back as
	// ErrMarkNotWritten.
	BeforeTrack func(ctx context.Context, res *GitResult) error

	// Notes are plain sentences the pull request body lists under "Please
	// check" (an upgrade: the settings it removed from a values file, and
	// its warnings), so a reviewer reads them before merging.
	Notes []string
}

// Orchestrator coordinates multi-step operations across providers, ArgoCD,
// and Git to execute cluster and addon management workflows.
type Orchestrator struct {
	gitMu         *sync.Mutex // shared across all orchestrator instances — serializes Git operations
	credProvider  providers.ClusterCredentialsProvider
	argocd        ArgocdClient
	git           gitprovider.GitProvider
	gitops        GitOpsConfig
	paths         RepoPathsConfig
	templateFS    fs.FS
	secretDefs    map[string]AddonSecretDefinition // addon name → definition
	secretFetcher SecretValueFetcher
	// pushSecretSourceFn opens the secrets store addon secrets come from,
	// for the enable gate's "can this value be read?" check
	// (push_source_gate.go). nil = no store set up.
	pushSecretSourceFn PushSecretSourceFn
	remoteClientFn     RemoteClientFactory
	defaultAddons      map[string]bool   // addon name → enabled (merged into RegisterCluster when req.Addons is empty)
	drainSleep         time.Duration     // wait after label removal in DeregisterCluster; overridable in tests
	argoSecretManager  ArgoSecretManager // optional — adopt/unadopt ArgoCD cluster-secret metadata only (reconciler owns Secret lifecycle)
	defaultRoleARN     string            // connection-level default RoleARN, held for SetArgoSecretManager back-compat
	prTracker          PRTracker         // optional — tracks every commitChanges-created PR
	triggerFn          func()            // optional — invoked after Sharko writes managed-clusters.yaml to nudge the reconciler; nil disables
	eventEmitter       EventEmitter      // optional — emits k8s Warning events on genuine failures (V3 E1); nil is a silent no-op

	// credsRouter routes per-cluster credential fetches by the cluster's
	// stored creds source (V2-cleanup-60.4): inline-registered clusters are
	// read via the ArgoCD provider regardless of the configured backend.
	// New() defaults it from credProvider; the API layer overrides it via
	// SetCredsRouter so api-side and orchestrator-side fetches share one
	// router (and its cached ArgoCD reader).
	credsRouter *providers.ClusterCredsRouter

	// allowInlineCredentialsFn, when non-nil, is consulted by RegisterCluster
	// to decide whether an inline-kubeconfig registration that actually
	// supplied kubeconfig bytes may proceed (V2-cleanup-89.6's
	// allow_inline_credentials server setting). nil means "no settings store
	// wired" — every registration is allowed, matching today's behavior and
	// the setting's own default (true). Wired from
	// settings.Store.IsInlineCredentialsAllowed in the API layer, which
	// already swallows read errors and defaults to true — RegisterCluster
	// never blocks on a settings-store outage.
	allowInlineCredentialsFn func(ctx context.Context) bool

	// curated is the Marketplace's curated addon list, wired via
	// SetCuratedCatalog. It supplies the display and knowledge fields
	// (description, required values, known gotchas) for an approved addon
	// the Marketplace happens to know by name, and it is what the
	// from_marketplace shortcut copies a chart location out of. It NEVER
	// adds an addon to the catalog: catalog.yaml is the whole list. nil is
	// safe — every approved addon is then catalog.OriginInternal.
	curated *catalog.Catalog

	// appSets is the ApplicationSet read+write surface the v3 → v4 runtime
	// handoff needs (migration_handoff.go), wired via
	// SetApplicationSetManager. nil means "no ApplicationSet access", which
	// makes the migration REFUSE on any repo with clusters registered
	// rather than merge a pull request that would uninstall the fleet.
	// Nothing else in the orchestrator touches it.
	appSets appsets.Manager

	// latestVersionFn answers "what is the newest version Sharko knows for
	// this chart?" for a Marketplace add that arrived without one. Wired
	// via SetLatestVersionResolver from the API layer, which already owns
	// the freshness snapshots and the Helm index reader. nil means "no
	// version data at all", and the add then asks the caller to pick a
	// version rather than guessing.
	latestVersionFn LatestVersionFn

	// chartValuesFetcherFn resolves a chart's official values.yaml for
	// AddToCatalog's global-values scaffold (v4 smartvalues wave). Wired
	// via SetChartValuesFetcher. nil means "no fetcher configured" — the
	// scaffold falls back to the comment-only stub, matching every
	// pre-existing orchestrator unit test (none of which wires one).
	chartValuesFetcherFn ChartValuesFetcherFn

	// chartProbeFn checks the sharko-engine chart pin is actually
	// published on the OCI registry before CollectBootstrapFiles lets
	// anything be committed (sprint-backlog-r1 Story A1). New() defaults it to
	// the real, network-backed probeOCIChartVersion (chartprobe.go) —
	// per-instance test seam per go-expert.md convention (default real,
	// override in test via SetChartProbe).
	chartProbeFn ChartProbeFunc

	// chartVersionCheckFn asks the chart repository whether a version
	// exists, before an upgrade or a catalog add opens a pull request
	// (chart_version_check.go). Wired via SetChartVersionCheck; nil means
	// the check is skipped.
	chartVersionCheckFn ChartVersionCheckFn

	// chartDefaultsFn downloads a chart version's own values.yaml so an
	// upgrade can tell which settings in a seeded values file are still the
	// old chart's defaults (values_follow_defaults.go). Wired via
	// SetChartDefaultsFetcher; nil means that comparison is skipped.
	chartDefaultsFn ChartDefaultsFn

	// chartSchemaFn downloads a chart version's values.schema.json so an
	// all-clusters upgrade can check the values file against the new
	// chart's rules before the pull request opens (values_chart_schema.go).
	// Wired via SetChartSchemaFetcher; nil means that check is skipped.
	chartSchemaFn ChartSchemaFn
}

// LatestVersionFn resolves the newest version Sharko knows for a chart.
// addonName lets an implementation use its per-addon freshness snapshot;
// repoURL and chart are the fallback lookup key. The bool is false when
// Sharko has no version data — never an error, because "we don't know" is
// an ordinary answer here and the caller turns it into plain words.
type LatestVersionFn func(ctx context.Context, addonName, repoURL, chart string) (string, bool)

// SetLatestVersionResolver wires in the version lookup used when a
// Marketplace add carries no version. Optional — see the field comment.
func (o *Orchestrator) SetLatestVersionResolver(fn LatestVersionFn) {
	o.latestVersionFn = fn
}

// SetCuratedCatalog wires in the shipped curated catalog (v4 Wave 1 Story
// 4.3). Pass nil (or skip the call) to leave every v4-repo addon merging
// as catalog.OriginInternal — safe default for tests and any caller that
// has not loaded a catalog.
func (o *Orchestrator) SetCuratedCatalog(c *catalog.Catalog) {
	o.curated = c
}

// SetDefaultAddons configures the default addons applied to clusters
// registered without explicit addon selections.
func (o *Orchestrator) SetDefaultAddons(defaults map[string]bool) {
	o.defaultAddons = defaults
}

// SetArgoSecretManager wires in the ArgoCD cluster secret manager and the
// default IAM role ARN used when building ArgoSecretSpec during RegisterCluster.
// Both are always set together because they are only meaningful as a pair.
// Passing nil for m disables ArgoCD secret creation (backward-compatible default).
func (o *Orchestrator) SetArgoSecretManager(m ArgoSecretManager, defaultRoleARN string) {
	o.argoSecretManager = m
	o.defaultRoleARN = defaultRoleARN
}

// SetAllowInlineCredentialsFn wires in the server-wide allow_inline_credentials
// policy check (V2-cleanup-89.6). Pass nil (or skip the call) to disable the
// gate entirely — RegisterCluster then allows every inline-kubeconfig
// registration, matching pre-89.6 behavior. Production wires this to
// settings.Store.IsInlineCredentialsAllowed, which is itself nil-safe and
// defaults to true.
func (o *Orchestrator) SetAllowInlineCredentialsFn(fn func(ctx context.Context) bool) {
	o.allowInlineCredentialsFn = fn
}

// SetReconcilerTrigger wires in a nudge function that is invoked after the
// orchestrator commits a managed-clusters.yaml change (register / refresh).
// Production wires this to reconciler.Trigger so post-merge Secret
// convergence happens immediately rather than waiting for the periodic 30s
// safety-net tick. Passing nil (or skipping the call) disables the nudge —
// the reconciler still converges on its periodic tick.
//
// The function MUST be cheap and non-blocking; reconciler.Trigger is a
// channel send into a buffered drain. The orchestrator calls it
// fire-and-forget — any panic in the trigger fn is the caller's bug.
func (o *Orchestrator) SetReconcilerTrigger(fn func()) {
	o.triggerFn = fn
}

// fireReconcilerTrigger is the internal nudge helper. Safe to call when
// triggerFn is nil (no-op). Centralised so future audit logging or
// metrics around the trigger have one site to instrument.
func (o *Orchestrator) fireReconcilerTrigger() {
	if o.triggerFn != nil {
		o.triggerFn()
	}
}

// SetPRTracker wires in the PR tracker so every PR created via
// commitChangesWithMeta is automatically registered for status polling
// and dashboard surfacing. Pass nil (or simply skip the call) to disable
// orchestrator-side tracking — handlers may still call the tracker
// directly for non-orchestrator paths (init.go's CreateInitPR, the AI
// assistant write tools, the secret_path PATCH branch in
// clusters_write.go).
func (o *Orchestrator) SetPRTracker(t PRTracker) {
	o.prTracker = t
}

// SetEventEmitter wires in the Kubernetes event emitter (V3 E1) so the
// orchestrator can surface a Warning event when a genuine operational failure
// occurs (e.g. a PR fails to open). Pass nil (or skip the call) to disable
// event emission entirely — every emit site is nil-safe via emitWarning.
func (o *Orchestrator) SetEventEmitter(e EventEmitter) {
	o.eventEmitter = e
}

// emitWarning records one Warning event, nil-safe. Reason must be a stable
// UpperCamelCase constant; message must be plain-English with NO secret
// material (no tokens, kubeconfigs, credentials, secret values, or account
// ids). Safe to call when eventEmitter is nil (out-of-cluster / dev mode).
func (o *Orchestrator) emitWarning(reason, message string) {
	if o.eventEmitter != nil {
		o.eventEmitter.Emit(reason, message, "Warning")
	}
}

// New creates an Orchestrator with the given dependencies.
// The gitMu mutex is shared across all orchestrator instances to serialize Git operations.
// Pass nil for gitMu in tests where concurrency is not being tested.
func New(
	gitMu *sync.Mutex,
	credProvider providers.ClusterCredentialsProvider,
	argocd ArgocdClient,
	git gitprovider.GitProvider,
	gitops GitOpsConfig,
	paths RepoPathsConfig,
	templateFS fs.FS,
) *Orchestrator {
	return &Orchestrator{
		gitMu:        gitMu,
		credProvider: credProvider,
		argocd:       argocd,
		git:          git,
		gitops:       gitops,
		paths:        paths,
		templateFS:   templateFS,
		drainSleep:   5 * time.Second,
		credsRouter:  providers.NewClusterCredsRouter(credProvider, providers.ClusterTestProviderConfig{}),
		chartProbeFn: probeOCIChartVersion,
	}
}

// SetChartProbe overrides the engine-chart-publication check
// CollectBootstrapFiles runs before the bootstrap seed PR is opened (Story
// A1). Production code never needs to call this — New() already wires the
// real OCI probe. Tests inject a stub here so init tests never touch
// the network; passing nil restores the default network probe.
func (o *Orchestrator) SetChartProbe(fn ChartProbeFunc) {
	if fn != nil {
		o.chartProbeFn = fn
	} else {
		o.chartProbeFn = probeOCIChartVersion
	}
}

// SetCredsRouter overrides the per-cluster credential-fetch router
// (V2-cleanup-60.4). The API layer passes its server-lifetime router here
// (via attachPRTracker) so every per-request orchestrator shares the same
// cached ArgoCD reader and the same test seam. Passing nil is a no-op —
// the New() default stays in place.
func (o *Orchestrator) SetCredsRouter(r *providers.ClusterCredsRouter) {
	if r != nil {
		o.credsRouter = r
	}
}
