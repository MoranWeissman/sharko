package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/go-github/v68/github"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/MoranWeissman/sharko/internal/argosecrets"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/providers"
	"github.com/MoranWeissman/sharko/internal/remoteclient"
	"github.com/MoranWeissman/sharko/internal/testutil/rawleak"
)

// LO L3. The error field of a register, remove, un-adopt, adopt or add-on
// answer carried the Go error's own words: whatever the Git host,
// Kubernetes or the cluster said, wrapped in Sharko's step names. Now it
// says which step failed and what kind of failure it was, in Sharko's own
// words. These tests pin each new sentence by its exact whole text, and ban
// the raw words that used to be there.

// lol3RawWords stands for whatever the other side said. None of it may
// reach an answer.
const lol3RawWords = "RAW-HOST-WORDS"

// lol3RawAddress stands for an address inside the other side's words.
const lol3RawAddress = "git.example.invalid"

// lol3GitHostErr is the error the GitHub client gives for an HTTP status.
// Its own text names the request and the host's message.
func lol3GitHostErr(status int) error {
	u, _ := url.Parse("https://" + lol3RawAddress + "/repos/acme/gitops/pulls")
	return &github.ErrorResponse{
		Response: &http.Response{StatusCode: status, Request: &http.Request{Method: http.MethodPost, URL: u}},
		Message:  lol3RawWords,
	}
}

// lol3K8sForbidden is the error Kubernetes gives when Sharko may not touch
// a Secret. Its own text names the Secret and the service account.
func lol3K8sForbidden(name string) error {
	return apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, name, errors.New(lol3RawWords))
}

// lol3NoRawWords fails when the answer still carries the other side's
// words, or one of the old wrappers Sharko put round them.
func lol3NoRawWords(t *testing.T, got string, old ...string) {
	t.Helper()
	for _, banned := range append([]string{lol3RawWords, lol3RawAddress}, old...) {
		if rawleak.Contains(got, banned) {
			t.Errorf("the answer still carries %q:\n%s", banned, got)
		}
	}
}

// lol3OnlyBranch is the one branch commitChangesWithMeta made.
func lol3OnlyBranch(t *testing.T, git *mockGitProvider) string {
	t.Helper()
	if len(git.branches) != 1 {
		t.Fatalf("want exactly one branch made, got %v", git.branches)
	}
	return git.branches[0]
}

// ── the reason sentences ───────────────────────────────────────────────

func TestLOL3_ReasonSentencesExact(t *testing.T) {
	pins := map[string]string{
		GitHostRateLimitedReason:         "The Git host says Sharko has asked too often. Wait a minute or two, then try again.",
		GitHostTokenRejectedReason:       "The Git host did not accept Sharko's Git token. Check the Git token in Settings.",
		GitHostNotAllowedReason:          "The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository.",
		GitHostNotThereReason:            "The Git host says the repository, branch or file is not there.",
		GitHostCannotMergeReason:         "The Git host says the pull request cannot be merged yet, for example because a required check has not passed or a review is needed.",
		GitHostConflictReason:            "The Git host says something else changed the same files at the same time.",
		GitHostTimeoutReason:             "The Git host did not answer in time.",
		GitHostUnreachableReason:         "Sharko could not reach the Git host.",
		GitHostTLSReason:                 "Sharko could not make a secure connection to the Git host.",
		ServerLogHasMoreReason:           "The server log has more detail.",
		ConnectionReadNotAllowedError:    "Kubernetes did not let Sharko read the cluster's ArgoCD connection. Check that Sharko is allowed to read Secrets in the ArgoCD namespace.",
		ConnectionReadTimeoutError:       "Kubernetes did not answer in time when Sharko tried to read the cluster's ArgoCD connection.",
		ConnectionReadFailedError:        "Sharko could not read the cluster's ArgoCD connection. The server log has more detail.",
		ClusterRejectedCredentialsReason: "The cluster did not accept Sharko's credentials.",
		ClusterNotAllowedReason:          "The cluster did not let Sharko's credentials do this.",
		ClusterUnreachableReason:         "Sharko could not reach the cluster.",
		ClusterTLSReason:                 "Sharko could not make a secure connection to the cluster.",
		ClusterTimeoutReason:             "The cluster did not answer in time.",
		ClusterAWSLoginReason:            "Sharko could not get an AWS login for the cluster.",
		ClusterNoCredentialsError:        "Sharko found no credentials for the cluster, so it could not reach it.",
		ClusterCredentialsFailedError:    "Sharko could not get the cluster's credentials, so it could not reach it. The server log has more detail.",
		ApplicationSetsNoReaderClause:    "Sharko has no read access to ApplicationSets in this install",
		ApplicationSetsNotAllowedClause:  "Kubernetes did not let Sharko read them",
		ApplicationSetsTimeoutClause:     "Kubernetes did not answer in time",
		ApplicationSetsNoTypeClause:      "this cluster has no ApplicationSet resource type",
		ApplicationSetsFailedClause:      "the server log has more detail",
		ClusterListNotValidForLabelError: "managed-clusters.yaml in Git is not valid, so Sharko could not change the addon label in it. Fix the file, then try again.",
		AdoptFilesFailedError:            "Sharko could not build the files for this change. The server log has more detail.",
	}
	for got, want := range pins {
		if got != want {
			t.Errorf("sentence changed:\n got %q\nwant %q", got, want)
		}
	}
}

func TestLOL3_GitHostReason_ByKindNeverByWords(t *testing.T) {
	cases := []struct {
		name  string
		err   error
		merge bool
		want  string
	}{
		{"401", lol3GitHostErr(http.StatusUnauthorized), false, GitHostTokenRejectedReason},
		{"403", lol3GitHostErr(http.StatusForbidden), false, GitHostNotAllowedReason},
		{"404", lol3GitHostErr(http.StatusNotFound), false, GitHostNotThereReason},
		{"405 on the merge", lol3GitHostErr(http.StatusMethodNotAllowed), true, GitHostCannotMergeReason},
		{"405 elsewhere", lol3GitHostErr(http.StatusMethodNotAllowed), false, ServerLogHasMoreReason},
		{"409", lol3GitHostErr(http.StatusConflict), false, GitHostConflictReason},
		{"gitea 401", fmt.Errorf("create branch: %w", &gitprovider.HTTPStatusError{Status: 401, Err: errors.New(lol3RawWords)}), false, GitHostTokenRejectedReason},
		{"gitea 403", fmt.Errorf("create branch: %w", &gitprovider.HTTPStatusError{Status: 403, Err: errors.New(lol3RawWords)}), false, GitHostNotAllowedReason},
		{"gitea 409", fmt.Errorf("create branch: %w", &gitprovider.HTTPStatusError{Status: 409, Err: errors.New(lol3RawWords)}), false, GitHostConflictReason},
		{"wrapped 403", fmt.Errorf("creating pull request: %w", lol3GitHostErr(http.StatusForbidden)), false, GitHostNotAllowedReason},
		{"rate limited", errors.New("API rate limit exceeded for " + lol3RawWords), false, GitHostRateLimitedReason},
		{"file not there", fmt.Errorf("%s: %w", lol3RawWords, gitprovider.ErrFileNotFound), false, GitHostNotThereReason},
		{"deadline", fmt.Errorf("%s: %w", lol3RawWords, context.DeadlineExceeded), false, GitHostTimeoutReason},
		{"no route", errors.New("dial tcp 10.1.2.3:443: connect: connection refused"), false, GitHostUnreachableReason},
		{"bad certificate", errors.New("x509: certificate signed by unknown authority"), false, GitHostTLSReason},
		{"anything else", errors.New(lol3RawWords), false, ServerLogHasMoreReason},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := gitHostReason(c.err, c.merge); got != c.want {
				t.Fatalf("got %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestLOL3_GitErrorSentence_EveryStep(t *testing.T) {
	raw := lol3GitHostErr(http.StatusForbidden)
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"branch", &gitStepError{step: gitStepBranch, branch: "sharko/x-1", err: fmt.Errorf("creating branch %q: %w", "sharko/x-1", raw)},
			"Sharko could not create the branch sharko/x-1 in Git, so it opened no pull request. The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."},
		{"write", &gitStepError{step: gitStepWrite, branch: "sharko/x-1", err: raw},
			"Sharko could not write the changed files on the branch sharko/x-1 in Git, so it opened no pull request. The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."},
		{"delete", &gitStepError{step: gitStepDelete, branch: "sharko/x-1", path: "configuration/addons-clusters-values/prod-eu.yaml", err: raw},
			"Sharko could not delete configuration/addons-clusters-values/prod-eu.yaml on the branch sharko/x-1 in Git, so it opened no pull request. The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."},
		{"pull request", &gitStepError{step: gitStepPR, branch: "sharko/x-1", err: raw},
			"Sharko could not open the pull request from the branch sharko/x-1 in Git. The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."},
		{"read before rewrite, default branch", &gitReadError{path: "configuration/managed-clusters.yaml", err: lol3GitHostErr(http.StatusUnauthorized)},
			"Sharko could not read configuration/managed-clusters.yaml from the repository's default branch, so it stopped instead of rewriting that file from scratch and losing whatever is in it. The Git host did not accept Sharko's Git token. Check the Git token in Settings."},
		{"merge", fmt.Errorf("%w: %w", ErrAutoMergeFailed, lol3GitHostErr(http.StatusMethodNotAllowed)),
			"Sharko opened the pull request, but the Git host did not merge it. The Git host says the pull request cannot be merged yet, for example because a required check has not passed or a review is needed."},
		{"anything else", errors.New(lol3RawWords),
			"Sharko could not make the change in Git. The server log has more detail."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GitErrorSentence(c.err)
			if got != c.want {
				t.Fatalf("got %q\nwant %q", got, c.want)
			}
			lol3NoRawWords(t, got, "creating branch", "403")
		})
	}
	// A credentials-backend error keeps credsafe's own fixed sentence.
	cred := credsafe.Mark(errors.New(lol3RawWords))
	if got := GitErrorSentence(cred); got != credsafe.Sentence(cred) {
		t.Fatalf("credentials error: got %q, want credsafe's sentence %q", got, credsafe.Sentence(cred))
	}
}

func TestLOL3_ClusterCallError_ByKind(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"connect, no route", &remoteConnectError{err: errors.New("connecting to remote cluster: dial tcp 10.1.2.3:443: connect: connection refused")},
			"Sharko could not connect to the cluster with the credentials it has. Sharko could not reach the cluster."},
		{"connect, bad certificate", &remoteConnectError{err: errors.New("x509: certificate is valid for " + lol3RawAddress)},
			"Sharko could not connect to the cluster with the credentials it has. Sharko could not make a secure connection to the cluster."},
		{"two secrets not removed", errors.Join(
			&remoteSecretDeleteError{namespace: "datadog", name: "dd-keys", err: lol3K8sForbidden("dd-keys")},
			&remoteSecretDeleteError{namespace: "keda", name: "keda-auth", err: errors.New(lol3RawWords)}),
			"Sharko could not remove the addon secrets datadog/dd-keys, keda/keda-auth from the cluster. The cluster did not let Sharko's credentials do this."},
		{"anything else", errors.New(lol3RawWords),
			"Sharko could not finish the change on the cluster. The server log has more detail."},
		{"unverified destination", fmt.Errorf("%s: %w", lol3RawWords, remoteclient.ErrUnverifiedDestination),
			capitalizeFirst(remoteclient.ErrUnverifiedDestination.Error()) + "."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := clusterCallError(c.err)
			if got != c.want {
				t.Fatalf("got %q\nwant %q", got, c.want)
			}
			lol3NoRawWords(t, got, "dial tcp", "x509", "connecting to remote cluster", "forbidden")
		})
	}
	if got := clusterCredentialsError(errNoClusterCredentials); got != ClusterNoCredentialsError {
		t.Fatalf("no credentials: got %q", got)
	}
	if got := clusterCredentialsError(errors.New(lol3RawWords)); got != ClusterCredentialsFailedError {
		t.Fatalf("credentials lookup failed: got %q", got)
	}
}

func TestLOL3_ClusterListAndApplicationSetsClauses(t *testing.T) {
	read := &ClusterListError{Path: V4ManagedClustersPath, Branch: "main", Err: lol3GitHostErr(http.StatusNotFound)}
	if got, want := ClusterListErrorClause(read), "managed-clusters.yaml could not be read from the main branch. The Git host says the repository, branch or file is not there."; got != want {
		t.Fatalf("read: got %q\nwant %q", got, want)
	}
	parse := &ClusterListError{Path: V4ManagedClustersPath, Parse: true, Err: errors.New("yaml: line 3: " + lol3RawWords)}
	if got, want := ClusterListErrorClause(parse), "managed-clusters.yaml in Git is not a valid list of clusters."; got != want {
		t.Fatalf("parse: got %q\nwant %q", got, want)
	}
	if got := ClusterListErrorClause(fmt.Errorf("x: %w", credsafe.ErrNoActiveGitConnection)); got != credsafe.ErrNoActiveGitConnection.Error() {
		t.Fatalf("no Git connection: got %q", got)
	}
	if got := ClusterListErrorClause(errors.New(lol3RawWords)); got != ServerLogHasMoreReason {
		t.Fatalf("anything else: got %q", got)
	}

	appsets := []struct {
		err  error
		want string
	}{
		{lol3K8sForbidden("applicationsets"), ApplicationSetsNotAllowedClause},
		{apierrors.NewTimeoutError(lol3RawWords, 1), ApplicationSetsTimeoutClause},
		{apierrors.NewNotFound(schema.GroupResource{Resource: "applicationsets"}, lol3RawWords), ApplicationSetsNoTypeClause},
		{errors.New(lol3RawWords), ApplicationSetsFailedClause},
	}
	for _, c := range appsets {
		if got := ApplicationSetsErrorClause(c.err); got != c.want {
			t.Errorf("ApplicationSets %v: got %q, want %q", c.err, got, c.want)
		}
	}

	got := DropLabelsAppSetsUnreadableWarning(lol3K8sForbidden("applicationsets"))
	want := "Sharko could not read the ApplicationSets (Kubernetes did not let Sharko read them), so it cannot tell you whether anything still selects these labels. Check by hand before you go ahead."
	if got != want {
		t.Fatalf("drop-labels warning:\n got %q\nwant %q", got, want)
	}
	lol3NoRawWords(t, got, "forbidden")
}

func TestLOL3_FileAndConnectionSentences(t *testing.T) {
	if got, want := takeoverFilesError(&fileBuildError{path: V4ManagedClustersPath, cluster: "prod-eu", err: errors.New("yaml: " + lol3RawWords)}),
		"managed-clusters.yaml in Git is not valid, so Sharko could not add cluster prod-eu to it. Fix the file, then try again."; got != want {
		t.Fatalf("file not valid: got %q\nwant %q", got, want)
	}
	if got := takeoverFilesError(errors.New(lol3RawWords)); got != AdoptFilesFailedError {
		t.Fatalf("anything else: got %q", got)
	}
	if got := takeoverFilesError(&ownWordsError{msg: "Sharko's own sentence."}); got != "Sharko's own sentence." {
		t.Fatalf("own words: got %q", got)
	}

	// Sharko's own refusal to write over another tool's connection keeps
	// its words: they say what to do.
	foreign := &argosecrets.ForeignOwnerError{Cluster: "prod-eu", Owner: "other-tool"}
	if got := registerConnectionWriteError(fmt.Errorf("ensure: %w", foreign)); got != foreign.Error() {
		t.Fatalf("foreign owner: got %q", got)
	}
	if got := registerConnectionWriteError(lol3K8sForbidden("prod-eu")); got != ConnectionWriteNotAllowedError {
		t.Fatalf("forbidden write: got %q", got)
	}

	if got := keepMarkError(&connectionReadFailed{err: lol3K8sForbidden("prod-eu")}); got != ConnectionReadNotAllowedError {
		t.Fatalf("keep mark, read refused: got %q", got)
	}
	if got := keepMarkError(lol3K8sForbidden("prod-eu")); got != ConnectionWriteNotAllowedError {
		t.Fatalf("keep mark, write refused: got %q", got)
	}
	if got := adoptCheckError(&connectionReadFailed{err: apierrors.NewTimeoutError(lol3RawWords, 1)}); got != ConnectionReadTimeoutError {
		t.Fatalf("adopt check, read timed out: got %q", got)
	}
}

// ── un-adopt ───────────────────────────────────────────────────────────

func TestLOL3_Unadopt_GitWriteRefused_SaysStepAndKind(t *testing.T) {
	git, mgr := unadoptRoundSFixture()
	git.createErr = lol3GitHostErr(http.StatusForbidden)
	orch := New(nil, nil, newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(mgr, "")

	res, err := orch.UnadoptCluster(context.Background(), "cluster-a", UnadoptClusterRequest{Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "failed" || res.Message != UnadoptGitFailedMessage {
		t.Fatalf("status %q message %q", res.Status, res.Message)
	}
	branch := lol3OnlyBranch(t, git)
	want := "Sharko could not write the changed files on the branch " + branch +
		" in Git, so it opened no pull request. The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."
	if res.Error != want {
		t.Fatalf("error:\n got %q\nwant %q", res.Error, want)
	}
	lol3NoRawWords(t, res.Error, "writing files on branch", "403")
}

// The pull request opened, but the Git host would not merge it: the error
// says why in Sharko's words, not the Git host's.
func TestLOL3_Unadopt_MergeRefused_SaysWhy(t *testing.T) {
	git, mgr := unadoptRoundSFixture()
	git.mergeErr = lol3GitHostErr(http.StatusMethodNotAllowed)
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(mgr, "")

	res, err := orch.UnadoptCluster(context.Background(), "cluster-a", UnadoptClusterRequest{Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "partial" || res.Git == nil {
		t.Fatalf("status %q git %+v", res.Status, res.Git)
	}
	want := "Sharko opened the pull request, but the Git host did not merge it. The Git host says the pull request cannot be merged yet, for example because a required check has not passed or a review is needed."
	if res.Error != want {
		t.Fatalf("error:\n got %q\nwant %q", res.Error, want)
	}
	lol3NoRawWords(t, res.Error, "PR created but merge failed:", "405")
}

// The pull request opened but Sharko could not record it: the error is
// Sharko's own sentence for that step, never the tracker's error text.
func TestLOL3_Unadopt_NotRecorded_NoTrackerWords(t *testing.T) {
	git, mgr := unadoptRoundSFixture()
	orch := New(nil, nil, newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(mgr, "")
	orch.SetPRTracker(prTrackerFunc(func(context.Context, TrackedPR) error { return errors.New(lol3RawWords) }))

	res, err := orch.UnadoptCluster(context.Background(), "cluster-a", UnadoptClusterRequest{Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "partial" || res.Git == nil {
		t.Fatalf("status %q git %+v", res.Status, res.Git)
	}
	if res.Error != "the pull request could not be recorded in the PR tracker" {
		t.Fatalf("error %q", res.Error)
	}
	if res.Message != PRNotRecordedMessage("un-adopt", res.Git.PRUrl) {
		t.Fatalf("message %q", res.Message)
	}
	lol3NoRawWords(t, res.Error+" "+res.Message)
}

func TestLOL3_Unadopt_KeepMarkReadRefused(t *testing.T) {
	git, mgr := unadoptRoundSFixture()
	orch := New(nil, nil, newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(mgr, "")
	mgr.secretDetailErr = lol3K8sForbidden("cluster-a")

	res, err := orch.UnadoptCluster(context.Background(), "cluster-a", UnadoptClusterRequest{Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "failed" || res.Message != UnadoptKeepMarkFailedMessage("cluster-a") {
		t.Fatalf("status %q message %q", res.Status, res.Message)
	}
	if res.Error != "Kubernetes did not let Sharko read the cluster's ArgoCD connection. Check that Sharko is allowed to read Secrets in the ArgoCD namespace." {
		t.Fatalf("error %q", res.Error)
	}
	lol3NoRawWords(t, res.Error, "reading the ArgoCD connection of cluster", "forbidden")
	if len(git.prs) != 0 {
		t.Fatalf("a pull request was opened: %d", len(git.prs))
	}
}

// ── remove ─────────────────────────────────────────────────────────────

func TestLOL3_Remove_PROpenTokenRejected_SaysStepAndKind(t *testing.T) {
	git := removeFixture("prod-eu", "")
	git.prErr = lol3GitHostErr(http.StatusUnauthorized)
	orch := New(nil, nil, newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)

	res, err := orch.RemoveCluster(context.Background(), RemoveClusterRequest{Name: "prod-eu", Cleanup: "git", Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "failed" || res.FailedStep != "git_commit" {
		t.Fatalf("status %q step %q", res.Status, res.FailedStep)
	}
	branch := lol3OnlyBranch(t, git)
	want := "Sharko could not open the pull request from the branch " + branch +
		" in Git. The Git host did not accept Sharko's Git token. Check the Git token in Settings."
	if res.Error != want {
		t.Fatalf("error:\n got %q\nwant %q", res.Error, want)
	}
	lol3NoRawWords(t, res.Error, "creating pull request", "401")
}

func TestLOL3_Remove_KeepMarkWriteRefused(t *testing.T) {
	git := removeFixture("keep-me", "")
	mgr := newMockArgoSecretManagerR()
	mgr.owned("keep-me")
	mgr.setErrFor[AnnotationRemoveKeepPendingPR] = lol3K8sForbidden("keep-me")
	orch := New(nil, nil, newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(mgr, "")

	res, err := orch.RemoveCluster(context.Background(), RemoveClusterRequest{Name: "keep-me", Cleanup: "none", Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "failed" || res.FailedStep != "protect_kept_connection" {
		t.Fatalf("status %q step %q", res.Status, res.FailedStep)
	}
	if res.Error != "Kubernetes did not let Sharko change the cluster's ArgoCD connection. Check that Sharko is allowed to update Secrets in the ArgoCD namespace." {
		t.Fatalf("error %q", res.Error)
	}
	lol3NoRawWords(t, res.Error, "forbidden")
}

func TestLOL3_FinishRemove_AddonSecretRefused_NamesTheSecret(t *testing.T) {
	remote := k8sfake.NewSimpleClientset()
	remote.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, lol3K8sForbidden("dd-keys")
	})
	mgr := newMockArgoSecretManagerR()
	mgr.owned("going")
	creds := &mockCredProvider{creds: map[string]*providers.Kubeconfig{"going": {Raw: []byte("kubeconfig")}}}
	orch := New(nil, creds, newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	orch.SetSecretManagement(map[string]AddonSecretDefinition{"dd": {AddonName: "datadog", SecretName: "dd-keys", Namespace: "datadog"}}, nil,
		func([]byte) (kubernetes.Interface, error) { return remote, nil })
	orch.SetArgoSecretManager(mgr, "")

	fin := orch.FinishRemoveAfterMerge(context.Background(), "going", ClusterFollowUp{Cleanup: "all", PRID: 4})
	if fin.Status != "partial" || fin.FailedStep != "delete_remote_secrets" {
		t.Fatalf("status %q step %q", fin.Status, fin.FailedStep)
	}
	if fin.Error != "Sharko could not remove the addon secrets datadog/dd-keys from the cluster. The cluster did not let Sharko's credentials do this." {
		t.Fatalf("error %q", fin.Error)
	}
	lol3NoRawWords(t, fin.Error, "deleting secret", "checking secret", "forbidden")
}

func TestLOL3_FinishRemove_NoCredentials(t *testing.T) {
	mgr := newMockArgoSecretManagerR()
	mgr.owned("going")
	creds := &mockCredProvider{creds: map[string]*providers.Kubeconfig{}}
	orch := New(nil, creds, newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	orch.SetSecretManagement(map[string]AddonSecretDefinition{"dd": {AddonName: "datadog", SecretName: "dd-keys", Namespace: "datadog"}}, nil, roundSFakeClientFn)
	orch.SetArgoSecretManager(mgr, "")

	fin := orch.FinishRemoveAfterMerge(context.Background(), "going", ClusterFollowUp{Cleanup: "all", PRID: 4})
	if fin.Status != "partial" || fin.FailedStep != "delete_remote_secrets" {
		t.Fatalf("status %q step %q", fin.Status, fin.FailedStep)
	}
	if fin.Error != "Sharko could not get the cluster's credentials, so it could not reach it. The server log has more detail." {
		t.Fatalf("error %q", fin.Error)
	}
	lol3NoRawWords(t, fin.Error, `cluster "going" not found`)
}

// ── register (cluster.go) ──────────────────────────────────────────────

func TestLOL3_Register_ConnectFailed_SaysKindNotDialWords(t *testing.T) {
	git := newMockGitProvider()
	o := New(nil, defaultCredsWithRaw(), newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)
	o.SetSecretManagement(defaultSecretDefs(), defaultSecretFetcher(), failingClientFactory())

	res := registerProdEU(t, o)
	if res.FailedStep != "create_secrets" {
		t.Fatalf("step %q", res.FailedStep)
	}
	if res.Error != "Sharko could not connect to the cluster with the credentials it has. Sharko could not reach the cluster." {
		t.Fatalf("error %q", res.Error)
	}
	lol3NoRawWords(t, res.Error, "dial tcp", "connection refused", "connecting to remote cluster")
}

func TestLOL3_Register_GitWriteTokenRejected(t *testing.T) {
	git := newMockGitProvider()
	git.createErr = lol3GitHostErr(http.StatusUnauthorized)
	o := New(nil, defaultCreds(), newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)

	res := registerProdEU(t, o)
	if res.FailedStep != "git_commit" {
		t.Fatalf("step %q", res.FailedStep)
	}
	branch := lol3OnlyBranch(t, git)
	want := "Sharko could not write the changed files on the branch " + branch +
		" in Git, so it opened no pull request. The Git host did not accept Sharko's Git token. Check the Git token in Settings."
	if res.Error != want {
		t.Fatalf("error:\n got %q\nwant %q", res.Error, want)
	}
	lol3NoRawWords(t, res.Error, "writing files on branch", "401")
}

// ── add-ons (addon_ops.go) ─────────────────────────────────────────────

func lol3EnableFixture(clusters string) *mockGitProvider {
	git := newMockGitProvider()
	git.files["configuration/managed-clusters.yaml"] = []byte(clusters)
	git.files["configuration/addons-clusters-values/prod-eu.yaml"] = []byte("# Cluster values for prod-eu\nclusterGlobalValues:\n")
	return git
}

func TestLOL3_EnableAddon_ClusterFileNotValid_NoParserWords(t *testing.T) {
	git := lol3EnableFixture("clusters:\n  - name: prod-eu\n    labels: [" + lol3RawWords + "\n")
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)

	res, err := orch.EnableAddon(context.Background(), EnableAddonRequest{Cluster: "prod-eu", Addon: "cert-manager", Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.FailedStep != "update_addon_label" {
		t.Fatalf("step %q", res.FailedStep)
	}
	if res.Error != "managed-clusters.yaml in Git is not valid, so Sharko could not change the addon label in it. Fix the file, then try again." {
		t.Fatalf("error %q", res.Error)
	}
	lol3NoRawWords(t, res.Error, "yaml:", "setClusterAddonLabel")
}

func TestLOL3_EnableAddon_ClusterNotInFile_KeepsSharkosSentence(t *testing.T) {
	git := lol3EnableFixture("clusters:\n  - name: some-other-cluster\n    labels: {}\n")
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)

	res, err := orch.EnableAddon(context.Background(), EnableAddonRequest{Cluster: "prod-eu", Addon: "cert-manager", Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Error != `cluster "prod-eu" not found in managed-clusters.yaml` {
		t.Fatalf("error %q", res.Error)
	}
}

func TestLOL3_EnableAddon_MergeRefused_SaysWhy(t *testing.T) {
	git := lol3EnableFixture("clusters:\n  - name: prod-eu\n    labels: {}\n")
	git.mergeErr = lol3GitHostErr(http.StatusMethodNotAllowed)
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)

	res, err := orch.EnableAddon(context.Background(), EnableAddonRequest{Cluster: "prod-eu", Addon: "cert-manager", Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "partial" || res.FailedStep != "pr_merge" {
		t.Fatalf("status %q step %q", res.Status, res.FailedStep)
	}
	if res.Error != "Sharko opened the pull request, but the Git host did not merge it. The Git host says the pull request cannot be merged yet, for example because a required check has not passed or a review is needed." {
		t.Fatalf("error %q", res.Error)
	}
	lol3NoRawWords(t, res.Error, "PR created but merge failed:", "405")
}

// ── adopt (adopt.go, adopt_v4.go) ──────────────────────────────────────

func TestLOL3_AdoptV3_PROpenNotAllowed(t *testing.T) {
	argocd := newMockArgocd()
	argocd.existingClusters = []models.ArgocdCluster{{Name: "cluster-a", Server: "https://a.example.com"}}
	git := newMockGitProvider()
	git.files["configuration/managed-clusters.yaml"] = []byte("clusters:\n")
	git.prErr = lol3GitHostErr(http.StatusForbidden)
	orch := New(nil, nil, argocd, git, autoMergeGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(newMockArgoSecretManager(), "")

	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{Clusters: []string{"cluster-a"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Results) != 1 {
		t.Fatalf("results %d", len(result.Results))
	}
	cr := result.Results[0]
	branch := lol3OnlyBranch(t, git)
	want := "Sharko could not open the pull request from the branch " + branch +
		" in Git. The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."
	if cr.Status != "failed" || cr.Error != want {
		t.Fatalf("status %q error:\n got %q\nwant %q", cr.Status, cr.Error, want)
	}
	lol3NoRawWords(t, cr.Error, "creating pull request", "403")
}

func TestLOL3_AdoptV3_ConnectFailed_NoClientWords(t *testing.T) {
	argocd := newMockArgocd()
	argocd.existingClusters = []models.ArgocdCluster{{Name: "cluster-a", Server: "https://a.example.com"}}
	git := newMockGitProvider()
	git.files["configuration/managed-clusters.yaml"] = []byte("clusters:\n")
	creds := &mockCredProvider{creds: map[string]*providers.Kubeconfig{"cluster-a": {Raw: []byte("kubeconfig")}}}
	orch := New(nil, creds, argocd, git, autoMergeGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(newMockArgoSecretManager(), "")
	orch.SetSecretManagement(defaultSecretDefs(), defaultSecretFetcher(), func([]byte) (kubernetes.Interface, error) {
		return nil, errors.New("x509: certificate is valid for " + lol3RawAddress)
	})

	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{Clusters: []string{"cluster-a"}})
	if err != nil {
		t.Fatal(err)
	}
	cr := result.Results[0]
	want := "Sharko could not connect to the cluster with the credentials it has. Sharko could not make a secure connection to the cluster."
	if cr.Status != "failed" || cr.Error != want {
		t.Fatalf("status %q error:\n got %q\nwant %q", cr.Status, cr.Error, want)
	}
	lol3NoRawWords(t, cr.Error, "building remote client", "x509")
}

func TestLOL3_AdoptV4_ConnectionReadRefused_IsTheBlocker(t *testing.T) {
	git := adoptV4Git()
	argocd := newMockArgocd()
	argocd.existingClusters = []models.ArgocdCluster{{Name: "prod-eu", Server: "https://prod-eu.example.com"}}
	asm := newMockArgoSecretManager()
	asm.secretDetailErr = lol3K8sForbidden("prod-eu")
	orch := New(nil, nil, argocd, git, autoMergeGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(asm, "")
	orch.SetApplicationSetManager(newFakeAppSetManager())

	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{Clusters: []string{"prod-eu"}})
	if err != nil {
		t.Fatal(err)
	}
	cr := result.Results[0]
	want := "Kubernetes did not let Sharko read the cluster's ArgoCD connection. Check that Sharko is allowed to read Secrets in the ArgoCD namespace."
	if cr.Status != "failed" || cr.Error != want {
		t.Fatalf("status %q error:\n got %q\nwant %q", cr.Status, cr.Error, want)
	}
	if len(cr.Blockers) != 1 || cr.Blockers[0].Message != want {
		t.Fatalf("blockers %+v", cr.Blockers)
	}
	lol3NoRawWords(t, cr.Error, "forbidden")
}

func TestLOL3_AdoptV4_CheckSaysKindForAppSetsAndClusterList(t *testing.T) {
	git := adoptV4Git()
	git.files[V4ManagedClustersPath] = []byte("clusters: [" + lol3RawWords + "\n")
	asm := newMockArgoSecretManager()
	asm.secretDetails = map[string]ClusterSecretDetail{"prod-eu": {Found: true, Server: "https://prod-eu.example.com"}}
	appSets := newFakeAppSetManager()
	appSets.listErr = lol3K8sForbidden("applicationsets")
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(asm, "")
	orch.SetApplicationSetManager(appSets)

	in, err := orch.gatherAdoptPreflightInputs(context.Background(), "prod-eu", "https://prod-eu.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if in.ApplicationSetsError != "Kubernetes did not let Sharko read them" {
		t.Fatalf("ApplicationSets clause %q", in.ApplicationSetsError)
	}
	if in.RegisteredClustersError != "managed-clusters.yaml in Git is not a valid list of clusters." {
		t.Fatalf("cluster list clause %q", in.RegisteredClustersError)
	}
	lol3NoRawWords(t, in.ApplicationSetsError, "forbidden")
	lol3NoRawWords(t, in.RegisteredClustersError, "could not make sense of", "yaml:")
}

// lol3WriteRefused is the whole answer when the Git host will not take the
// changed files: the step, the branch and the kind of failure.
func lol3WriteRefused(branch string) string {
	return "Sharko could not write the changed files on the branch " + branch +
		" in Git, so it opened no pull request. The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."
}

// lol3PROpenRefused is the whole answer when the Git host will not open the
// pull request.
func lol3PROpenRefused(branch string) string {
	return "Sharko could not open the pull request from the branch " + branch +
		" in Git. The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."
}

// lol3MergeRefused is the whole answer when the pull request opened but the
// Git host would not merge it.
const lol3MergeRefused = "Sharko opened the pull request, but the Git host did not merge it. The Git host says the pull request cannot be merged yet, for example because a required check has not passed or a review is needed."

func TestLOL3_EnableAddon_GitWriteRefused_SaysStepAndKind(t *testing.T) {
	git := lol3EnableFixture("clusters:\n  - name: prod-eu\n    labels: {}\n")
	git.createErr = lol3GitHostErr(http.StatusForbidden)
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)

	res, err := orch.EnableAddon(context.Background(), EnableAddonRequest{Cluster: "prod-eu", Addon: "cert-manager", Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "failed" || res.FailedStep != "git_commit" {
		t.Fatalf("status %q step %q", res.Status, res.FailedStep)
	}
	if want := lol3WriteRefused(lol3OnlyBranch(t, git)); res.Error != want {
		t.Fatalf("error:\n got %q\nwant %q", res.Error, want)
	}
	lol3NoRawWords(t, res.Error, "writing files on branch", "403")
}

func TestLOL3_DisableAddon_ClusterFileNotValid_NoParserWords(t *testing.T) {
	git := lol3EnableFixture("clusters:\n  - name: prod-eu\n    labels: [" + lol3RawWords + "\n")
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)

	res, err := orch.DisableAddon(context.Background(), DisableAddonRequest{Cluster: "prod-eu", Addon: "cert-manager", Cleanup: "labels", Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "failed" || res.FailedStep != "update_addon_label" {
		t.Fatalf("status %q step %q", res.Status, res.FailedStep)
	}
	if res.Error != "managed-clusters.yaml in Git is not valid, so Sharko could not change the addon label in it. Fix the file, then try again." {
		t.Fatalf("error %q", res.Error)
	}
	lol3NoRawWords(t, res.Error, "yaml:", "DisableAddonLabel")
}

func TestLOL3_DisableAddon_GitWriteRefused_SaysStepAndKind(t *testing.T) {
	git := lol3EnableFixture("clusters:\n  - name: prod-eu\n    labels:\n      cert-manager: enabled\n")
	git.createErr = lol3GitHostErr(http.StatusForbidden)
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)

	res, err := orch.DisableAddon(context.Background(), DisableAddonRequest{Cluster: "prod-eu", Addon: "cert-manager", Cleanup: "labels", Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "failed" || res.FailedStep != "git_commit" {
		t.Fatalf("status %q step %q", res.Status, res.FailedStep)
	}
	if want := lol3WriteRefused(lol3OnlyBranch(t, git)); res.Error != want {
		t.Fatalf("error:\n got %q\nwant %q", res.Error, want)
	}
	lol3NoRawWords(t, res.Error, "writing files on branch", "403")
}

func TestLOL3_DisableAddon_MergeRefused_SaysWhy(t *testing.T) {
	git := lol3EnableFixture("clusters:\n  - name: prod-eu\n    labels:\n      cert-manager: enabled\n")
	git.mergeErr = lol3GitHostErr(http.StatusMethodNotAllowed)
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)

	res, err := orch.DisableAddon(context.Background(), DisableAddonRequest{Cluster: "prod-eu", Addon: "cert-manager", Cleanup: "labels", Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "partial" || res.FailedStep != "pr_merge" {
		t.Fatalf("status %q step %q", res.Status, res.FailedStep)
	}
	if res.Error != lol3MergeRefused {
		t.Fatalf("error %q", res.Error)
	}
	lol3NoRawWords(t, res.Error, "PR created but merge failed:", "405")
}

// lol3AdoptV4Setup is adoptMergedSetup with the repo handed in, so a test
// can make one Git call fail.
func lol3AdoptV4Setup(git gitprovider.GitProvider) *Orchestrator {
	argocd := newMockArgocd()
	argocd.existingClusters = []models.ArgocdCluster{{Name: "prod-eu", Server: "https://prod-eu.example.com"}}
	asm := newMockArgoSecretManager()
	asm.secretDetails = map[string]ClusterSecretDetail{"prod-eu": {Found: true, Server: "https://prod-eu.example.com"}}
	orch := New(nil, nil, argocd, git, autoMergeGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(asm, "")
	orch.SetApplicationSetManager(newFakeAppSetManager())
	return orch
}

// Sharko could not read the cluster's add-on file before rewriting it: the
// error names the file, says why it stopped and gives the kind of failure.
func TestLOL3_AdoptV4_FileReadRefused_SaysWhichFile(t *testing.T) {
	git := &failReadGit{mockGitProvider: adoptV4Git(), path: "cluster-addons/prod-eu.yaml", err: lol3GitHostErr(http.StatusForbidden)}
	cr := adoptOne(t, lol3AdoptV4Setup(git))
	want := "Sharko could not read cluster-addons/prod-eu.yaml from the main branch, so it stopped instead of rewriting that file from scratch and losing whatever is in it. The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."
	if cr.Status != "failed" || cr.Error != want {
		t.Fatalf("status %q error:\n got %q\nwant %q", cr.Status, cr.Error, want)
	}
	lol3NoRawWords(t, cr.Error, "403", "reading ")
}

func TestLOL3_AdoptV4_MergeRefused_SaysWhy(t *testing.T) {
	git := adoptV4Git()
	git.mergeErr = lol3GitHostErr(http.StatusMethodNotAllowed)
	cr := adoptOne(t, lol3AdoptV4Setup(git))
	if cr.Status != "partial" || cr.Error != lol3MergeRefused {
		t.Fatalf("status %q error %q", cr.Status, cr.Error)
	}
	lol3NoRawWords(t, cr.Error, "PR created but merge failed:", "405")
}

func TestLOL3_AdoptV4_GitWriteRefused_SaysStepAndKind(t *testing.T) {
	git := adoptV4Git()
	git.createErr = lol3GitHostErr(http.StatusForbidden)
	cr := adoptOne(t, lol3AdoptV4Setup(git))
	if want := lol3WriteRefused(lol3OnlyBranch(t, git)); cr.Status != "failed" || cr.Error != want {
		t.Fatalf("status %q error:\n got %q\nwant %q", cr.Status, cr.Error, want)
	}
	lol3NoRawWords(t, cr.Error, "writing files on branch", "403")
}

func TestLOL3_AdoptV3_MergeRefused_SaysWhy(t *testing.T) {
	argocd := newMockArgocd()
	argocd.existingClusters = []models.ArgocdCluster{{Name: "cluster-a", Server: "https://a.example.com"}}
	git := newMockGitProvider()
	git.files["configuration/managed-clusters.yaml"] = []byte("clusters:\n")
	git.mergeErr = lol3GitHostErr(http.StatusMethodNotAllowed)
	orch := New(nil, nil, argocd, git, autoMergeGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(newMockArgoSecretManager(), "")

	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{Clusters: []string{"cluster-a"}})
	if err != nil {
		t.Fatal(err)
	}
	cr := result.Results[0]
	if cr.Status != "partial" || cr.Error != lol3MergeRefused {
		t.Fatalf("status %q error %q", cr.Status, cr.Error)
	}
	lol3NoRawWords(t, cr.Error, "PR created but merge failed:", "405")
}

// ── cluster add-on changes (cluster_addons_v4.go, cluster.go) ──────────

func TestLOL3_UpdateAddonsV4_MergeRefused_SaysWhy(t *testing.T) {
	git := updateAddonsV4Fixture(t)
	git.mergeErr = lol3GitHostErr(http.StatusMethodNotAllowed)
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)

	res, err := orch.UpdateClusterAddons(context.Background(), "prod-eu", "https://prod-eu.example.com", "",
		map[string]bool{"cert-manager": true}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "partial" || res.FailedStep != "pr_merge" || res.Error != lol3MergeRefused {
		t.Fatalf("status %q step %q error %q", res.Status, res.FailedStep, res.Error)
	}
	lol3NoRawWords(t, res.Error, "PR created but merge failed:", "405")
}

func TestLOL3_UpdateAddonsV4_GitWriteRefused_SaysStepAndKind(t *testing.T) {
	git := updateAddonsV4Fixture(t)
	git.createErr = lol3GitHostErr(http.StatusForbidden)
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)

	res, err := orch.UpdateClusterAddons(context.Background(), "prod-eu", "https://prod-eu.example.com", "",
		map[string]bool{"cert-manager": true}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "partial" || res.FailedStep != "git_commit" {
		t.Fatalf("status %q step %q", res.Status, res.FailedStep)
	}
	if want := lol3WriteRefused(lol3OnlyBranch(t, git)); res.Error != want {
		t.Fatalf("error:\n got %q\nwant %q", res.Error, want)
	}
	lol3NoRawWords(t, res.Error, "writing files on branch", "403")
}

// lol3UpdateV3 runs a v3 UpdateClusterAddons that turns cert-manager on.
func lol3UpdateV3(t *testing.T, git *mockGitProvider, argocd *mockArgocd) *RegisterClusterResult {
	t.Helper()
	orch := New(nil, nil, argocd, git, autoMergeGitOps(), defaultPaths(), nil)
	res, err := orch.UpdateClusterAddons(context.Background(), "prod-eu", "https://k8s.example.com:6443", "",
		map[string]bool{"cert-manager": true}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestLOL3_UpdateAddonsV3_ClusterFileNotValid_NoParserWords(t *testing.T) {
	git := lol3EnableFixture("clusters:\n  - name: prod-eu\n    labels: [" + lol3RawWords + "\n")
	res := lol3UpdateV3(t, git, newMockArgocd())
	if res.Status != "failed" || res.FailedStep != "update_addon_label" || res.Error != ClusterListNotValidForLabelError {
		t.Fatalf("status %q step %q error %q", res.Status, res.FailedStep, res.Error)
	}
	if ClusterListNotValidForLabelError != "managed-clusters.yaml in Git is not valid, so Sharko could not change the addon label in it. Fix the file, then try again." {
		t.Fatalf("sentence %q", ClusterListNotValidForLabelError)
	}
	lol3NoRawWords(t, res.Error, "yaml:", "EnableAddonLabel")
}

func TestLOL3_UpdateAddonsV3_MergeRefused_SaysWhy(t *testing.T) {
	git := lol3EnableFixture("clusters:\n  - name: prod-eu\n    labels: {}\n")
	git.mergeErr = lol3GitHostErr(http.StatusMethodNotAllowed)
	res := lol3UpdateV3(t, git, newMockArgocd())
	if res.Status != "partial" || res.FailedStep != "pr_merge" || res.Error != lol3MergeRefused {
		t.Fatalf("status %q step %q error %q", res.Status, res.FailedStep, res.Error)
	}
	lol3NoRawWords(t, res.Error, "PR created but merge failed:", "405")
}

func TestLOL3_UpdateAddonsV3_GitWriteRefused_SaysStepAndKind(t *testing.T) {
	git := lol3EnableFixture("clusters:\n  - name: prod-eu\n    labels: {}\n")
	git.createErr = lol3GitHostErr(http.StatusForbidden)
	res := lol3UpdateV3(t, git, newMockArgocd())
	if res.Status != "partial" || res.FailedStep != "git_commit" {
		t.Fatalf("status %q step %q", res.Status, res.FailedStep)
	}
	if want := lol3WriteRefused(lol3OnlyBranch(t, git)); res.Error != want {
		t.Fatalf("error:\n got %q\nwant %q", res.Error, want)
	}
	lol3NoRawWords(t, res.Error, "writing files on branch", "403")
}

// ArgoCD gave no answer for the label change: the error says Sharko does
// not know whether anything was applied, not what the client said.
func TestLOL3_UpdateAddonsV3_ArgoCDLabelsNoAnswer(t *testing.T) {
	git := lol3EnableFixture("clusters:\n  - name: prod-eu\n    labels: {}\n")
	argocd := newMockArgocd()
	argocd.updateLabelsErr = errors.New("Put \"https://" + lol3RawAddress + "/api/v1/clusters\": dial tcp: " + lol3RawWords)
	res := lol3UpdateV3(t, git, argocd)
	want := "Sharko could not get an answer from ArgoCD for this change, so it does not know whether anything was applied. Check the ArgoCD server address and token in Settings, then try again."
	if res.Status != "partial" || res.FailedStep != "update_argocd_labels" || res.Error != want {
		t.Fatalf("status %q step %q error:\n got %q\nwant %q", res.Status, res.FailedStep, res.Error, want)
	}
	lol3NoRawWords(t, res.Error, "dial tcp", "Put ")
}

// ── register and deregister (cluster.go) ───────────────────────────────

func TestLOL3_Register_MergeRefused_SaysWhy(t *testing.T) {
	git := newMockGitProvider()
	git.mergeErr = lol3GitHostErr(http.StatusMethodNotAllowed)
	o := New(nil, defaultCreds(), newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)

	res := registerProdEU(t, o)
	if res.Status != "partial" || res.FailedStep != "pr_merge" || res.Error != lol3MergeRefused {
		t.Fatalf("status %q step %q error %q", res.Status, res.FailedStep, res.Error)
	}
	lol3NoRawWords(t, res.Error, "PR created but merge failed:", "405")
}

func lol3Deregister(t *testing.T, git *mockGitProvider) *RegisterClusterResult {
	t.Helper()
	orch := New(nil, defaultCreds(), newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)
	orch.drainSleep = 0
	res, err := orch.DeregisterCluster(context.Background(), "prod-eu", "https://k8s.example.com:6443")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestLOL3_Deregister_MergeRefused_SaysWhy(t *testing.T) {
	git := newMockGitProvider()
	git.mergeErr = lol3GitHostErr(http.StatusMethodNotAllowed)
	res := lol3Deregister(t, git)
	if res.Status != "partial" || res.FailedStep != "pr_merge" || res.Error != lol3MergeRefused {
		t.Fatalf("status %q step %q error %q", res.Status, res.FailedStep, res.Error)
	}
	lol3NoRawWords(t, res.Error, "PR created but merge failed:", "405")
}

func TestLOL3_Deregister_PROpenRefused_SaysStepAndKind(t *testing.T) {
	git := newMockGitProvider()
	git.prErr = lol3GitHostErr(http.StatusForbidden)
	res := lol3Deregister(t, git)
	if res.Status != "partial" || res.FailedStep != "git_commit" {
		t.Fatalf("status %q step %q", res.Status, res.FailedStep)
	}
	if want := lol3PROpenRefused(lol3OnlyBranch(t, git)); res.Error != want {
		t.Fatalf("error:\n got %q\nwant %q", res.Error, want)
	}
	lol3NoRawWords(t, res.Error, "creating pull request", "403")
}

// ── remove (remove.go), the paths the first tests did not reach ────────

func TestLOL3_Remove_MergeRefused_SaysWhy(t *testing.T) {
	git := removeFixture("prod-eu", "")
	git.mergeErr = lol3GitHostErr(http.StatusMethodNotAllowed)
	orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)

	res, err := orch.RemoveCluster(context.Background(), RemoveClusterRequest{Name: "prod-eu", Cleanup: "git", Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "partial" || res.FailedStep != "pr_merge" || res.Error != lol3MergeRefused {
		t.Fatalf("status %q step %q error %q", res.Status, res.FailedStep, res.Error)
	}
	lol3NoRawWords(t, res.Error, "PR created but merge failed:", "405")
}

func TestLOL3_Remove_NotRecorded_NoTrackerWords(t *testing.T) {
	git := removeFixture("prod-eu", "")
	orch := New(nil, nil, newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)
	orch.SetPRTracker(prTrackerFunc(func(context.Context, TrackedPR) error { return errors.New(lol3RawWords) }))

	res, err := orch.RemoveCluster(context.Background(), RemoveClusterRequest{Name: "prod-eu", Cleanup: "git", Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "partial" || res.FailedStep != "track_pr" || res.Git == nil {
		t.Fatalf("status %q step %q git %v", res.Status, res.FailedStep, res.Git)
	}
	if res.Error != "the pull request could not be recorded in the PR tracker" {
		t.Fatalf("error %q", res.Error)
	}
	if res.Message != PRNotRecordedMessage("removal", res.Git.PRUrl) {
		t.Fatalf("message %q", res.Message)
	}
	lol3NoRawWords(t, res.Error)
}

// lol3FinishGoing runs the after-merge step of a removal of cluster "going".
func lol3FinishGoing(t *testing.T, argocd *mockArgocd, mgr ArgoSecretManager, fu ClusterFollowUp) *RemoveClusterResult {
	t.Helper()
	orch := New(nil, nil, argocd, newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(mgr, "")
	return orch.FinishRemoveAfterMerge(context.Background(), "going", fu)
}

const lol3ConnReadRefused = "Kubernetes did not let Sharko read the cluster's ArgoCD connection. Check that Sharko is allowed to read Secrets in the ArgoCD namespace."
const lol3ConnWriteRefused = "Kubernetes did not let Sharko change the cluster's ArgoCD connection. Check that Sharko is allowed to update Secrets in the ArgoCD namespace."

func TestLOL3_FinishRemove_HandBackRefused_SaysKind(t *testing.T) {
	mgr := newMockArgoSecretManagerR()
	mgr.owned("going")
	mgr.releaseErr = lol3K8sForbidden("going")
	fin := lol3FinishGoing(t, newMockArgocd(), mgr, ClusterFollowUp{Cleanup: "git", KeepConnection: true, PRID: 4})
	if fin.Status != "partial" || fin.FailedStep != "strip_sharko_ownership_label" || fin.Error != lol3ConnWriteRefused {
		t.Fatalf("status %q step %q error %q", fin.Status, fin.FailedStep, fin.Error)
	}
	lol3NoRawWords(t, fin.Error, "forbidden")
}

func TestLOL3_FinishRemove_ConnectionReadRefused_SaysKind(t *testing.T) {
	mgr := newMockArgoSecretManagerR()
	mgr.owned("going")
	mgr.secretDetailErr = lol3K8sForbidden("going")
	fin := lol3FinishGoing(t, newMockArgocd(), mgr, ClusterFollowUp{Cleanup: "all", PRID: 4})
	if fin.Status != "partial" || fin.FailedStep != "delete_argocd_cluster" || fin.Error != lol3ConnReadRefused {
		t.Fatalf("status %q step %q error %q", fin.Status, fin.FailedStep, fin.Error)
	}
	lol3NoRawWords(t, fin.Error, "forbidden")
}

func TestLOL3_FinishRemove_WaitingMarksReadRefused_SaysKind(t *testing.T) {
	mgr := newMockArgoSecretManagerR()
	mgr.owned("going")
	mgr.annotationErr = lol3K8sForbidden("going")
	fin := lol3FinishGoing(t, newMockArgocd(), mgr, ClusterFollowUp{Cleanup: "all", PRID: 4})
	if fin.Status != "partial" || fin.FailedStep != "delete_argocd_cluster" || fin.Error != lol3ConnReadRefused {
		t.Fatalf("status %q step %q error %q", fin.Status, fin.FailedStep, fin.Error)
	}
	lol3NoRawWords(t, fin.Error, "forbidden")
}

// lol3SecretDeleteFails is the remove mock whose Secret delete fails.
type lol3SecretDeleteFails struct {
	*mockArgoSecretManagerR
	err error
}

func (m *lol3SecretDeleteFails) DeleteClusterSecret(context.Context, string) error { return m.err }

func TestLOL3_FinishRemove_ConnectionDeleteRefused_SaysKind(t *testing.T) {
	mgr := newMockArgoSecretManagerR()
	mgr.owned("going")
	fin := lol3FinishGoing(t, newMockArgocd(), &lol3SecretDeleteFails{mgr, lol3K8sForbidden("going")}, ClusterFollowUp{Cleanup: "all", PRID: 4})
	if fin.Status != "partial" || fin.FailedStep != "delete_argocd_cluster" || fin.Error != lol3ConnWriteRefused {
		t.Fatalf("status %q step %q error %q", fin.Status, fin.FailedStep, fin.Error)
	}
	lol3NoRawWords(t, fin.Error, "forbidden")
}

// The older path, with no Secret delete of its own, asks ArgoCD to delete
// the cluster. ArgoCD gave no answer: the error says Sharko does not know
// whether anything was applied, not what the client said.
func TestLOL3_FinishRemove_ArgoCDDeleteNoAnswer(t *testing.T) {
	argocd := newMockArgocd()
	argocd.existingClusters = []models.ArgocdCluster{{Name: "going", Server: "https://going.example.com"}}
	argocd.deleteErr = errors.New("Delete \"https://" + lol3RawAddress + "/api/v1/clusters\": dial tcp: " + lol3RawWords)
	mgr := newMockArgoSecretManagerWithStrip()
	mgr.managedByLabel["going"] = "sharko"
	fin := lol3FinishGoing(t, argocd, mgr, ClusterFollowUp{Cleanup: "all", PRID: 4})
	want := "Sharko could not get an answer from ArgoCD for this change, so it does not know whether anything was applied. Check the ArgoCD server address and token in Settings, then try again."
	if fin.Status != "partial" || fin.FailedStep != "delete_argocd_cluster" || fin.Error != want {
		t.Fatalf("status %q step %q error:\n got %q\nwant %q", fin.Status, fin.FailedStep, fin.Error, want)
	}
	lol3NoRawWords(t, fin.Error, "dial tcp", "Delete ")
}

// ── register dry run (cluster.go) ──────────────────────────────────────

func TestLOL3_RegisterDryRun_ListReadRefused_SaysWhichFile(t *testing.T) {
	git := &failReadGit{mockGitProvider: newMockGitProvider(), path: "configuration/managed-clusters.yaml", err: lol3GitHostErr(http.StatusForbidden)}
	o := New(nil, defaultCreds(), newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)
	res, err := o.RegisterCluster(context.Background(), RegisterClusterRequest{
		Name: "prod-eu", Addons: map[string]bool{"datadog": true}, Region: "eu-west-1", DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "Sharko could not read configuration/managed-clusters.yaml from the main branch" +
		", so it could not show what registering cluster prod-eu would change. The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."
	if res.Error != want {
		t.Fatalf("error:\n got %q\nwant %q", res.Error, want)
	}
	lol3NoRawWords(t, res.Error, "403")
}
