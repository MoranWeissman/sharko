package orchestrator

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/gitprovider"
)

// LO raw API answers. The orchestrator built answers out of the error it
// got back: the Git host's message, Kubernetes' Forbidden text, the YAML
// reader's quote of a broken line. Each of those answers is now one of the
// sentences below. These tests pin every new sentence by its exact whole
// text, then drive the real call with a realistic outside error and ban the
// other side's words.

// lorawSecret stands for a value inside a file Sharko read from Git. The
// YAML reader quotes lines of the file it could not read, so this must
// never reach an answer.
const lorawSecret = "zz-not-a-real-token-77"

func TestLORawAPI_OrchestratorSentencesExact(t *testing.T) {
	pins := map[string]string{
		MigrationReadFailedError(GitHostTokenRejectedReason): "Sharko could not read the repository from the Git host, so the migration stopped. " +
			"The Git host did not accept Sharko's Git token. Check the Git token in Settings.",
		MigrationFileNotValidError("configuration/managed-clusters.yaml"): "configuration/managed-clusters.yaml in Git is not valid, " +
			"so Sharko could not migrate this repo. Fix the file, then try again.",
		MigrationFileWouldNotBeValidError("catalog/addons.yaml"): "refusing to migrate: the new catalog/addons.yaml would not be valid. " +
			"Nothing was written. The server log has more detail.",
		MigrationAutoMergeFailedWarning(GitHostCannotMergeReason, "https://example.com/pull/1"): "The migration pull request is open and ready, " +
			"but Sharko could not merge it for you. The Git host says the pull request cannot be merged yet, for example because a required " +
			"check has not passed or a review is needed. Merge it yourself at https://example.com/pull/1 — everything in it is correct.",
		MigrationStoppedError: "Sharko could not build the migration, so it stopped and changed nothing. The server log has more detail.",
		EnginePinNotValidError: "Sharko could not read the engine version from sharko-engine.yaml in Git, because the file is not in the " +
			"shape Sharko writes. Fix the file, then try again.",
		LayoutProbeFailedError("main", GitHostUnreachableReason): "Sharko could not read sharko-engine.yaml from the main branch, so it could " +
			"not tell which layout the repository uses, and it stopped. Sharko could not reach the Git host.",
		LayoutProbeFailedError("", GitHostTimeoutReason): "Sharko could not read sharko-engine.yaml from the repository's default branch, so it " +
			"could not tell which layout the repository uses, and it stopped. The Git host did not answer in time.",
		HandoffEnginePinReadFailedError("main", GitHostTimeoutReason): "Sharko could not read sharko-engine.yaml from the main branch, so it " +
			"could not start the new engine. The Git host did not answer in time.",
		CatalogReadFailedError("configuration/addons-catalog.yaml", "main", GitHostNotThereReason): "Sharko could not read the add-on catalog " +
			"configuration/addons-catalog.yaml from the main branch. The Git host says the repository, branch or file is not there.",
		CatalogNotValidError("catalog/addons.yaml"): "The add-on catalog catalog/addons.yaml in Git is not valid. Fix the file, then try again.",
		KubeconfigNotValidError("prod-eu"): `Sharko could not read the kubeconfig given for cluster "prod-eu" as a kubeconfig. ` +
			"Check that it is a whole, valid kubeconfig, then try again.",
		ClusterListNotValidForSecretPathError: "managed-clusters.yaml in Git is not valid, so Sharko could not change the secret path in it. " +
			"Fix the file, then try again.",
		ConnectionOwnerUnreadableError("prod-eu", ConnectionReadNotAllowedError): `Cluster "prod-eu" may already have an ArgoCD connection, ` +
			"but Sharko could not read who owns it, so it did not write over it. Kubernetes did not let Sharko read the cluster's ArgoCD " +
			"connection. Check that Sharko is allowed to read Secrets in the ArgoCD namespace.",
		UpdateAddonsReadFailedError("configuration/managed-clusters.yaml", "main", "prod-eu", GitHostTokenRejectedReason): "Sharko could not " +
			"read configuration/managed-clusters.yaml from the main branch, so it stopped before changing the add-ons of cluster prod-eu. " +
			"The Git host did not accept Sharko's Git token. Check the Git token in Settings.",
		KubernetesNotAllowedReason: "Kubernetes did not let Sharko do this. Check what Sharko's service account is allowed to do in its namespace.",
		KubernetesNotThereReason:   "Kubernetes says what Sharko asked for is not there.",
		KubernetesConflictReason:   "Something else changed it in Kubernetes at the same time. Try again.",
		KubernetesTimeoutReason:    "Kubernetes did not answer in time.",
		ApplicationSetsNotAllowedReason: "Kubernetes did not let Sharko do this. Check what Sharko's service account is allowed to do " +
			"with ApplicationSets in the ArgoCD namespace.",
	}
	for got, want := range pins {
		if got != want {
			t.Errorf("sentence changed:\n got %q\nwant %q", got, want)
		}
	}
}

// KubernetesReason picks by the error's type. A Forbidden error's own text
// names the resource and the service account; none of it comes through.
func TestLORawAPI_KubernetesReason_ByKindNeverByWords(t *testing.T) {
	got := KubernetesReason(lol3K8sForbidden("sharko-dashboards"))
	if got != KubernetesNotAllowedReason {
		t.Fatalf("Forbidden: got %q", got)
	}
	lol3NoRawWords(t, got, "sharko-dashboards", "forbidden", "secrets")
	if got := KubernetesReason(context.DeadlineExceeded); got != KubernetesTimeoutReason {
		t.Errorf("deadline: got %q", got)
	}
	if got := KubernetesReason(errString("dial tcp 10.0.0.1:443: connect: connection refused")); got != ServerLogHasMoreReason {
		t.Errorf("other: got %q", got)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

// ── the migration ──────────────────────────────────────────────────────

// A v3 cluster list that does not parse. The YAML reader's error quotes
// the broken line, secret and all; the answer names the file only.
func TestLORawAPI_Migration_ClusterListNotValid_NoParserWords(t *testing.T) {
	files := newV3FixtureRepo()
	files["configuration/managed-clusters.yaml"] = []byte("clusters:\n  - name: prod-eu\n    token: " + lorawSecret + "\n   bad: [unclosed\n")
	git := newMigrationFakeGit(files)
	orch := newMigrationOrchestrator(t, git)

	_, err := orch.PreviewMigration(context.Background())
	if err == nil {
		t.Fatal("preview of a repo with a broken cluster list succeeded")
	}
	got := MigrationErrorSentence(err)
	if want := MigrationFileNotValidError("configuration/managed-clusters.yaml"); got != want {
		t.Fatalf("answer:\n got %q\nwant %q", got, want)
	}
	lol3NoRawWords(t, got, lorawSecret, "yaml:", "line ", "reading configuration")
}

// lorawListFailGit is the migration fake with a Git host that refuses
// every directory listing.
type lorawListFailGit struct {
	*migrationFakeGit
	listErr error
}

func (f *lorawListFailGit) ListDirectory(context.Context, string, string) ([]string, error) {
	return nil, f.listErr
}

func TestLORawAPI_Migration_ListRefused_SaysKind(t *testing.T) {
	git := &lorawListFailGit{migrationFakeGit: newMigrationFakeGit(newV3FixtureRepo()), listErr: lol3GitHostErr(http.StatusUnauthorized)}
	orch := newMigrationOrchestrator(t, git)

	_, err := orch.PreviewMigration(context.Background())
	if err == nil {
		t.Fatal("preview with a refused listing succeeded")
	}
	got := MigrationErrorSentence(err)
	if want := MigrationReadFailedError(GitHostTokenRejectedReason); got != want {
		t.Fatalf("answer:\n got %q\nwant %q", got, want)
	}
	lol3NoRawWords(t, got, "listing ", "401")
}

func TestLORawAPI_Migration_WriteRefused_SaysStepAndKind(t *testing.T) {
	git := newMigrationFakeGit(newV3FixtureRepo())
	git.batchErr = lol3GitHostErr(http.StatusForbidden)
	orch := newMigrationOrchestrator(t, git)

	_, err := orch.MigrateV3ToV4(context.Background(), MigrateRequest{Yes: true})
	if err == nil {
		t.Fatal("migrate with a refused write succeeded")
	}
	if len(git.branches) != 1 {
		t.Fatalf("want one branch, got %v", git.branches)
	}
	got := MigrationErrorSentence(err)
	if want := GitWriteFilesFailedError(git.branches[0], GitHostNotAllowedReason); got != want {
		t.Fatalf("answer:\n got %q\nwant %q", got, want)
	}
	lol3NoRawWords(t, got, "writing files on branch", "403")
}

// lorawMergeFailGit is the migration fake with a Git host that will not
// merge the pull request.
type lorawMergeFailGit struct {
	*migrationFakeGit
	mergeErr error
}

func (f *lorawMergeFailGit) MergePullRequest(context.Context, int) error { return f.mergeErr }

var _ gitprovider.GitProvider = (*lorawMergeFailGit)(nil)

func TestLORawAPI_Migration_AutoMergeRefused_WarningSaysWhy(t *testing.T) {
	git := &lorawMergeFailGit{migrationFakeGit: newMigrationFakeGit(newV3FixtureRepo()), mergeErr: lol3GitHostErr(http.StatusMethodNotAllowed)}
	orch := newMigrationOrchestrator(t, git)
	yes := true

	res, err := orch.MigrateV3ToV4(context.Background(), MigrateRequest{Yes: true, AutoMerge: &yes})
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if len(res.Warnings) != 1 {
		t.Fatalf("want one warning, got %q", res.Warnings)
	}
	if want := MigrationAutoMergeFailedWarning(GitHostCannotMergeReason, "https://example.com/pull/1"); res.Warnings[0] != want {
		t.Fatalf("warning:\n got %q\nwant %q", res.Warnings[0], want)
	}
	lol3NoRawWords(t, res.Warnings[0], "405", "auto-merge failed")
}

// Kubernetes would not let Sharko read the ApplicationSets that keep the
// fleet running. The refusal says so in Sharko's words, and still promises
// nothing was written.
func TestLORawAPI_Migration_HandoffListRefused_SaysKind(t *testing.T) {
	git := newMigrationFakeGit(newV3FixtureRepo())
	m := defaultMigrationAppSets()
	m.listErr = lol3K8sForbidden("applicationsets")
	orch := newMigrationOrchestratorWithAppSets(t, git, m)

	_, err := orch.MigrateV3ToV4(context.Background(), MigrateRequest{Yes: true})
	if err == nil {
		t.Fatal("migrate with the ApplicationSets unreadable succeeded")
	}
	got := MigrationErrorSentence(err)
	want := "refusing to migrate: Sharko could not read the ApplicationSets that keep this fleet's addons running, so it cannot make " +
		"them safe before this pull request takes away what they read. " + ApplicationSetsNotAllowedReason + " Nothing was written"
	if got != want {
		t.Fatalf("answer:\n got %q\nwant %q", got, want)
	}
	lol3NoRawWords(t, got, "forbidden", "applicationsets \"")
	if len(git.branches) != 0 {
		t.Errorf("a branch was made: %v", git.branches)
	}
}

// ── the engine pin ─────────────────────────────────────────────────────

func TestLORawAPI_EnginePin_NotValid_NoParserWords(t *testing.T) {
	for _, call := range []string{"check", "upgrade"} {
		t.Run(call, func(t *testing.T) {
			git := newMockGitProvider()
			git.files[EnginePinPath] = []byte("kind: Application\nspec:\n  token: " + lorawSecret + "\n bad: [unclosed\n")
			orch := New(nil, defaultCreds(), newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)
			var err error
			if call == "check" {
				_, err = orch.CheckEnginePin(context.Background())
			} else {
				_, err = orch.UpgradeEnginePin(context.Background(), nil, false)
			}
			if err == nil {
				t.Fatal("a broken engine pin was read")
			}
			got, ok := OwnWords(err)
			if !ok || got != EnginePinNotValidError {
				t.Fatalf("answer %q (own words %v)", got, ok)
			}
			lol3NoRawWords(t, got, lorawSecret, "yaml:", "reading engine pin")
		})
	}
}

// ── a pasted kubeconfig ────────────────────────────────────────────────

func TestLORawAPI_Register_KubeconfigNotValid_NoParserWords(t *testing.T) {
	o := New(nil, defaultCreds(), newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	_, err := o.RegisterCluster(context.Background(), RegisterClusterRequest{
		Name:       "prod-eu",
		Provider:   "kubeconfig",
		Kubeconfig: "apiVersion: v1\nusers:\n- name: u\n  user:\n    token: " + lorawSecret + "\n bad: [unclosed\n",
	})
	if err == nil {
		t.Fatal("a broken kubeconfig was accepted")
	}
	got, ok := OwnWords(err)
	if !ok || got != KubeconfigNotValidError("prod-eu") {
		t.Fatalf("answer %q (own words %v)", got, ok)
	}
	lol3NoRawWords(t, got, lorawSecret, "yaml:", "invalid kubeconfig", "parsing inline")
}

// ── reading who owns the cluster's ArgoCD connection ───────────────────

func TestLORawAPI_OwnershipRead_Refused_SaysKind(t *testing.T) {
	mgr := newMockArgoSecretManager()
	mgr.secretDetailErr = lol3K8sForbidden("prod-eu")
	o := New(nil, defaultCreds(), newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	o.SetArgoSecretManager(mgr, "")

	err := o.refuseWhenSecretOwnedByAnotherTool(context.Background(), "prod-eu")
	if err == nil {
		t.Fatal("an unreadable owner was not refused")
	}
	got, ok := OwnWords(err)
	if want := ConnectionOwnerUnreadableError("prod-eu", ConnectionReadNotAllowedError); !ok || got != want {
		t.Fatalf("answer:\n got %q\nwant %q", got, want)
	}
	lol3NoRawWords(t, got, "forbidden", `secrets "prod-eu"`)
}

// ── reading the add-on catalog ─────────────────────────────────────────

func TestLORawAPI_CatalogNotValid_NoParserWords(t *testing.T) {
	git := newMockGitProvider()
	git.files["configuration/addons-catalog.yaml"] = []byte("applicationsets:\n  - name: datadog\n    token: " + lorawSecret + "\n bad: [unclosed\n")
	o := New(nil, defaultCreds(), newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)

	_, err := o.requireAddonsInCatalog(context.Background(), []string{"datadog"})
	if err == nil {
		t.Fatal("a broken catalog was read")
	}
	got := GitErrorSentence(err)
	if want := CatalogNotValidError("configuration/addons-catalog.yaml"); got != want {
		t.Fatalf("answer:\n got %q\nwant %q", got, want)
	}
	lol3NoRawWords(t, got, lorawSecret, "yaml:", "parsing addon catalog")
	if strings.Contains(got, "line ") {
		t.Errorf("the answer quotes a line of the file: %q", got)
	}
}
