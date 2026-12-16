package logging

// log_error_guard_test.go — the proof that no log line was missed (B9, B16).
//
// # What this guards
//
// B9 stopped errors' own words reaching the log, and it did it in ONE place:
// RedactHandler replaces any attribute whose VALUE is a Go error with
// credsafe.LogClass(err). That trade is only safe if something can prove,
// mechanically and forever, which log lines the sink can actually protect.
//
// It cannot protect all of them. The sink classifies by TYPE, so it needs a
// type to be left. A raw payload that has already been flattened to a string
// before it reaches slog —
//
//	slog.Error("argocd call failed", "body", string(respBody))
//
// — is just a string by then, and no handler can tell it apart from a cluster
// name. Those have to be removed at the call site, and this list is what makes
// sure a new one cannot quietly appear.
//
// # Why it is a LIST and not a count
//
// A count gets HAPPIER as the bug spreads: "at least N log lines are safe"
// still passes when somebody adds the N+1st that is not. So this is a list,
// every entry named by file, function, log message and the exact carriers the
// tree shows, and it fails in BOTH directions:
//
//   - a slog call that touches an error or an opaque payload and is not in the
//     list at all → a new line nobody classified;
//   - a listed entry that no longer exists in the tree → a stale entry, which
//     is a hole nobody asked for;
//   - a listed entry whose carriers have changed → the line is doing something
//     different from what the list says it does;
//   - an entry marked `sink` that carries something the sink cannot see → the
//     entry claims a protection that does not apply to it.
//
// # It refuses to pass vacuously
//
// Before comparing anything it asserts that the walk read the EXACT number of
// shipping Go files the tree has. Not a floor with room in it — a floor with
// room in it is a hole, and a discovery step that silently returned nothing
// would otherwise agree with any list at all, including an empty one.
//
// # How it finds a log line and a carrier (B16)
//
// By type, not by spelling. See log_guard_walk_test.go, which also says
// plainly what the walk still cannot see and where that class is closed
// instead.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// wantSweptGoFiles is the EXACT number of non-test .go files the type-checked
// walk reads across internal/, cmd/ and tests/.
//
// Exact, deliberately. The number's whole job is to prove the walk still
// reaches the tree; a "greater than 200" version of it would still pass while
// half the tree went unswept. Adding or deleting a Go file anywhere in those
// directories changes this number, and changing it by hand is a two-second
// edit that puts one person's eyes on the fact that the sweep grew.
//
// It is NOT the whole tree, and that difference matters. Those directories
// hold more non-test .go files than this — the walk type-checks the default
// build, so a file behind a //go:build tag the default build does not set is
// never loaded and no log line inside it can ever be judged by the list
// below. This constant says nothing at all about those files, and on its own
// it never would: a file the walk cannot reach was never in the count, so its
// arrival changes nothing here.
//
// They are accounted for instead in log_guard_unswept_test.go, which names
// every one of them, records the build constraint that keeps it out, writes
// down why it cannot reach a released artifact, and asserts that this number
// plus that list equals the number of non-test .go files the tree actually
// holds. A new file is therefore either read by the walk and classified in
// logGuardSites, or named there with a reason. There is no third place.
// 428 since BF12-2 added internal/credsafe/failurereason.go, the plain-English
// sibling of LogClass. That file logs nothing — it builds a sentence out of
// error types and sentinels and hands it back to its caller.
//
// 429 since BF13-0 added internal/addresscorpus/corpus.go, the reader for the
// written-down list of addresses and what the address rule says about each
// one. That file logs nothing either — it reads one file, checks it holds
// what it claims to hold, and returns either the rows or an error.
//
// 430 since BF14 added internal/credsafe/sourcelabel.go, which owns the one
// word Sharko publishes in place of a catalog source address. That file
// logs nothing either — it returns the fixed word, and nothing else, for
// every address.
//
// 431 since S2 added cmd/catalog-sign/verify.go, the release pipeline's
// check that the bundles it just produced actually verify before the signed
// catalogue is embedded. It writes its own report to an io.Writer the caller
// hands it, and it makes no slog call of its own: the one handler it builds
// (reasonSink) forwards records the verifier already emitted and reads the
// verifier's own `reason` attribute so a failure line can name why. It
// therefore originates no log message and carries no error into one.
//
// 432 since S8 added cmd/sharko/catalog_trust.go, which builds the two
// catalogue trust policies — one for Sharko's own embedded catalogue, which
// carries the release-commit binding, and one for third-party feeds, which
// must not. That file makes no slog call at all: it reads the environment
// through signing.LoadTrustPolicyFromEnv, returns two policies and an error,
// and leaves every log line to its caller in serve.go. The startup lines that
// say whether this build carries a release commit live there, and neither of
// them hands slog an error value or an opaque payload — one carries a commit
// hash, the other the raw stamp, both plain strings.
//
// 433 since S11 added internal/catalog/signing/signingtest/signingtest.go,
// which mints real, verifiable Sigstore bundles with chosen certificate
// claims for the tests of the embedded catalogue's exact signer check. Only
// tests import it. It makes no slog call and no log call of any kind: every
// failure goes back to the caller as a returned error. It does not search
// for credential characters either.
//
// 435 since LO-8 R7 added internal/argocd/endpoint.go, which takes the
// credential part off a cluster server address in an ArgoCD request path
// before the path is logged. It makes no slog call; it splits Sharko's own
// query off with strings.Cut("?") and is listed for that in
// credential_rule_guard_test.go.
//
// 437 since LO-9 added two files to internal/orchestrator.
// register_messages.go builds the message of a registration that stopped
// part-way (R8), and cluster_server_address.go refuses a cluster address
// with a user name, password, query or fragment in it (R11). Neither makes
// a slog call or a log call of any kind. Neither searches for credential
// characters: cluster_server_address.go only asks credsafe.ClassifyAddress
// and credsafe.SafeRepoURL, so the rule stays in credsafe.
//
// 438 since story G1 (episode 2, take 2) added
// internal/orchestrator/register_registry_file.go. It builds the
// managed-clusters.yaml text a register writes, so the preview and the pull
// request use the same builder. It makes no log call of any kind and does
// not search for credential characters.
//
// 443 since the episode 3 dry run fixes added five files. Story B added
// three: internal/argosecrets/lookup.go finds ArgoCD's connection Secret by
// the cluster name inside it. internal/orchestrator/adopt_findings.go builds
// adopt's warnings and blockers. Neither makes a log call of any kind.
// internal/api/adopt_finish.go finishes an adopt when its pull request
// merges and logs fixed-text messages with the cluster name, the pull
// request number and the error. Story A added one:
// internal/api/cluster_followup_on_merge.go, the pull-request-merge hook
// that finishes a cluster removal or un-adopt after its pull request is
// merged. It logs fixed-text messages. None of the four searches for
// credential characters. Story E added one more, 443 in all:
// cmd/sharko/waiting.go holds the words the command line uses when a pull
// request is still waiting. It makes no log call and does not search for
// credential characters.
//
// 444 since round R added internal/api/waiting_marks.go: the pass that
// finishes a waiting mark whose pull request the tracker no longer has.
// It logs fixed-text messages with the cluster name, the mark, the pull
// request number and the error. It does not search for credential
// characters.
//
// 446 since ep4 story 1 added two files for EKS token renewal:
// internal/argosecrets/token_renewal.go reads a live config and swaps its
// token; it makes no log call. internal/clusterreconciler/token_renewal.go
// renews old tokens on the write pass; it logs fixed-text messages with the
// cluster name, the namespace and a fixed stage word, never an error value.
// Neither searches for credential characters.
//
// 448 since ep4 story 1 added two more. internal/providers/aws_failure.go
// tells "AWS turned the login down" from "no answer from AWS" by AWS's own
// error code and the SDK's error types; it makes no log call.
// internal/api/connection_credential_check_bell.go keeps one bell entry per
// cluster whose login the credential check can't read; it makes no log call.
// Neither searches for credential characters.
//
// 449 since ep4 round S added internal/api/connection_secret_not_found.go. It
// builds the "this cluster's secret is not there" sentence from the secret
// names Sharko tried; it makes no log call and does not search for
// credential characters.
//
// 451 since the pre-release fix round (story C) added two files in
// internal/ai. address.go decides which addresses Sharko will call for an AI
// provider. provider_errors.go builds Sharko's own sentence for a provider's
// error answer and takes anything that looks like a key out of it. Neither
// makes a log call. provider_errors.go looks for "*" in a provider's answer
// (that is how providers mask a key), which is not one of the credential
// characters this guard is about.
//
// 455 since the pre-release walk fixes (upgrades, story A) added four files.
// internal/orchestrator/chart_version_check.go asks whether a chart version
// exists before a pull request opens; it logs one fixed-text message with the
// addon, chart, version and the error VALUE (never its text, and never the
// repository address). internal/orchestrator/upgrade_all_v4.go
// is the all-clusters upgrade on the v4 layout, and
// internal/orchestrator/values_follow_defaults.go moves the settings a
// generated values file copied from the old chart to the new chart's
// defaults; neither makes a log call. internal/api/chart_version_seams.go
// holds the two chart-repository lookups behind them and the upgrade error
// mapping; it makes no log call. None of the four searches for credential
// characters: values_follow_defaults.go looks at one byte for a YAML comment
// marker in a values FILE line, never in an address.
//
// 457 since the fixes for the review of that work added two files.
// internal/security/guarded_transport.go is the HTTP client for a chart
// repository address a viewer typed: it checks every redirect and the real
// address at connect time. internal/orchestrator/cluster_values_wrap.go
// decides whether a per-cluster values file is wrapped under the add-on's
// name, by asking the global values file what the chart's top settings are.
// Neither makes a log call, and neither searches for credential characters.
//
// 458 with leftover LO-20. internal/api/chart_repo_guard.go runs the address
// check on a chart repository address someone typed into an add route. It
// asks credsafe for the shape rule, makes no log call, and does not search
// for credential characters itself.
//
// 459 with leftover LO-15. internal/credsafe/argoreason.go picks Sharko's
// own sentence for an add-on in Error or Unknown from the kind of failure
// ArgoCD names (the condition type), never from its message text. It makes
// no log call and does not search for credential characters.
//
// 463 after story E (no-leftovers) added four small helpers, none of which
// makes a log call or searches for credential characters:
// cmd/sharko/plural.go and internal/orchestrator/plural_count.go (one or many
// wording), internal/audit/actor.go (who an audit line is credited to), and
// internal/gitprovider/branch_gone.go (tells a branch that is already gone
// from a real failure).
//
// 465 since the adopt, clusters and connections fixes (story G) added two
// files in internal/api. remove_login.go builds the sentence that says where
// a removed cluster's login stays in AWS; it makes no log call.
// adopt_unfinished.go decides whether the cluster page says an adopt or take
// over did not finish; it logs one fixed-text message with the error VALUE when the
// tracked pull requests cannot be read. Neither searches for credential
// characters: remove_login.go only checks whether a secret name starts with
// the store's name prefix.
//
// 466 since the must-fix round (AUTH-6) added internal/helm/chart_repo_client.go.
// It picks the guarded HTTP client for every chart repository fetch from the
// catalog, and reads whether private networks are allowed. It makes no log
// call and does not search for credential characters.
//
// 467 since the must-fix clusters group (PRE-CL-4) added
// internal/orchestrator/adopt_write_error.go. It picks the sentence an adopt
// puts in its error field from the kind of Kubernetes error (by type, never
// by its words). It makes no log call and does not search for credential
// characters.
//
// 468 since the must-fix server group (SERVER-8) added
// internal/api/addon_dryrun_audit.go. It names the audit line of an add-on
// preview as a preview, never as the real change. It makes no log call and
// does not search for credential characters.
//
// 469 since leftover L3 added internal/orchestrator/answer_errors.go. It picks
// the sentence an answer's error field carries from the kind of failure (by
// type, never by its words). It makes one log call (LogAnswerFailure, with
// the error as a VALUE) and does not search for credential characters.
//
// 470 since the raw API answers work added internal/api/answer_failures.go.
// It picks the sentence a handler answers with when a call to the Git host,
// Kubernetes or ArgoCD failed (by type, never by its words). Its one log line
// goes through LogAnswerFailure, with the error as a VALUE, and it does not
// search for credential characters.
//
// 471 since V411 Story U added internal/auth/owned_store.go. It makes the
// users store Sharko owns and copies an existing install's users into it
// once. Its log lines carry Secret and ConfigMap names and a key count, never
// a hash or a password, and it does not search for credential characters.
//
// 472 since gap walk C2 finding 1 added
// internal/orchestrator/push_source_gate.go. It checks, before an addon is
// turned on, that each `required_for: install` secret's value can be read
// from the secrets store. Its one log line carries the addon, Secret, key
// and store path names — never the value and no error text at all — and it
// does not search for credential characters.
//
// 473 since the cluster connection check (F9) added
// internal/api/cluster_connection_probe.go. It runs the read-only check of a
// registered cluster's connection. It makes no log call that carries an error
// text and does not search for credential characters.
//
// 476 since main added internal/testutil/rawleak/rawleak.go (the one helper
// tests use to check an answer carries no raw status code) and walk C4's
// internal/ai/fleet.go and internal/api/ai_fleet.go. None logs an error text
// or searches for credential characters.
//
// 490 since the install-and-use suite added untagged files under tests/install
// (doc.go, sweep.go, cmd/sweep/main.go), the package tests/install/docsteps,
// tests/verifyinstall (verify.go) and tests/install/githubscratch
// (scratch.go). None logs, and none searches for credential characters.
//
// 492 since launch readiness R2 (D2) added
// internal/orchestrator/values_removed_keys.go (removes the settings a new
// chart no longer has from a generated values file) and
// internal/orchestrator/values_chart_schema.go (checks that file against the
// new chart's values.schema.json). Neither logs anything nor searches for
// credential characters.
//
// 494 since v4.2.1 (F-421) moved the catalog signature check off the start
// path: internal/catalog/signature_check.go (checks signed entries with a few
// workers) and cmd/sharko/catalog_verify.go (runs that check in the
// background after the port opens). Both log, and their sites that carry an
// error are in the list below. Neither searches for credential characters.
//
// 495 since v4.2.1 (F-421) made the add-on secret delivery job read its
// stores live: internal/secrets/live_stores.go. It logs nothing and does not
// search for credential characters.
const wantSweptGoFiles = 495

// logGuardSites is THE LIST. Every slog call in the swept directories that
// touches an error or an opaque payload appears here exactly once, keyed by
// file, function, log message and the exact carriers the tree shows.
//
// The carriers are part of the key on purpose. A line that starts carrying
// something new shows up as one stale entry plus one unlisted site — two loud
// failures — rather than as a silently-widened entry that still matches.
//
// verdict "sink": the line hands slog an error VALUE. RedactHandler replaces
// its words with credsafe.LogClass, which is built from types and sentinels
// only. Nothing at the call site has to remember anything.
//
// verdict "safe": the line hands slog something the sink cannot type-check —
// a flattened string, or an opaque []byte/[]string — and there is a written
// reason why that particular value is not provider text. Every one had to be
// read.
var logGuardSites = []logGuardSite{
	{file: "cmd/schema-gen/main.go", fn: "main", msg: "schema generation failed", carriers: "ident:err", verdict: "sink"},
	{file: "cmd/sharko/catalog_verify.go", fn: "startCatalogVerification", msg: "sigstore trust root unavailable; signed entries will surface as unverified", carriers: "ident:err", verdict: "sink"},
	{file: "internal/ai/agent.go", fn: "Chat", msg: "agent tool failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/addon_ops_v4.go", fn: "pushSecretSource", msg: "[secrets] could not open the secrets store to check an addon's secret", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/adopt_finish.go", fn: "finishAdoptCluster", msg: "adopt finish: adopted, but the waiting mark could not be taken off", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/adopt_finish.go", fn: "finishAdoptCluster", msg: "adopt finish: could not read the cluster's ArgoCD connection", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/adopt_finish.go", fn: "finishAdoptCluster", msg: "adopt finish: pull request closed, but the waiting mark could not be taken off", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/adopt_finish.go", fn: "finishAdoptCluster", msg: "adopt finish: pull request merged, but Sharko could not take ownership of the ArgoCD connection — Sharko tries again", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/adopt_finish.go", fn: "finishAdoptCluster", msg: "adopt finish: took ownership, but could not mark the connection adopted", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/adopt_finish.go", fn: "finishAdoptCluster", msg: "adopt finish: adopted, but could not record when on the connection", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/adopt_unfinished.go", fn: "settleAdoptUnfinished", msg: "could not read the tracked pull requests, so no cluster is shown as an adopt or take over that did not finish", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters.go", fn: "argocdKnowsCluster", msg: "[cluster-get] could not ask ArgoCD whether it knows the cluster", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_discover.go", fn: "handleDiscoverClusters", msg: "[cluster-discover] could not read ArgoCD's cluster Secrets, sending the list without secret names", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/catalog_delete.go", fn: "openCatalogPRs", msg: "catalog removal: could not list open pull requests", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/catalog_delete.go", fn: "v4AllClusterAddonsSpecs", msg: "catalog delete: a cluster file is not valid", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/takeover.go", fn: "findOpenJoinPR", msg: "adopt or take over: could not list open pull requests", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/adopt_v4.go", fn: "prepareAdoptV4", msg: "could not put the adopt waiting mark back on the cluster's ArgoCD connection", carriers: "ident:markErr", verdict: "sink"},
	{file: "internal/orchestrator/git_helpers.go", fn: "commitChangesWithMeta", msg: "could not put the waiting mark on the cluster's ArgoCD connection", carriers: "ident:markErr", verdict: "sink"},
	{file: "internal/api/clusters_takeover.go", fn: "handleClusterTakeover", msg: "take over: the pull request is open but the auto-merge did not go through", carriers: "ident:gitErr", verdict: "sink"},
	{file: "internal/api/clusters_takeover.go", fn: "handleClusterTakeover", msg: "take over: Git is done, but Sharko could not take ownership of the cluster's ArgoCD connection", carriers: "ident:swapErr", verdict: "sink"},
	{file: "internal/api/clusters_adopt.go", fn: "handleUnadoptCluster", msg: "un-adopt: Sharko stopped before changing anything", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/addon_secret_single.go", fn: "handleRefreshAddonValuesSecret", msg: "[secrets] could not check one addon-values secret", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/addon_secret_single.go", fn: "handleSyncAddonValuesSecret", msg: "[secrets] could not sync one addon-values secret", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/addons_write.go", fn: "handleAddAddon", msg: "smart-values pre-fetch failed; falling back to minimal stub", carriers: "ident:ferr", verdict: "sink"},
	{file: "internal/api/chart_repo_gate.go", fn: "writeChartRepoError", msg: "outbound fetch failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/cluster_followup_on_merge.go", fn: "FinishClusterFollowUpOnMerge", msg: "after-merge cluster step waits: Sharko could not read the cluster list to check the cluster is really gone from Git", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/cluster_followup_on_merge.go", fn: "FinishClusterFollowUpOnMerge", msg: "after-merge cluster step waits: Sharko could not check whether the cluster is being registered again", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/cluster_followup_on_merge.go", fn: "dropKeepMark", msg: "could not take a removal's keep mark off the cluster's ArgoCD connection; Sharko tries again", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/cluster_followup_on_merge.go", fn: "FinishClusterFollowUpOnMerge", msg: "finishing an un-adopt after its pull request merged failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/cluster_secrets.go", fn: "handleListClusterSecrets", msg: "listing secrets in namespace", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_discover.go", fn: "handleTestCluster", msg: "[cluster-test] SearchSecrets failed", carriers: "call:credsafe.Sentence", verdict: "safe", reason: "internal/credsafe already reduced this to one of Sharko’s own fixed sentences before it reached slog, so there are no provider words left in it."},
	{file: "internal/api/clusters_discover.go", fn: "handleTestCluster", msg: "[cluster-test] failed", carriers: "call:credsafe.Sentence", verdict: "safe", reason: "internal/credsafe already reduced this to one of Sharko’s own fixed sentences before it reached slog, and the only later values are Sharko’s own sentences picked by the error’s types (the same one the answer says, LO-73), so there are no provider words left in it."},
	{file: "internal/api/clusters_discover.go", fn: "handleTestCluster", msg: "[cluster-test] failed to record observation", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_doctor.go", fn: "doctorCheckAddonSecretPaths", msg: "[doctor] building the addon-secret provider failed", carriers: "call:credsafe.Sentence", verdict: "safe", reason: "internal/credsafe already reduced this to one of Sharko’s own fixed sentences before it reached slog, so there are no provider words left in it."},
	{file: "internal/api/clusters_doctor.go", fn: "doctorCheckAddonSecretPaths", msg: "[doctor] parsing the addon catalog failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_doctor.go", fn: "doctorCheckAddonSecretPaths", msg: "[doctor] parsing the managed-clusters file failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_doctor.go", fn: "doctorCheckAddonSecretPaths", msg: "[doctor] reading the addon catalog from Git failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_doctor.go", fn: "doctorCheckAddonSecretPaths", msg: "[doctor] reading the managed-clusters file from Git failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_orphan_ownership.go", fn: "listSharkoOwnedSecretNames", msg: "[orphan] listing sharko-owned Secrets failed — degrading to empty", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_orphans.go", fn: "resolveOrphanRegistrations", msg: "list_argocd_clusters_for_orphan_registrations: degrading to empty", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_pending.go", fn: "resolvePendingRegistrations", msg: "list_open_prs_for_pending_registrations: degrading to empty", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_restart_sync.go", fn: "handleRestartAddonSync", msg: "restart-sync: could not read the application from ArgoCD", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_restart_sync.go", fn: "handleRestartAddonSync", msg: "restart-sync: terminate returned benign 'no operation' error; continuing to sync", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/clusters_write.go", fn: "handleRegisterCluster", msg: "failed to record verification observation during registration", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/connection_repair.go", fn: "repairAddonLabelsOnly", msg: "[connection-repair] the labels-only repair did not complete", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/init.go", fn: "runBootstrapSteps", msg: "failed to add repository to ArgoCD", carriers: "ident:addRepoErr", verdict: "sink"},
	{file: "internal/api/init.go", fn: "runInitOperation", msg: "failed to delete branch after merge", carriers: "ident:delErr", verdict: "sink"},
	{file: "internal/api/init.go", fn: "runInitOperation", msg: "failed to delete branch after the setup pull request was closed", carriers: "ident:delErr", verdict: "sink"},
	{file: "internal/api/migration.go", fn: "CompleteMigrationHandoffOnMerge", msg: "error", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/migration.go", fn: "CompleteMigrationHandoffOnMerge", msg: "migration handoff", carriers: "ident:report.ApplicationSets", verdict: "safe", reason: "the slice holds ArgoCD ApplicationSet NAMES that the handoff retired. A resource name is the operator’s own, it is already visible in ArgoCD, and none of it comes from a credentials backend or a chart repository."},
	{file: "internal/api/prs.go", fn: "handleListMergedPRs", msg: "[prs] could not read the merged pull requests from the Git host", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/prs.go", fn: "markTrackedMergedPRs", msg: "[prs] could not read the tracked pull requests, the merged list goes out without their marks", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/router.go", fn: "EnsureInitialAdmin", msg: "could not save that the admin must pick a new password; Sharko asks anyway until the password changes", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/router.go", fn: "NewServer", msg: "could not apply operator-supplied bootstrap admin password", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/router.go", fn: "ReinitializeFromConnection", msg: "[startup] no active connection", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/router.go", fn: "ReinitializeFromConnection", msg: "[startup] no credentials provider configured", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/router.go", fn: "ReinitializeFromConnection", msg: "failed to read default addons during hot-reload", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/router.go", fn: "removeOldFirstPasswordSecret", msg: "could not delete the first-password Secret after the password change; the new password is saved", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/router.go", fn: "writeJSON", msg: "error encoding response", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/router.go", fn: "writeServerError", msg: "server error", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/secrets_reconcile.go", fn: "handleCheckSecrets", msg: "[secrets] check-all could not run", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/users.go", fn: "handleDeleteUser", msg: "a user delete stopped half way", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/users.go", fn: "handleResetPassword", msg: "a password reset stopped half way", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/waiting_marks.go", fn: "finishWaitingMarks", msg: "waiting marks: could not list the Secrets; Sharko tries again on the next pass", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/waiting_marks.go", fn: "settlePendingKeepMark", msg: "waiting marks: could not hand back a kept connection; Sharko tries again on the next pass", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/waiting_marks.go", fn: "settlePendingKeepMark", msg: "waiting marks: could not read the cluster list to settle a keep mark; Sharko tries again on the next pass", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/waiting_marks.go", fn: "settlePendingKeepMark", msg: "waiting marks: could not read the tracked pull requests; Sharko tries again on the next pass", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/waiting_marks.go", fn: "settlePendingKeepMark", msg: "waiting marks: could not take an old keep mark off; Sharko tries again on the next pass", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/waiting_marks.go", fn: "settlePendingKeepMark", msg: "waiting marks: could not write the pull request number into a keep mark; Sharko tries again on the next pass", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/waiting_marks.go", fn: "trackWaitingMark", msg: "waiting marks: could not ask Git about the mark's pull request; Sharko tries again on the next pass", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/waiting_marks.go", fn: "trackWaitingMark", msg: "waiting marks: could not read the tracked pull requests; Sharko tries again on the next pass", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/waiting_marks.go", fn: "trackWaitingMark", msg: "waiting marks: could not track the mark's pull request again; Sharko tries again on the next pass", carriers: "ident:err", verdict: "sink"},
	// BF8 folded the four per-verb transport lines (doGet, doPost, doPut,
	// doDelete) into one shared helper, so there is one entry here now
	// instead of four.
	{file: "internal/argocd/unreachable.go", fn: "unreachableCallError", msg: "argocd call got no answer", carriers: "ident:cause", verdict: "sink"},
	{file: "internal/auth/initial_admin.go", fn: "ensureInitialAdminK8s", msg: "namespace", carriers: "ident:err", verdict: "sink"},
	{file: "internal/auth/owned_store.go", fn: "ensureOwnedStoreWithRetry", msg: "auth store: could not make or copy the users store yet, trying again", carriers: "ident:err", verdict: "sink"},
	{file: "internal/auth/store.go", fn: "NewStore", msg: "auth store: the users store could not be made or copied; logins will fail until Sharko restarts", carriers: "ident:err", verdict: "sink"},
	{file: "internal/auth/store.go", fn: "MaybeLogBootstrapCredential", msg: "bootstrap credential check skipped: cannot read secret", carriers: "ident:err", verdict: "sink"},
	{file: "internal/auth/store.go", fn: "MaybeLogBootstrapCredential", msg: "could not write sharko-initial-admin-secret; fall back to logs", carriers: "ident:err", verdict: "sink"},
	{file: "internal/auth/store.go", fn: "MaybeLogBootstrapCredential", msg: "failed to remove admin.initialPassword from secret after bootstrap log", carriers: "ident:updateErr", verdict: "sink"},
	{file: "internal/auth/store.go", fn: "createUserK8s", msg: "the user list write reported an error but the user was saved", carriers: "ident:err", verdict: "sink"},
	{file: "internal/auth/store.go", fn: "NewStore", msg: "failed to load auth data from K8s, will retry on requests", carriers: "ident:err", verdict: "sink"},
	{file: "internal/auth/store.go", fn: "ValidateCredentials", msg: "failed to reload auth data", carriers: "ident:err", verdict: "sink"},
	{file: "internal/auth/user_tokens.go", fn: "GetUserGitHubToken", msg: "failed to reload auth data for token lookup", carriers: "ident:err", verdict: "sink"},
	{file: "internal/auth/user_tokens.go", fn: "HasUserGitHubToken", msg: "failed to reload auth data for has-token check", carriers: "ident:err", verdict: "sink"},
	{file: "internal/capabilities/aws.go", fn: "detect", msg: "[capabilities] AWS identity markers present but sts:GetCallerIdentity failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/capabilities/aws.go", fn: "detect", msg: "[capabilities] no AWS identity detected", carriers: "ident:err", verdict: "sink"},
	{file: "internal/capabilities/hub.go", fn: "detect", msg: "[capabilities] hub platform detection unavailable", carriers: "ident:err", verdict: "sink"},
	{file: "internal/catalog/freshness.go", fn: "fetchOne", msg: "[freshness] version fetch failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/catalog/freshness.go", fn: "refresh", msg: "[freshness] could not read the org's catalog", carriers: "ident:err", verdict: "sink"},
	{file: "internal/catalog/freshness.go", fn: "refresh", msg: "[freshness] engine pin check failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/catalog/loader.go", fn: "LoadBytesWithVerifierAndSource", msg: "catalog entry canonical serialization failed", carriers: "ident:cerr", verdict: "sink"},
	{file: "internal/catalog/loader.go", fn: "LoadBytesWithVerifierAndSource", msg: "catalog entry signature verification errored", carriers: "ident:verr", verdict: "sink"},
	{file: "internal/catalog/signature_check.go", fn: "VerifySignatures", msg: "catalog entry canonical serialization failed", carriers: "ident:cerr", verdict: "sink"},
	{file: "internal/catalog/signature_check.go", fn: "VerifySignatures", msg: "catalog entry signature verification errored", carriers: "ident:verr", verdict: "sink"},
	{file: "internal/catalog/scorecard.go", fn: "Refresh", msg: "catalog: scorecard refresh failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/catalog/signing/verify.go", fn: "logFailure", msg: "catalog signature verification failed", carriers: "call:credsafe.PublicSourceLabel", verdict: "safe", reason: "internal/credsafe owns what may be said about a catalog source address, and the answer is always the fixed word “redacted” — the address is sensitive by type, PublicSourceLabel does not even take it any more, and nothing derived from it (no hash, no length, no partial) can come out of a function that never sees it."},
	{file: "internal/catalog/signing/verify.go", fn: "verifyEntity", msg: "catalog signature verified", carriers: "call:credsafe.PublicSourceLabel", verdict: "safe", reason: "internal/credsafe owns what may be said about a catalog source address, and the answer is always the fixed word “redacted” — the address is sensitive by type, PublicSourceLabel does not even take it any more, and nothing derived from it (no hash, no length, no partial) can come out of a function that never sees it."},
	{file: "internal/catalog/sources/fetcher.go", fn: "fetchOne", msg: "catalog source blocked by runtime SSRF guard", carriers: "ident:err", verdict: "sink"},
	{file: "internal/catalog/sources/fetcher.go", fn: "fetchOne", msg: "catalog source fetch failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/catalog/sources/fetcher.go", fn: "fetchOne", msg: "catalog source schema validation failed", carriers: "ident:validationErr", verdict: "sink"},
	{file: "internal/catalog/sources/fetcher.go", fn: "fetchOne", msg: "catalog source sidecar verification errored", carriers: "ident:verr", verdict: "sink"},
	{file: "internal/changelog/store.go", fn: "NewStore", msg: "could not load persisted change log", carriers: "ident:err", verdict: "sink"},
	{file: "internal/changelog/store.go", fn: "Record", msg: "could not persist after record", carriers: "ident:err", verdict: "sink"},
	{file: "internal/changelog/store.go", fn: "extractEntries", msg: "failed to unmarshal change log from state", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/check_pass.go", fn: "checkOnce", msg: "[clusterreconciler] check pass could not list the ArgoCD cluster secrets — nothing was compared", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/check_pass.go", fn: "checkOnce", msg: "[clusterreconciler] check pass could not read the desired state from git — nothing was compared", carriers: "ident:rdErr.Err", verdict: "sink"},
	{file: "internal/clusterreconciler/connection_drift_notice.go", fn: "noticeConnectionShapeDrift", msg: "[clusterreconciler] this cluster's ArgoCD connection has drifted from the shape Sharko writes — nothing was changed; a repair is a separate, asked-for action", carriers: "ident:problems", verdict: "safe", reason: "problems is a slice of ConnectionShapeProblem, a typed enum this package defines. Every value it can hold is written in source, so nothing on the Secret can reach this line."},
	{file: "internal/clusterreconciler/reconciler.go", fn: "applyGitLabels", msg: "[clusterreconciler] putting the labels from managed-clusters.yaml on the cluster Secret", carriers: "ident:added ident:changed ident:removed", verdict: "safe", reason: "the three slices hold LABEL KEYS, never their values: added and changed are keys from the cluster's labels block in managed-clusters.yaml (LO-95), and removed is the keys of plain labels on the Secret that Git does not name, which this write takes off (CLUSTERS-2). The operator needs to see which labels are being put on and taken off."},
	{file: "internal/clusterreconciler/reconciler.go", fn: "applyV4AddonLabels", msg: "[clusterreconciler] applying addon labels from the cluster's assignment file — this is the step that makes enable and disable take effect", carriers: "ident:added ident:changed ident:removed", verdict: "safe", reason: "the three slices hold LABEL KEYS — addons.sharko.dev/<addon> — derived from addon names in the cluster's assignment file. Names, never values, and the operator needs to see which addon is being turned on or off."},
	{file: "internal/clusterreconciler/reconciler.go", fn: "clearRegistrationPending", msg: "[clusterreconciler] clearing registration-pending annotation failed — continuing", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "reconcileDiff", msg: "[clusterreconciler] keeping a Sharko-labelled connection that left Git — Sharko could not read its tracked pull requests, so it does not know whether a removal asked to keep it", carriers: "ident:keptNow.err", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "releaseKeptConnection", msg: "[clusterreconciler] could not take Sharko's ownership label off a connection a removal keeps — left in place, will retry next tick", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "reconcileDiff", msg: "[clusterreconciler] keeping a registration-pending connection past its grace window — Sharko could not read the open pull requests, so it does not know whether one still registers this cluster", carriers: "ident:openPRs.err", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "reconcileDiff", msg: "[clusterreconciler] keeping a registration-pending connection past its grace window — Sharko could not read the cluster list again to check whether its pull request was just merged", carriers: "ident:registryNow.err", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "clearRegistrationPending", msg: "[clusterreconciler] re-reading registration-pending Secret before annotation clear failed — continuing", carriers: "ident:getErr", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "createOne", msg: "[clusterreconciler] Secret Create failed — skipping cluster", carriers: "ident:createErr", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "createOne", msg: "[clusterreconciler] building Secret payload failed — skipping cluster", carriers: "ident:buildErr", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "createOne", msg: "[clusterreconciler] pre-create Get failed — skipping cluster", carriers: "ident:getErr", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "deleteOne", msg: "[clusterreconciler] orphan Secret delete failed — continuing to next", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "pollOnce", msg: "[clusterreconciler] git read failed — aborting tick (no state mutated)", carriers: "ident:rdErr.Err", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "pollOnce", msg: "[clusterreconciler] managed-clusters file rejected — aborting tick (no state mutated)", carriers: "ident:rdErr.Err", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "reconcileDiff", msg: "[clusterreconciler] listing managed cluster Secrets failed — aborting tick", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "selfHealManagedCluster", msg: "[clusterreconciler] managed cluster self-heal failed — continuing to next cluster", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "selfHealManagedCluster", msg: "[clusterreconciler] managed cluster self-heal post-write verify read failed", carriers: "ident:getErr", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "syncConnectivityCheckLabel", msg: "[clusterreconciler] connectivity-check label sync failed — continuing to next cluster", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "syncSelfManaged", msg: "[clusterreconciler] label-fight pre-read failed — skipping this tick's fight check", carriers: "ident:getErr", verdict: "sink"},
	{file: "internal/clusterreconciler/reconciler.go", fn: "syncSelfManaged", msg: "[clusterreconciler] self-managed label sync failed — continuing to next cluster", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/repair.go", fn: "RepairOwnedConnectionSecret", msg: "[clusterreconciler] connection repair failed — nothing was written", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/revision.go", fn: "fetchComparedRevision", msg: "[clusterreconciler] couldn't get the branch head commit for this pass — compared revision will show empty", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/v4_assignments.go", fn: "readV4AddonLabels", msg: "[clusterreconciler] a v4 cluster assignment file was rejected — leaving that cluster's addon labels alone, other clusters still converge", carriers: "ident:parseErr", verdict: "sink"},
	{file: "internal/clusterreconciler/v4_assignments.go", fn: "readV4AddonLabels", msg: "[clusterreconciler] could not list the v4 cluster-addons/ folder — no addon labels derived this tick, and none will be changed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/clusterreconciler/v4_assignments.go", fn: "readV4AddonLabels", msg: "[clusterreconciler] could not read a v4 cluster assignment file — leaving that cluster's addon labels alone, other clusters still converge", carriers: "ident:readErr", verdict: "sink"},
	{file: "internal/config/connection_gitnative.go", fn: "mergeProviderFromEnv", msg: "partial provider block in connection git-native env (type missing), skipping provider merge", carriers: "ident:declaredFields", verdict: "safe", reason: "declaredFields holds FIELD NAMES appended from string literals a few lines above (“region”, “prefix”, “namespace”, “role_arn”). No environment value reaches it — only the fact that one was set — and naming which fields were half-configured is the whole point of the line."},
	{file: "internal/demo/setup.go", fn: "SetupDemoServer", msg: "demo: could not create admin user", carriers: "ident:err", verdict: "sink"},
	{file: "internal/demo/setup.go", fn: "SetupDemoServer", msg: "demo: could not create qa user", carriers: "ident:err", verdict: "sink"},
	{file: "internal/demo/setup.go", fn: "SetupDemoServer", msg: "demo: could not seed observation", carriers: "ident:seedErr", verdict: "sink"},
	{file: "internal/demo/setup.go", fn: "SetupDemoServer", msg: "demo: could not seed tracked PR", carriers: "ident:trackErr", verdict: "sink"},
	{file: "internal/gitprovider/azuredevops_impl.go", fn: "MergePullRequest", msg: "azure devops: auto-approve failed (may need manual approval)", carriers: "ident:voteErr", verdict: "sink"},
	{file: "internal/gitprovider/gitea.go", fn: "MergePullRequest", msg: "gitea merge: get PR failed, retrying", carriers: "ident:err", verdict: "sink"},
	{file: "internal/gitprovider/github.go", fn: "GetFileContent", msg: "github get file content failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/gitprovider/github.go", fn: "ListPullRequests", msg: "github list pull requests failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/gitprovider/github_write.go", fn: "CreateBranch", msg: "github base branch unavailable, initializing empty repo", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/checker.go", fn: "check", msg: "notification check failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/service_provider.go", fn: "GetVersionInfo", msg: "could not fetch latest version", carriers: "ident:fetchErr", verdict: "sink"},
	{file: "internal/notifications/service_provider.go", fn: "GetVersionInfo", msg: "could not load addon catalog, skipping helm version check", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/service_provider.go", fn: "GetVersionInfo", msg: "no active argocd client, skipping check", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/service_provider.go", fn: "GetVersionInfo", msg: "no active git provider, skipping check", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/store.go", fn: "Add", msg: "could not persist after add", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/store.go", fn: "MarkAllRead", msg: "could not persist after mark all read", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/store.go", fn: "MarkRead", msg: "could not persist after mark read", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/store.go", fn: "NewStore", msg: "could not load persisted notifications", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/store.go", fn: "Resolve", msg: "could not persist after resolve", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/store.go", fn: "ResolveExcept", msg: "could not persist after resolve", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/store.go", fn: "ResolveFor", msg: "could not persist after resolve", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/store.go", fn: "extractNotifications", msg: "failed to unmarshal notifications from state", carriers: "ident:err", verdict: "sink"},
	{file: "internal/notifications/store.go", fn: "loadFromCMStore", msg: "could not save the notifications that were kept — the dropped ones are still stored and will be dropped again on the next start", carriers: "ident:err", verdict: "sink"},
	{file: "internal/observations/store.go", fn: "ListObservations", msg: "skipping malformed observation", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/answer_errors.go", fn: "LogAnswerFailure", msg: "a step failed; the answer names the kind of failure", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/addon_ops.go", fn: "DisableAddon", msg: "could not fetch credentials for remote secret cleanup", carriers: "ident:credErr", verdict: "sink"},
	{file: "internal/orchestrator/addon_ops.go", fn: "DisableAddon", msg: "failed to disable addon label in managed-clusters.yaml — aborting before PR (no half-write)", carriers: "ident:labelErr", verdict: "sink"},
	{file: "internal/orchestrator/addon_ops.go", fn: "EnableAddon", msg: "could not fetch credentials for remote secret creation", carriers: "ident:credErr", verdict: "sink"},
	{file: "internal/orchestrator/addon_ops.go", fn: "EnableAddon", msg: "failed to enable addon label in managed-clusters.yaml — aborting before PR (no half-write)", carriers: "ident:labelErr", verdict: "sink"},
	{file: "internal/orchestrator/adopt.go", fn: "AdoptClusters", msg: "adopt: no credentials available — skipping connectivity verification", carriers: "ident:credErr", verdict: "sink"},
	{file: "internal/orchestrator/adopt.go", fn: "AdoptClusters", msg: "could not check cluster secret for foreign ArgoCD ownership — not adopting this cluster", carriers: "ident:warnErr", verdict: "sink"},
	{file: "internal/orchestrator/adopt.go", fn: "AdoptClusters", msg: "could not read managed-by label — refusing to adopt this cluster", carriers: "ident:labelErr", verdict: "sink"},
	{file: "internal/orchestrator/adopt.go", fn: "adoptSingleCluster", msg: "failed to add cluster entry", carriers: "ident:addEntryErr", verdict: "sink"},
	{file: "internal/orchestrator/adopt.go", fn: "adoptSingleCluster", msg: "failed to set adopted annotation on ArgoCD secret — reconciler will retry", carriers: "ident:annotErr", verdict: "sink"},
	{file: "internal/orchestrator/adopt_v4.go", fn: "finishAdoptOwnership", msg: "adopted, but could not record when on the ArgoCD connection", carriers: "ident:atErr", verdict: "sink"},
	{file: "internal/orchestrator/adopt_v4.go", fn: "finishAdoptOwnership", msg: "failed to set adopted annotation on ArgoCD secret — reconciler will retry", carriers: "ident:annotErr", verdict: "sink"},
	{file: "internal/orchestrator/adopt_v4.go", fn: "finishAdoptOwnership", msg: "failed to take ownership of the ArgoCD cluster secret during v4 adoption", carriers: "ident:swapErr", verdict: "sink"},
	{file: "internal/orchestrator/ai_annotate.go", fn: "AnnotateValues", msg: "ai annotate fell through to heuristic-only", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/ai_annotate.go", fn: "AnnotateValues", msg: "ai annotate response parse failed; using heuristic only", carriers: "ident:parseErr", verdict: "sink"},
	{file: "internal/orchestrator/chart_version_check.go", fn: "checkChartVersion", msg: "chart version check: could not read the chart repository", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/cluster.go", fn: "RegisterCluster", msg: "RegisterCluster: PR opened but auto-merge failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/cluster.go", fn: "RegisterCluster", msg: "RegisterCluster: could not read the cluster registry — refusing to rewrite it from scratch", carriers: "ident:clusterAddonsErr", verdict: "sink"},
	{file: "internal/orchestrator/cluster.go", fn: "RegisterCluster", msg: "RegisterCluster dry run: could not read the cluster registry", carriers: "ident:clusterAddonsErr", verdict: "sink"},
	{file: "internal/orchestrator/cluster.go", fn: "RegisterCluster", msg: "RegisterCluster: direct ArgoCD cluster Secret write failed — stopping before addon secrets and the PR", carriers: "ident:ensureErr", verdict: "sink"},
	{file: "internal/orchestrator/cluster.go", fn: "RegisterCluster", msg: "RegisterCluster: git commit failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/cluster.go", fn: "RegisterCluster", msg: "could not check cluster secret for foreign ArgoCD ownership — proceeding with registration", carriers: "ident:warnErr", verdict: "sink"},
	{file: "internal/orchestrator/cluster.go", fn: "RegisterCluster", msg: "failed to add cluster entry to cluster-addons.yaml — continuing with values file only", carriers: "ident:addEntryErr", verdict: "sink"},
	{file: "internal/orchestrator/git_helpers.go", fn: "commitChangesWithMeta", msg: "failed to delete branch after merge", carriers: "ident:delErr", verdict: "sink"},
	{file: "internal/orchestrator/git_helpers.go", fn: "dropStrayBranch", msg: "could not delete a branch left over from a failed try", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/adopt_v4.go", fn: "prepareAdoptV4", msg: "could not record the open adopt pull request again", carriers: "ident:trackErr", verdict: "sink"},
	{file: "internal/orchestrator/git_helpers.go", fn: "commitChangesWithMeta", msg: "could not record a pull request in the PR tracker", carriers: "ident:trackErr", verdict: "sink"},
	{file: "internal/orchestrator/remove.go", fn: "finishRemove", msg: "could not confirm Sharko's ownership label on the ArgoCD cluster Secret — refusing to delete it", carriers: "ident:labelErr", verdict: "sink"},
	{file: "internal/orchestrator/remove.go", fn: "finishRemove", msg: "could not fetch credentials for remote secret cleanup", carriers: "ident:credErr", verdict: "sink"},
	{file: "internal/orchestrator/remove.go", fn: "finishRemove", msg: "could not take Sharko's ownership label off a kept ArgoCD cluster Secret during removal; Sharko will try again, and its keep mark protects the Secret meanwhile", carriers: "ident:releaseErr", verdict: "sink"},
	{file: "internal/orchestrator/remove.go", fn: "deleteOwnedClusterSecret", msg: "could not read the ArgoCD cluster Secret during removal", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/remove.go", fn: "deleteOwnedClusterSecret", msg: "failed to delete ArgoCD cluster during removal", carriers: "ident:delErr", verdict: "sink"},
	{file: "internal/orchestrator/remove.go", fn: "finishRemove", msg: "could not remove every addon secret from the cluster; Sharko tries again", carriers: "ident:delErr", verdict: "sink"},
	{file: "internal/orchestrator/remove.go", fn: "noWaitingMarkOn", msg: "could not read the waiting marks on the ArgoCD cluster Secret during removal; not deleting it, Sharko tries again", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/remove.go", fn: "removeMarkIfValue", msg: "could not take a waiting mark off a cluster's ArgoCD connection; it only keeps the connection safe from deletion", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/remove.go", fn: "RemoveCluster", msg: "could not write the pull request number on the kept connection's mark; the mark stays on as it is", carriers: "ident:setErr", verdict: "sink"},
	{file: "internal/orchestrator/remove.go", fn: "finishRemove", msg: "failed to delete ArgoCD cluster during removal", carriers: "ident:delErr", verdict: "sink"},
	{file: "internal/orchestrator/remove.go", fn: "RemoveCluster", msg: "failed to remove cluster entry from managed-clusters.yaml", carriers: "ident:removeErr", verdict: "sink"},
	{file: "internal/orchestrator/secrets.go", fn: "createAddonSecrets", msg: "[secrets] failed to create secret, continuing", carriers: "call:credsafe.Sentence", verdict: "safe", reason: "internal/credsafe already reduced this to one of Sharko’s own fixed sentences before it reached slog, so there are no provider words left in it."},
	{file: "internal/orchestrator/secrets.go", fn: "deleteAddonSecrets", msg: "failed to delete secret", carriers: "ident:delErr", verdict: "sink"},
	{file: "internal/orchestrator/secrets.go", fn: "deleteAllAddonSecrets", msg: "failed to delete secret", carriers: "ident:delErr", verdict: "sink"},
	{file: "internal/orchestrator/unadopt.go", fn: "finishUnadopt", msg: "could not fetch credentials for remote secret cleanup", carriers: "ident:credErr", verdict: "sink"},
	{file: "internal/orchestrator/unadopt.go", fn: "UnadoptCluster", msg: "could not write the pull request number on the un-adopt keep mark; the mark stays on as it is", carriers: "ident:setErr", verdict: "sink"},
	{file: "internal/orchestrator/unadopt.go", fn: "unadoptMarksNotRemoved", msg: "un-adopt: Git is done, but Sharko could not take its marks off the cluster's ArgoCD connection", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_all_v4.go", fn: "loadUpgradeV4State", msg: "all-clusters upgrade: could not read the catalog from Git", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_all_v4.go", fn: "loadUpgradeV4State", msg: "all-clusters upgrade: the catalog does not parse", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_all_v4.go", fn: "planUpgradeAddonV4", msg: "all-clusters upgrade: a cluster file is not valid", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_all_v4.go", fn: "followDefaultsInGlobalValues", msg: "could not read the cluster files to check what removing settings would change", carriers: "ident:pinErr", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_v4.go", fn: "UpgradeAddonClustersV4", msg: "cluster upgrade: could not read the catalog entry", carriers: "ident:specErr", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_v4.go", fn: "sharedValuesStep", msg: "cluster upgrade: could not read the shared values file", carriers: "ident:readErr", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_v4.go", fn: "sharedValuesStep", msg: "cluster upgrade: could not read the cluster files to check what removing settings would change", carriers: "ident:pinErr", verdict: "sink"},
	{file: "internal/orchestrator/values_removed_keys.go", fn: "keepSettingsOtherVersionsNeed", msg: "could not fetch a chart's default values to check what removing settings would change", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_all_v4.go", fn: "checkUpgradedValuesSchema", msg: "all-clusters upgrade: could not download the chart's values.schema.json", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_all_v4.go", fn: "checkUpgradedValuesSchema", msg: "all-clusters upgrade: could not check the values against the chart's values.schema.json", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_all_v4.go", fn: "checkUpgradedValuesSchema", msg: "all-clusters upgrade: could not read the per-cluster values files", carriers: "ident:err", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_v4.go", fn: "UpgradeAddonClustersV4", msg: "cluster upgrade: could not read the catalog", carriers: "ident:entryErr", verdict: "sink"},
	{file: "internal/orchestrator/upgrade_v4.go", fn: "UpgradeAddonClustersV4", msg: "cluster upgrade: a cluster file is not valid", carriers: "ident:err", verdict: "sink"},
	{file: "internal/providers/aws_sm.go", fn: "getCredentialsWithRoleARN", msg: "[provider] GetCredentials failed", carriers: "ident:tried", verdict: "safe", reason: "tried holds the Secrets Manager secret NAMES this lookup attempted, built from the cluster name and the operator’s own configured prefix. They are addresses the operator wrote, never secret values, and an operator who cannot see which names were tried cannot fix the path."},
	{file: "internal/prtracker/tracker.go", fn: "runHooks", msg: "[prtracker] failed to delete branch after observed merge", carriers: "ident:delErr", verdict: "sink"},
	{file: "internal/prtracker/tracker.go", fn: "handleTerminal", msg: "[prtracker] failed to write state", carriers: "ident:err", verdict: "sink"},
	// The give-up line's words are the constant prtracker.GaveUpLogMessage
	// (pinned by its own test), so the walk keys it by its first literal.
	{file: "internal/prtracker/tracker.go", fn: "runFinish", msg: "pr_id", carriers: "ident:finishErr", verdict: "sink"},
	{file: "internal/prtracker/tracker.go", fn: "runFinish", msg: "[prtracker] failed to read state", carriers: "ident:err", verdict: "sink"},
	{file: "internal/prtracker/tracker.go", fn: "runFinish", msg: "[prtracker] could not finish a pull request yet; keeping it tracked to try again", carriers: "ident:finishErr", verdict: "sink"},
	{file: "internal/prtracker/tracker.go", fn: "runFinish", msg: "[prtracker] failed to write state", carriers: "ident:err", verdict: "sink"},
	{file: "internal/prtracker/tracker.go", fn: "PollOnce", msg: "[prtracker] failed to poll PR", carriers: "ident:err", verdict: "sink"},
	{file: "internal/prtracker/tracker.go", fn: "PollOnce", msg: "[prtracker] failed to read state", carriers: "ident:err", verdict: "sink"},
	{file: "internal/prtracker/tracker.go", fn: "PollOnce", msg: "[prtracker] failed to write state", carriers: "ident:err", verdict: "sink"},
	{file: "internal/prtracker/tracker.go", fn: "extractPRs", msg: "[prtracker] failed to unmarshal PRs from state", carriers: "ident:err", verdict: "sink"},
	{file: "internal/remediation/remediation.go", fn: "OnMerge", msg: "remediation: failed to list ArgoCD applications", carriers: "ident:err", verdict: "sink"},
	{file: "internal/remediation/remediation.go", fn: "OnMergeRefresh", msg: "remediation: failed to refresh addon app after PR merge", carriers: "ident:err", verdict: "sink"},
	{file: "internal/remediation/remediation.go", fn: "OnMergeRefresh", msg: "remediation: failed to refresh bootstrap app after PR merge", carriers: "ident:lastErr", verdict: "sink"},
	{file: "internal/remediation/remediation.go", fn: "act", msg: "remediation: re-sync failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/remediation/remediation.go", fn: "act", msg: "remediation: terminate operation failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/remediation/remediation.go", fn: "act", msg: "remediation: terminate returned benign 'no operation' error; proceeding to sync", carriers: "ident:err", verdict: "sink"},
	{file: "internal/schema/validator.go", fn: "LogValidationFailure", msg: "schema_validation_failed", carriers: "ident:failure.Violations", verdict: "safe", reason: "Violations holds one “<json pointer>: <message>” line per schema violation. The pointer is a location in the operator’s own file and the message is the JSON Schema library’s own wording about the shape — neither quotes the offending VALUE, so a repository address with a token in it cannot arrive here. Reviewed by hand as part of B16."},
	{file: "internal/secrets/orphans.go", fn: "scanOrphans", msg: "[secrets] orphan scan: could not connect — keeping this cluster's previous leftover-secret records", carriers: "ident:err", verdict: "sink"},
	{file: "internal/secrets/orphans.go", fn: "scanOrphans", msg: "[secrets] orphan scan: could not get credentials — keeping this cluster's previous leftover-secret records", carriers: "call:credsafe.Sentence", verdict: "safe", reason: "internal/credsafe already reduced this to one of Sharko's own fixed sentences before it reached slog, so there are no provider words left in it."},
	{file: "internal/secrets/orphans.go", fn: "scanOrphans", msg: "[secrets] orphan scan: could not list secrets — keeping this namespace's previous leftover-secret records", carriers: "ident:err", verdict: "sink"},
	{file: "internal/secrets/orphans.go", fn: "deleteDisabledAddonSecret", msg: "[secrets] could not check a leftover secret of a disabled addon — leaving it", carriers: "ident:err", verdict: "sink"},
	{file: "internal/secrets/orphans.go", fn: "deleteDisabledAddonSecret", msg: "[secrets] could not delete a leftover secret of a disabled addon — leaving it", carriers: "ident:err", verdict: "sink"},
	{file: "internal/secrets/orphans.go", fn: "CleanUpSwitchedOffAddon", msg: "[secrets] clean-up of a removed addon: could not connect — leaving this cluster's Secret as a leftover", carriers: "ident:err", verdict: "sink"},
	{file: "internal/secrets/orphans.go", fn: "CleanUpSwitchedOffAddon", msg: "[secrets] clean-up of a removed addon: could not get credentials — leaving this cluster's Secret as a leftover", carriers: "call:credsafe.Sentence", verdict: "safe", reason: "internal/credsafe already reduced this to one of Sharko's own fixed sentences before it reached slog, so there are no provider words left in it."},
	{file: "internal/secrets/orphans.go", fn: "CleanUpSwitchedOffAddon", msg: "[secrets] clean-up of a removed addon: could not list secrets — leaving them as leftovers", carriers: "ident:err", verdict: "sink"},
	{file: "internal/api/catalog_org.go", fn: "handleDeleteOrgCatalogAddon", msg: "[catalog] could not remove every Secret of the add-on being removed — those stay as leftovers", carriers: "ident:cerr", verdict: "sink"},
	{file: "internal/secrets/reconciler.go", fn: "CheckAll", msg: "[secrets] could not check this addon-values secret — carrying on with the rest", carriers: "ident:checkErr", verdict: "sink"},
	{file: "internal/secrets/reconciler.go", fn: "reconcile", msg: "[secrets] could not work out which secrets to push — nothing was pushed this run", carriers: "ident:err", verdict: "sink"},
	{file: "internal/secrets/reconciler.go", fn: "reconcile", msg: "[secrets] could not open the secrets store — nothing was pushed this run", carriers: "ident:storeErr", verdict: "sink"},
	{file: "internal/secrets/scan_namespaces.go", fn: "loadNamespaceRecord", msg: "[secrets] orphan scan: could not read the saved list of addon secret namespaces — using what this server has seen so far, and not saving until it can be read", carriers: "ident:err", verdict: "sink"},
	{file: "internal/secrets/scan_namespaces.go", fn: "saveNamespaceRecord", msg: "[secrets] orphan scan: could not save the list of addon secret namespaces — it is kept in memory and saved on a later pass", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/addon.go", fn: "GetAddonDetail", msg: "could not fetch applicationset status", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/addon.go", fn: "GetAddonValuesAndSchema", msg: "ignoring unparseable values schema", carriers: "ident:perr", verdict: "sink"},
	{file: "internal/service/addon.go", fn: "getCatalogUncached", msg: "could not fetch argocd applications", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/addon.go", fn: "getCatalogV4", msg: "could not fetch argocd applications", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/addon.go", fn: "getVersionMatrixUncached", msg: "could not fetch argocd applications", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/addon.go", fn: "getVersionMatrixV4", msg: "could not fetch argocd applications", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "GetClusterAddonValues", msg: "could not parse cluster overrides file", carriers: "ident:uerr", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "GetClusterAddonValues", msg: "ignoring unparseable values schema", carriers: "ident:jerr", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "GetClusterComparison", msg: "could not fetch argocd apps", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "GetClusterComparison", msg: "could not fetch argocd clusters for server url", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "GetClusterComparison", msg: "could not fetch argocd connection info", carriers: "ident:connErr", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "GetClusterDetail", msg: "could not fetch argocd apps for cluster", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "GetClusterDetail", msg: "could not fetch argocd clusters for server url", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "GetConfigDiff", msg: "could not marshal cluster values for addon", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "GetConfigDiff", msg: "no global defaults found for addon", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "getClusterValuesV4", msg: "could not parse cluster values file for addon", carriers: "ident:uErr", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "getClusterValuesV4", msg: "could not read cluster values file for addon", carriers: "ident:rErr", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "getConfigDiffV4", msg: "could not read cluster values for addon", carriers: "ident:cErr", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "getConfigDiffV4", msg: "no global defaults found for addon", carriers: "ident:gErr", verdict: "sink"},
	{file: "internal/service/cluster.go", fn: "listClustersUncached", msg: "could not fetch argocd clusters", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/connection.go", fn: "List", msg: "connection skipped: required fields empty (legacy store entry)", carriers: "ident:missing", verdict: "safe", reason: "missing holds FIELD NAMES from missingRequiredConnectionFields, which appends string literals. No stored connection value reaches it, and naming the empty fields is what tells the operator which legacy record to repair."},
	{file: "internal/service/dashboard.go", fn: "getStatsUncached", msg: "could not fetch argocd applications for dashboard", carriers: "ident:appsErr", verdict: "sink"},
	{file: "internal/service/dashboard.go", fn: "getStatsUncached", msg: "could not fetch argocd clusters for dashboard", carriers: "ident:clustersErr", verdict: "sink"},
	{file: "internal/service/dashboard.go", fn: "getStatsUncached", msg: "could not fetch bootstrap app status for dashboard", carriers: "ident:bootstrapErr", verdict: "sink"},
	{file: "internal/service/observability.go", fn: "getOverviewUncached", msg: "could not fetch argocd version", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/observability.go", fn: "getOverviewUncached", msg: "could not fetch git clusters for configured count", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/upgrade.go", fn: "CheckUpgrade", msg: "conflict check failed for global values", carriers: "ident:conflictErr", verdict: "sink"},
	{file: "internal/service/upgrade.go", fn: "CheckUpgrade", msg: "could not fetch global values", carriers: "ident:globalErr", verdict: "sink"},
	{file: "internal/service/upgrade.go", fn: "CheckUpgrade", msg: "current version not available in Helm repo, searching for fallback", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/upgrade.go", fn: "CheckUpgrade", msg: "fallback version fetch also failed", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/upgrade.go", fn: "checkClusterConflictsV3", msg: "conflict check failed for cluster", carriers: "ident:conflictErr", verdict: "sink"},
	{file: "internal/service/upgrade.go", fn: "checkClusterConflictsV3", msg: "could not fetch cluster addons config", carriers: "ident:clusterErr", verdict: "sink"},
	{file: "internal/service/upgrade.go", fn: "checkClusterConflictsV3", msg: "could not parse cluster addons", carriers: "ident:parseErr", verdict: "sink"},
	{file: "internal/service/upgrade.go", fn: "checkClusterConflictsV4", msg: "conflict check failed for cluster", carriers: "ident:conflictErr", verdict: "sink"},
	{file: "internal/service/upgrade.go", fn: "checkClusterConflictsV4", msg: "could not list cluster-addons/*.yaml", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/upgrade.go", fn: "fetchAdvisoryMap", msg: "advisories fetch failed, proceeding without security data", carriers: "ident:err", verdict: "sink"},
	{file: "internal/service/upgrade.go", fn: "previewFollowDefaultsV4", msg: "could not download the chart defaults the global values file was generated from", carriers: "ident:err", verdict: "sink"},
	{file: "internal/settings/store.go", fn: "GetManagedSecretsSettings", msg: "managed secrets settings: settings read failed, serving last-known values from cache", carriers: "ident:err", verdict: "sink"},
	{file: "internal/settings/store.go", fn: "IsAPITest", msg: "probe_mode: settings read failed, serving last-known value from cache", carriers: "ident:err", verdict: "sink"},
	{file: "internal/settings/store.go", fn: "IsAddonValuesEngineEnabled", msg: "addon_values_engine_enabled: settings read failed, serving last-known value from cache", carriers: "ident:err", verdict: "sink"},
	{file: "internal/settings/store.go", fn: "IsInlineCredentialsAllowed", msg: "allow_inline_credentials: settings read failed, serving last-known value from cache", carriers: "ident:err", verdict: "sink"},
	{file: "internal/settings/store.go", fn: "IsManagedClusterSelfHealEnabled", msg: "managed_cluster_self_heal: settings read failed, serving last-known value from cache", carriers: "ident:err", verdict: "sink"},
	{file: "internal/verify/stage1.go", fn: "logCleanupFailure", msg: "connection test cleanup failed; Sharko left a test object on the cluster", carriers: "call:credsafe.Sentence ident:err", verdict: "safe", reason: "err reaches slog only through two calls: ClassifyError(err), which returns one of Sharko's fixed ERR_* codes, and credsafe.Sentence(err), which reduces it to one of Sharko's own fixed sentences. No words the cluster sent are left in either."},
	{file: "tests/e2e/harness/gitfake/cmd/gitfake-server/main.go", fn: "main", msg: "gitfake-server: graceful shutdown error", carriers: "ident:err", verdict: "sink"},
	{file: "tests/e2e/harness/gitfake/cmd/gitfake-server/main.go", fn: "main", msg: "gitfake-server: init gitfake failed", carriers: "ident:err", verdict: "sink"},
	{file: "tests/e2e/harness/gitfake/cmd/gitfake-server/main.go", fn: "main", msg: "gitfake-server: listener failed", carriers: "ident:err", verdict: "sink"},
	{file: "tests/e2e/harness/gitfake/cmd/gitfake-server/main.go", fn: "main", msg: "gitfake-server: seed failed", carriers: "ident:err", verdict: "sink"},
}

// logGuardRepoRoot walks up from the test's working directory until it finds
// go.mod.
func logGuardRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for i := 0; i < 10; i++ {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	t.Fatal("could not find the repository root (no go.mod above the test's working directory) — the guard would sweep nothing")
	return ""
}

// discoverLogSites type-checks the tree and reports every slog call that
// touches an error or an opaque payload, keyed the same way the list is.
func discoverLogSites(t *testing.T) map[string]discoveredLogSite {
	t.Helper()
	root := logGuardRepoRoot(t)
	for _, dir := range logGuardSweepDirs {
		if _, err := os.Stat(filepath.Join(root, dir)); err != nil {
			t.Fatalf("swept directory %q does not exist — the guard silently covers less than it claims: %v", dir, err)
		}
	}

	pkgs := loadTypedPackages(t, root, "./...")
	found := map[string]discoveredLogSite{}
	filesRead := walkSlogCalls(pkgs, root, func(file, funcName, msg string, site discoveredLogSite) {
		found[file+"::"+funcName+"::"+msg+"::"+joinSet(site.carriers)] = site
	})

	if filesRead != wantSweptGoFiles {
		t.Fatalf(`the walk read %d shipping Go files, want exactly %d.

Fewer means it is not reaching the tree any more, and nothing it reports can be
trusted. More means the tree grew — update wantSweptGoFiles once you have
looked at whether the new files log anything.`, filesRead, wantSweptGoFiles)
	}
	return found
}

// inSweptDir keeps the walk's remit to the three directories this guard
// claims to cover, so a package added elsewhere in the module cannot quietly
// widen or narrow what the list is compared against.
func inSweptDir(relPath string) bool {
	for _, dir := range logGuardSweepDirs {
		if strings.HasPrefix(relPath, dir+"/") {
			return true
		}
	}
	return false
}

// TestLogErrorGuard_TheListIsWellFormed pins the list itself before it is used
// to judge anything.
func TestLogErrorGuard_TheListIsWellFormed(t *testing.T) {
	if len(logGuardSites) == 0 {
		t.Fatal("logGuardSites is empty — an empty list agrees with everything and proves nothing")
	}
	seen := map[string]bool{}
	sink, safe := 0, 0
	for _, s := range logGuardSites {
		key := s.file + "::" + s.fn + "::" + s.msg + "::" + s.carriers
		if seen[key] {
			t.Errorf("%s is listed twice — a duplicate hides whichever entry is wrong", key)
		}
		seen[key] = true
		switch s.verdict {
		case "sink":
			sink++
			if s.reason != "" {
				t.Errorf("%s is marked sink but carries a reason (%q) — sink needs no reason, and a reason there reads as an excuse for something else", key, s.reason)
			}
		case "safe":
			safe++
			if strings.TrimSpace(s.reason) == "" {
				t.Errorf("%s is marked safe with no reason. A reason in words is the whole cost of the escape hatch; without one this is an unexplained hole.", key)
			}
		default:
			t.Errorf("%s has verdict %q — it must be exactly \"sink\" or \"safe\"", key, s.verdict)
		}
		if s.carriers == "" {
			t.Errorf("%s lists no carriers, so it should not be in this list at all", key)
		}
	}
	if sink == 0 {
		t.Error("not one entry is protected by the log sink — the list cannot be describing a tree in which B9 landed")
	}
	if safe == 0 {
		t.Error("every entry claims the sink protects it — that is not this codebase, so the list has stopped describing it")
	}
}

// TestLogErrorGuard_ListMatchesTheTree is the guard. It fails in both
// directions and names every disagreement rather than the first.
func TestLogErrorGuard_ListMatchesTheTree(t *testing.T) {
	found := discoverLogSites(t)

	listed := map[string]logGuardSite{}
	for _, s := range logGuardSites {
		listed[s.file+"::"+s.fn+"::"+s.msg+"::"+s.carriers] = s
	}

	if len(found) != len(logGuardSites) {
		t.Errorf("the walk found %d slog sites carrying a raw value; the list has %d entries. The named disagreements below say which.", len(found), len(logGuardSites))
	}

	var unlisted, stale, overclaimed []string

	for key, site := range found {
		entry, ok := listed[key]
		if !ok {
			unlisted = append(unlisted, key)
			continue
		}
		// An entry may only claim the sink protects it when every carrier is
		// an error value. A string the sink cannot type-check needs the
		// written-reason escape hatch instead.
		if entry.verdict == "sink" && (site.kinds[carrierRawString] || site.kinds[carrierSafeCall]) {
			overclaimed = append(overclaimed, key+" (carries "+joinSet(site.kinds)+")")
		}
	}
	for key := range listed {
		if _, ok := found[key]; !ok {
			stale = append(stale, key)
		}
	}

	report := func(label string, items []string, why string) {
		if len(items) == 0 {
			return
		}
		sort.Strings(items)
		t.Errorf("%s (%d):\n  %s\n\n%s", label, len(items), strings.Join(items, "\n  "), why)
	}

	report("slog calls that touch an error or an opaque payload but are NOT in logGuardSites", unlisted,
		"Every one of these has to be classified. If it hands slog an error VALUE, the sink replaces the "+
			"words with credsafe.LogClass and the entry is verdict \"sink\". If it hands slog a string or an "+
			"opaque payload — a response body, err.Error(), an fmt.Sprintf of either, a []string of a "+
			"library's own messages — the sink cannot help, and the right move is to stop logging that value, "+
			"not to add a \"safe\" entry for it. Do not delete the entry to make this pass.")

	report("entries in logGuardSites that no longer match anything in the tree", stale,
		"A stale entry is a hole: the list stops describing the tree, and the next real site can hide behind "+
			"the mismatch. If the line moved or its carriers changed, update the entry — the carriers field is "+
			"part of the key on purpose, so a line that starts carrying something new shows up as one stale "+
			"entry plus one unlisted site rather than passing quietly.")

	report("entries claiming the log sink protects them when it cannot", overclaimed,
		"RedactHandler classifies by TYPE. A value that is already a string when it reaches slog has no type "+
			"left to classify, so \"sink\" is a claim that does not apply. Either stop logging the value or "+
			"mark the entry \"safe\" and write down why the string is Sharko's own words.")
}
