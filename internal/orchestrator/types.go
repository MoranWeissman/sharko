package orchestrator

import (
	"github.com/MoranWeissman/sharko/internal/fanout"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/verify"
)

// The PR settings used when the active connection does not set them.
const (
	DefaultBaseBranch   = "main"
	DefaultBranchPrefix = "sharko/"
	DefaultCommitPrefix = "sharko:"
)

// GitOpsConfig holds gitops preferences (from server Helm values).
type GitOpsConfig struct {
	PRAutoMerge  bool   // true = auto-merge PRs after creation; false = manual approval
	BranchPrefix string // e.g. "sharko/"
	CommitPrefix string // e.g. "sharko:"
	BaseBranch   string // e.g. "main"
	RepoURL      string // Git repo URL for placeholder replacement

	// EngineChartRepoURL is the OCI registry path the v4 bootstrap seed's
	// engine pin (sharko-engine.yaml, design doc §2.5) names as the
	// source of the sharko-engine chart — e.g. "ghcr.io/moranweissman/sharko",
	// the path Story 2.4's release pipeline (.github/workflows/release.yml)
	// pushes and cosign-signs the chart under. Empty falls back to
	// DefaultEngineChartRepoURL (BuildV4SeedFiles applies the default, so
	// existing callers that never set this field still get a working pin).
	EngineChartRepoURL string

	// ArgoCDNamespace is the namespace the ArgoCD that runs the engine
	// lives in. The engine pin (sharko-engine.yaml) is written there and
	// the engine chart is told the same value. Empty means "the one
	// setting": providers.ResolveArgoCDNamespace() (the argocdNamespace
	// chart value, default "argocd").
	ArgoCDNamespace string
}

// RepoPathsConfig holds the addons repo directory layout (from server Helm values).
type RepoPathsConfig struct {
	ClusterValues   string // e.g. "configuration/addons-clusters-values"
	GlobalValues    string // e.g. "configuration/addons-global-values"
	Catalog         string // e.g. "configuration/addons-catalog.yaml"
	Charts          string // e.g. "charts/"
	Bootstrap       string // e.g. "bootstrap/"
	HostClusterName string // e.g. "management" — the cluster running ArgoCD (uses in-cluster)
	ManagedClusters string // e.g. "configuration/managed-clusters.yaml"
}

// CredsSource is the explicit, honest axis describing WHERE a cluster's
// credentials come from. It is the creds-reframe-1 keystone contract:
// instead of inferring the credential origin from Provider (and from how
// the secret backend happens to sniff its payload), the caller may state
// it directly. The field is optional and additive — when empty, the
// effective source is DERIVED from the existing fields so every request
// that works today keeps working byte-for-byte (see deriveCredsSource).
type CredsSource string

const (
	// CredsSourceInlineKubeconfig — the caller pastes a raw kubeconfig YAML
	// in the Kubeconfig field; ParseInlineKubeconfig handles it and the
	// credProvider backend is NOT required.
	CredsSourceInlineKubeconfig CredsSource = "inline-kubeconfig"
	// CredsSourceSecretKubeconfig — a kubeconfig stored in the secret backend
	// (AWS-SM / k8s-secrets). Resolved through credProvider.GetCredentials.
	CredsSourceSecretKubeconfig CredsSource = "secret-kubeconfig"
	// CredsSourceEKSToken — structured EKS JSON stored in the secret backend
	// that mints a short-lived STS token. Resolved through the same
	// credProvider.GetCredentials path; v1 does NOT split the backend sniff,
	// so secret-kubeconfig and eks-token share the orchestrator route — the
	// win is the explicit, validated, honest label, not a routing change.
	CredsSourceEKSToken CredsSource = "eks-token"
)

// RegisterClusterRequest is the input for cluster registration.
//
// Kubeconfig is required when the effective creds source is inline (either
// Provider == "kubeconfig" or CredsSource == inline-kubeconfig) and MUST be
// empty for any backend source. SecretPath / Region / RoleARN (carried
// separately on the API surface) are EKS-only and MUST be empty when the
// effective source is inline. The handler enforces those cross-field
// exclusions and returns 400 on violation.
type RegisterClusterRequest struct {
	Name       string          `json:"name"`
	Provider   string          `json:"provider,omitempty"`
	SecretPath string          `json:"secret_path,omitempty"`
	Addons     map[string]bool `json:"addons"`
	Region     string          `json:"region"`
	DryRun     bool            `json:"dry_run,omitempty"`

	// CredsSource is the explicit, optional, additive declaration of where
	// the cluster credentials come from: "inline-kubeconfig",
	// "secret-kubeconfig", or "eks-token". When empty it is derived from
	// Provider so existing callers are unaffected (see deriveCredsSource).
	// When set it is the authoritative axis: if it disagrees with Provider,
	// CredsSource wins and Provider becomes optional cluster-type metadata.
	CredsSource CredsSource `json:"creds_source,omitempty"`

	// RoleARN is the per-cluster IAM role Sharko assumes when minting EKS
	// tokens for this cluster (V2-cleanup-62.2). Only meaningful for the
	// eks-token creds source — the discovery flow passes the cross-account
	// role that found the cluster so token minting uses the same identity;
	// it is rejected (400) for an inline-kubeconfig registration. Persisted
	// on the cluster's managed-clusters.yaml entry as roleArn and read back
	// at every credential fetch. Token-mint precedence: the structured SM
	// secret's own roleArn > this per-cluster value > the connection-level
	// provider default. Empty keeps today's behavior byte-identical.
	RoleARN string `json:"role_arn,omitempty"`

	// Kubeconfig is the raw kubeconfig YAML supplied inline by the caller
	// when the effective creds source is inline-kubeconfig. Bearer-token
	// authentication only in v1.25 — cert-based and exec-plugin auth return
	// a 400 with guidance to generate a token via `kubectl create token`.
	// Ignored for any backend (secret) source.
	Kubeconfig string `json:"kubeconfig,omitempty"`

	// AutoMerge is the per-request auto-merge decision. nil means "fall
	// back to the connection-level PRAutoMerge default"; a non-nil
	// value overrides the default for this operation only. Resolved via
	// resolveAutoMerge — never mutate o.gitops.PRAutoMerge.
	AutoMerge *bool `json:"auto_merge,omitempty"`

	// ConnectionManagedBy declares who owns this cluster's ArgoCD cluster
	// Secret (V2-cleanup-57.2): "" or "sharko" (default) — Sharko writes and
	// rotates the Secret exactly as before; "user" — the caller creates and
	// maintains the Secret by hand and Sharko NEVER writes it (registration
	// skips the direct Secret write; the reconcilers only sync addon labels
	// onto the existing user-created Secret). For a self-managed
	// registration, credentials become OPTIONAL: when supplied (inline
	// kubeconfig or a resolvable backend secret) Stage-1 connectivity
	// verification still runs as a fail-fast courtesy; when absent the
	// verification is skipped and registration proceeds straight to the Git
	// record. The value is recorded in the cluster's managed-clusters.yaml
	// entry as connectionManagedBy.
	ConnectionManagedBy string `json:"connection_managed_by,omitempty"`
}

// UpdateClusterAddonsRequest is the input for PATCH /clusters/{name}.
type UpdateClusterAddonsRequest struct {
	Addons     map[string]bool `json:"addons,omitempty"`
	SecretPath *string         `json:"secret_path,omitempty"`

	// AutoMerge is the per-request auto-merge decision. nil means "fall
	// back to the connection-level PRAutoMerge default".
	AutoMerge *bool `json:"auto_merge,omitempty"`
	// DryRun, when true, returns a preview of what would be committed (no side effects).
	DryRun bool `json:"dry_run,omitempty"`
}

// RegisterClusterResult is the output of a successful cluster registration.
type RegisterClusterResult struct {
	Status         string        `json:"status"` // "success" or "partial"
	Cluster        ClusterResult `json:"cluster"`
	Git            *GitResult    `json:"git,omitempty"`
	Secrets        []string      `json:"secrets_created,omitempty"` // names of created secrets
	FailedSecrets  []SecretError `json:"failed_secrets,omitempty"`  // secrets that failed to create
	CompletedSteps []string      `json:"completed_steps,omitempty"`
	FailedStep     string        `json:"failed_step,omitempty"`
	Error          string        `json:"error,omitempty"`
	Message        string        `json:"message,omitempty"`
	Adopted        bool          `json:"adopted,omitempty"` // true if cluster was already in ArgoCD

	// Verification holds the Stage1 connectivity verification result (if run).
	Verification *verify.Result `json:"verification,omitempty"`

	// DryRun holds the preview result when dry_run=true. No side effects occur.
	DryRun *DryRunResult `json:"dry_run,omitempty"`

	// ArgoCD cluster secret outcome. Set by the API handler after calling Manager.Ensure().
	// Possible values: "created", "adopted", "updated", "skipped", "error".
	ArgoSecretStatus string `json:"argocd_secret_status,omitempty"`
	// ArgoSecretError holds the error message if the ArgoCD secret step failed (non-fatal).
	ArgoSecretError string `json:"argocd_secret_error,omitempty"`

	// Warnings holds plain-English advisories that do NOT fail the
	// operation — e.g. a self-managed connection's ArgoCD cluster Secret
	// turning out to be rendered by another ArgoCD Application
	// (V2-cleanup-89.5). Empty/omitted when there is nothing to warn about.
	Warnings []string `json:"warnings,omitempty"`

	// Notes holds plain-English facts about what the change did on its own
	// that the person did not ask for by name — for an upgrade: the settings
	// Sharko took out of a values file because the new chart no longer has
	// them and nobody had changed them. They are not a problem, so they are
	// not Warnings. The command line prints each as "Note:".
	Notes []string `json:"notes,omitempty"`
}

// DryRunResult holds the preview information returned when dry_run=true.
// No writes (Git, ArgoCD, secrets) are performed.
type DryRunResult struct {
	EffectiveAddons []string       `json:"effective_addons"`
	FilesToWrite    []FilePreview  `json:"files_to_write"`
	PRTitle         string         `json:"pr_title"`
	SecretsToCreate []string       `json:"secrets_to_create"`
	Verification    *verify.Result `json:"verification,omitempty"`
}

// FilePreview describes a file that would be written during a non-dry-run operation.
type FilePreview struct {
	Path   string `json:"path"`
	Action string `json:"action"` // "create", "update", or "delete"
	Diff   string `json:"diff,omitempty"`
}

// SecretError records a secret that failed to create on the remote cluster.
//
// Error is a SafeSecretMessage, not a string, and that is a security property
// rather than a style choice: the sentence can only come from the catalog in
// secret_failure.go, so a backend's own error text cannot be put here by any
// package — see SafeSecretMessage. Build one with newSecretFetchFailure or
// newSecretWriteFailure; neither takes an error.
//
// Addon, Key and Code are new alongside it. They carry what the raw error
// text used to carry that was actually worth having — which addon, which key,
// and which step failed — from Sharko's own configuration rather than from a
// backend response.
type SecretError struct {
	Name  string            `json:"name"`
	Addon string            `json:"addon,omitempty"`
	Key   string            `json:"key,omitempty"`
	Code  SecretFailureCode `json:"code,omitempty"`
	Error SafeSecretMessage `json:"error"`
}

// ClusterResult holds cluster details in operation results.
type ClusterResult struct {
	Name          string          `json:"name"`
	Server        string          `json:"server"`
	ServerVersion string          `json:"server_version,omitempty"`
	Addons        map[string]bool `json:"addons,omitempty"`
}

// GitResult holds the outcome of a gitops operation.
type GitResult struct {
	PRUrl      string `json:"pr_url,omitempty"`
	PRID       int    `json:"pr_id,omitempty"`
	Branch     string `json:"branch,omitempty"`
	Merged     bool   `json:"merged"`
	CommitSHA  string `json:"commit_sha,omitempty"`
	ValuesFile string `json:"values_file,omitempty"`

	// DryRun holds the preview result when the caller requested dry_run=true.
	// When set, NO git side effects occurred (no branch, no commit, no PR) —
	// the other GitResult fields are empty. omitempty keeps the non-dry-run
	// response shape byte-identical to before this field existed. Mirrors the
	// DryRun field on RegisterClusterResult so the UI reuses the same preview
	// render for both flows.
	DryRun *DryRunResult `json:"dry_run,omitempty"`

	// Warnings holds plain-English advisories that do NOT block the
	// operation — e.g. EnableAddonV4's needed-at-runtime secrets (v4 wave 2
	// w2-q4): the addon installs fine now, but will need the secret later.
	// Set on both the dry-run preview response and the real (non-dry-run)
	// response, per the same GitResult. Empty/omitted when there is
	// nothing to warn about. Mirrors the Warnings field on
	// RegisterClusterResult/AdoptClusterResult (V2-cleanup-89.5).
	Warnings []string `json:"warnings,omitempty"`

	// Notes holds plain-English facts about what the change did on its own
	// that the person did not ask for by name. For an upgrade: the settings
	// Sharko took out of a values file because the new chart no longer has
	// them and nobody had changed them. They are not a problem, so they are
	// not Warnings. The command line prints each one as "Note:".
	Notes []string `json:"notes,omitempty"`
}

// AddAddonRequest is the input for adding an addon to the catalog.
type AddAddonRequest struct {
	Name              string                   `json:"name"`
	Chart             string                   `json:"chart"`
	RepoURL           string                   `json:"repo_url"`
	Version           string                   `json:"version"`
	Namespace         string                   `json:"namespace"`
	SelfHeal          *bool                    `json:"self_heal,omitempty"`
	SyncOptions       []string                 `json:"sync_options,omitempty"`
	AdditionalSources []models.AddonSource     `json:"additional_sources,omitempty"`
	IgnoreDifferences []map[string]interface{} `json:"ignore_differences,omitempty"`
	ExtraHelmValues   map[string]string        `json:"extra_helm_values,omitempty"`

	// AutoMerge is the per-request auto-merge decision. nil means "fall back
	// to the connection-level PRAutoMerge default"; a non-nil value overrides
	// the default for this operation only. Routed to PRMetadata.AutoMergeOverride
	// and resolved via resolveAutoMerge — never mutate o.gitops.PRAutoMerge.
	// Mirrors the field on init/register/remove/disable so add-to-catalog
	// behaves identically.
	AutoMerge *bool `json:"auto_merge,omitempty"`

	// DryRun, when true, makes AddAddon compute and return the files it WOULD
	// write (as a DryRunResult on the returned GitResult) with NO side effects
	// — no branch, no commit, no PR. Mirrors register-cluster's dry-run so the
	// Marketplace UI can preview the change before committing.
	DryRun bool `json:"dry_run,omitempty"`

	// Source identifies the originating UI flow for audit/observability.
	// Optional. Examples: "marketplace" (curated catalog Configure modal),
	// "manual" (raw Add Addon form), "" (caller didn't say — handler treats
	// as "manual" for the audit detail).
	Source string `json:"source,omitempty"`

	// UpstreamValues is the raw chart `values.yaml` bytes that the API
	// handler pre-fetched. When non-empty, AddAddon runs the smart-values
	// pipeline and writes an annotated global values file with a
	// per-cluster template block. When empty, AddAddon falls back to a
	// minimal stub (`<name>:\n  enabled: false`). Not part of the wire
	// schema — handlers populate it after `helm.FetchValues` and the
	// smart-parser layer.
	UpstreamValues []byte `json:"-"`

	// AIAnnotated is set by the API handler after the AI annotate pass
	// succeeds. The orchestrator stamps the
	// `# AI annotation: enabled` line in the file header based on this
	// flag — see WriteSmartValuesHeader. False means heuristic-only
	// (or AI was skipped: not configured, secret blocked, timeout, opt-out).
	AIAnnotated bool `json:"-"`

	// AIOptOut is set by the API handler when the user has explicitly
	// opted this addon out of AI annotation via the per-addon toggle.
	// The orchestrator stamps the `# sharko: ai-annotate=off` line in
	// the file header so that the later refresh-from-upstream path
	// preserves the opt-out.
	AIOptOut bool `json:"-"`

	// ExtraClusterSpecificPaths is the union-additive set of cluster-
	// specific dotted paths from the AI annotate pass. The smart-values
	// splitter treats this as additive — it never subtracts from the
	// heuristic's classification. Empty when AI was skipped.
	ExtraClusterSpecificPaths []string `json:"-"`
}

// RemoveAddonRequest is the input for removing an addon from the catalog.
type RemoveAddonRequest struct {
	Name string `json:"name"`
	// AutoMerge overrides the connection-level PRAutoMerge default. nil = fall back to the connection default.
	AutoMerge *bool `json:"auto_merge,omitempty"`
	// DryRun, when true, returns a preview of what would be committed (no side effects).
	DryRun bool `json:"dry_run,omitempty"`
}

// ConfigureAddonRequest is the input for updating an addon's catalog configuration.
type ConfigureAddonRequest struct {
	Name              string                   `json:"name"`
	Version           string                   `json:"version,omitempty"`
	SelfHeal          *bool                    `json:"self_heal,omitempty"`
	SyncOptions       []string                 `json:"sync_options,omitempty"`
	AdditionalSources []models.AddonSource     `json:"additional_sources,omitempty"`
	IgnoreDifferences []map[string]interface{} `json:"ignore_differences,omitempty"`
	ExtraHelmValues   map[string]string        `json:"extra_helm_values,omitempty"`
	// AutoMerge overrides the connection-level PRAutoMerge default for the
	// configure PR only. nil = fall back to the connection default. Routed to
	// PRMetadata.AutoMergeOverride via the prMeta builder and resolved by
	// resolveAutoMerge — never mutate o.gitops.PRAutoMerge.
	AutoMerge *bool `json:"auto_merge,omitempty"`
	// DryRun, when true, returns a preview of what would be committed (no side effects).
	DryRun bool `json:"dry_run,omitempty"`
}

// AdoptClustersRequest is the input for adopting existing ArgoCD clusters.
//
// AutoMerge is a pointer so callers can distinguish "not set" (fall back
// to connection-level PRAutoMerge default) from explicit true/false
// overrides. Resolved via resolveAutoMerge — never mutate
// o.gitops.PRAutoMerge (shared global state across concurrent requests).
type AdoptClustersRequest struct {
	Clusters  []string `json:"clusters"`
	AutoMerge *bool    `json:"auto_merge,omitempty"`
	DryRun    bool     `json:"dry_run,omitempty"`

	// AcknowledgedFindings lists the id of every warning the person has
	// read (the ids come back in results[].warnings[].id from a preview).
	// A real adopt (not a dry run) refuses, with nothing written, while any
	// cluster in the request has a warning whose id is not in this list.
	// One id covers that warning on every cluster in the request.
	AcknowledgedFindings []string `json:"acknowledged_findings,omitempty"`
}

// AdoptWarning is one thing a person must read before an adopt goes ahead.
// Same fields as a take over preflight finding, so both screens show the
// same thing. Message is always filled in.
type AdoptWarning struct {
	ID              string   `json:"id"`
	Message         string   `json:"message"`
	Title           string   `json:"title,omitempty"`
	WhatItMeans     string   `json:"what_it_means,omitempty"`
	WhatToDo        string   `json:"what_to_do,omitempty"`
	ApplicationSets []string `json:"application_sets,omitempty"`
	Applications    []string `json:"applications,omitempty"`
}

// AdoptBlocker is one reason a cluster cannot be adopted until something is
// fixed. Every reason is listed, not only a count of them.
type AdoptBlocker struct {
	ID      string `json:"id"`
	Message string `json:"message"`
}

// AdoptClusterResult holds the outcome for a single cluster adoption.
type AdoptClusterResult struct {
	Name         string         `json:"name"`
	Status       string         `json:"status"` // "success", "partial", "failed", "skipped"
	Verification *verify.Result `json:"verification,omitempty"`
	Git          *GitResult     `json:"git,omitempty"`
	Error        string         `json:"error,omitempty"`
	Message      string         `json:"message,omitempty"`
	DryRun       *DryRunResult  `json:"dry_run,omitempty"`

	// Merged is true only when the pull request merged AND the adopt
	// really finished on this call (Sharko owns the connection and marked
	// it adopted). An open pull request, a partial result and a dry run
	// are all false (EP3 dry run round R, R11).
	Merged bool `json:"merged"`

	// AlreadyDone is true when the cluster was already adopted, so nothing
	// was written and no pull request was opened.
	AlreadyDone bool `json:"already_done,omitempty"`

	// Warnings holds plain-English advisories that do NOT fail the
	// adoption — e.g. this cluster's ArgoCD cluster Secret turning out to
	// be rendered by another ArgoCD Application (V2-cleanup-89.5). Empty/
	// omitted when there is nothing to warn about. Each one has an id to
	// send back in acknowledged_findings.
	Warnings []AdoptWarning `json:"warnings,omitempty"`

	// Blockers lists every reason this cluster cannot be adopted yet.
	// Empty/omitted when nothing blocks it.
	Blockers []AdoptBlocker `json:"blockers,omitempty"`

	// UnacknowledgedFindings lists the warning ids on this cluster that were
	// not in the request's acknowledged_findings, when that is why this
	// cluster was not adopted.
	UnacknowledgedFindings []string `json:"unacknowledged_findings,omitempty"`

	// OtherPR is set when an open take over pull request stops this adopt
	// (EP3 dry run round S, S5). The handler answers 409 other_pr_open
	// from it. Not sent as is.
	OtherPR *OtherJoinPRError `json:"-"`
}

// AdoptClustersResult is the aggregate response from adopting multiple clusters.
type AdoptClustersResult struct {
	// Outcome is the accurate trio: how many clusters fully completed, how
	// many stopped part-way, and how many failed outright. This response
	// used to carry NO aggregate counts at all — a client had to walk
	// results[] and classify each status itself to find out whether the
	// adoption had worked, and HTTP 200 told it nothing, because an
	// adoption in which every cluster failed also answers 200.
	//
	// Counted from results[].status by fanout.Count, the same function the
	// in-memory activity history, the printed summary and the CLI's exit
	// code read.
	Outcome fanout.Outcome       `json:"outcome"`
	Results []AdoptClusterResult `json:"results"`
}

// Summarize recounts the accurate trio from the per-cluster results and
// stores it on Outcome. A recount, never an increment, so it is safe to call
// again anywhere that wants to be sure the counts match the results.
func (r *AdoptClustersResult) Summarize() fanout.Outcome {
	statuses := make([]string, 0, len(r.Results))
	for _, res := range r.Results {
		statuses = append(statuses, res.Status)
	}
	r.Outcome = fanout.Count(statuses)
	return r.Outcome
}

// UnadoptClusterRequest is the input for un-adopting a cluster.
type UnadoptClusterRequest struct {
	Yes    bool `json:"yes"`
	DryRun bool `json:"dry_run,omitempty"`
	// AutoMerge overrides the connection-level PRAutoMerge default for the
	// unadopt PR only. nil = fall back to the connection default. Routed to
	// PRMetadata.AutoMergeOverride via the prMeta builder and resolved by
	// resolveAutoMerge — never mutate o.gitops.PRAutoMerge.
	AutoMerge *bool `json:"auto_merge,omitempty"`
}

// UnadoptClusterResult is the output of an un-adopt operation.
type UnadoptClusterResult struct {
	Name    string        `json:"name"`
	Status  string        `json:"status"` // "success", "partial", "failed"
	Git     *GitResult    `json:"git,omitempty"`
	Error   string        `json:"error,omitempty"`
	Message string        `json:"message,omitempty"`
	DryRun  *DryRunResult `json:"dry_run,omitempty"`
	// Code is set only on a "failed" result whose cause the caller can act
	// on: UnadoptCodeOtherRemovalWaiting when another removal or un-adopt of
	// the same cluster still waits in its pull request.
	Code string `json:"code,omitempty"`
}

// UnadoptCodeOtherRemovalWaiting marks a failed un-adopt that stopped
// because another removal or un-adopt of the same cluster still waits in
// its pull request. The API answers it with 409.
const UnadoptCodeOtherRemovalWaiting = "other_removal_waiting"

// RemoveClusterRequest is the input for cluster removal with configurable cleanup.
type RemoveClusterRequest struct {
	Name    string `json:"name"`
	Cleanup string `json:"cleanup"` // "all" (default), "git", "none"
	DryRun  bool   `json:"dry_run,omitempty"`
	Yes     bool   `json:"yes"` // confirmation required
	// AutoMerge overrides the connection-level PRAutoMerge default for the
	// removal PR only. nil = fall back to the connection default. Mirrors the
	// field on init/register/UpdateClusterAddons so removal behaves identically.
	AutoMerge *bool `json:"auto_merge,omitempty"`
}

// RemoveClusterResult is the output of a cluster removal operation.
type RemoveClusterResult struct {
	Name           string        `json:"name"`
	Status         string        `json:"status"` // "success", "partial", "failed"
	Cleanup        string        `json:"cleanup"`
	Git            *GitResult    `json:"git,omitempty"`
	CompletedSteps []string      `json:"completed_steps,omitempty"`
	FailedStep     string        `json:"failed_step,omitempty"`
	Error          string        `json:"error,omitempty"`
	Message        string        `json:"message,omitempty"`
	DryRun         *DryRunResult `json:"dry_run,omitempty"`
	// LoginKept is set when the cluster's login is kept in AWS Secrets
	// Manager or in a Kubernetes Secret: Sharko never deletes it, and this
	// says where it stays (LO-103). Empty when the login is not there.
	LoginKept string `json:"login_kept,omitempty"`
}

// DisableAddonRequest is the input for disabling an addon on a cluster.
type DisableAddonRequest struct {
	Cluster string `json:"cluster"`
	Addon   string `json:"addon"`
	Cleanup string `json:"cleanup"` // "all" (default), "labels", "none"
	DryRun  bool   `json:"dry_run,omitempty"`
	Yes     bool   `json:"yes"` // confirmation required
	// AutoMerge overrides the connection-level PRAutoMerge default for the
	// disable PR only. nil = fall back to the connection default. Mirrors the
	// field on init/register/UpdateClusterAddons so disable behaves identically.
	AutoMerge *bool `json:"auto_merge,omitempty"`
}

// DisableAddonResult is the output of an addon disable operation.
type DisableAddonResult struct {
	Cluster        string        `json:"cluster"`
	Addon          string        `json:"addon"`
	Status         string        `json:"status"` // "success", "partial", "failed"
	Cleanup        string        `json:"cleanup"`
	Git            *GitResult    `json:"git,omitempty"`
	CompletedSteps []string      `json:"completed_steps,omitempty"`
	FailedStep     string        `json:"failed_step,omitempty"`
	Error          string        `json:"error,omitempty"`
	Message        string        `json:"message,omitempty"`
	DryRun         *DryRunResult `json:"dry_run,omitempty"`
}

// EnableAddonRequest is the input for enabling an addon on a cluster.
type EnableAddonRequest struct {
	Cluster string `json:"cluster"`
	Addon   string `json:"addon"`
	DryRun  bool   `json:"dry_run,omitempty"`
	Yes     bool   `json:"yes"` // confirmation required
	// AutoMerge overrides the connection-level PRAutoMerge default for the
	// enable PR only. nil = fall back to the connection default. Mirrors the
	// field on DisableAddonRequest so enable/disable behave identically.
	// Routed to PRMetadata.AutoMergeOverride via the prMeta builder.
	AutoMerge *bool `json:"auto_merge,omitempty"`
}

// EnableAddonResult is the output of an addon enable operation.
type EnableAddonResult struct {
	Cluster        string        `json:"cluster"`
	Addon          string        `json:"addon"`
	Status         string        `json:"status"` // "success", "partial", "failed"
	Git            *GitResult    `json:"git,omitempty"`
	CompletedSteps []string      `json:"completed_steps,omitempty"`
	FailedStep     string        `json:"failed_step,omitempty"`
	Error          string        `json:"error,omitempty"`
	Message        string        `json:"message,omitempty"`
	DryRun         *DryRunResult `json:"dry_run,omitempty"`
}

// InitRepoRequest is the input for initializing the addons repository.
//
// AutoMerge is a pointer so callers can distinguish "not set" (fall back
// to connection-level PRAutoMerge default) from explicit true/false
// overrides. The init handler resolves it via resolveAutoMerge before
// deciding whether to merge the bootstrap PR.
type InitRepoRequest struct {
	BootstrapArgoCD bool   `json:"bootstrap_argocd"`
	AutoMerge       *bool  `json:"auto_merge,omitempty"`
	GitUsername     string `json:"git_username,omitempty"`
	GitToken        string `json:"git_token,omitempty"`
}
