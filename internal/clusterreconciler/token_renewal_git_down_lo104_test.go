package clusterreconciler

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/MoranWeissman/sharko/internal/models"
)

// LO-104: an EKS connection's token lasts 15 minutes and only the write pass
// renews it. Before, the renewal sat after the Git read, after the Secret list
// and after the connectivity-check label write. If any of those failed, the
// pass stopped first, so Git being down for about 5 minutes was enough for
// ArgoCD to lose every EKS cluster, and nothing said why. Now the pass renews
// from the last cluster list it read from Git, even when Git, the list or the
// label write fails.

// lo104RenewedFromLastListLog is the log line a pass writes when Git could not
// be read and it renews from the last list instead.
const lo104RenewedFromLastListLog = "[clusterreconciler] Git could not be read — renewing EKS sign-in tokens from the last cluster list Sharko read from Git"

// lo104NoListLog is the log line a pass writes when Git could not be read and
// Sharko has never read the list since it started.
const lo104NoListLog = "[clusterreconciler] Git could not be read and Sharko has not read the cluster list from Git since it started, so it cannot renew EKS sign-in tokens until Git can be read. ArgoCD loses an EKS cluster about 15 minutes after its last token was made."

func lo104CaptureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	var mu sync.Mutex
	restore := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&lockedWriter{w: &logs, mu: &mu}, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(restore) })
	return &logs
}

type lockedWriter struct {
	w  *bytes.Buffer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func (g *renewalRig) requireRenewed(t *testing.T, mintsWant int) {
	t.Helper()
	if got := g.vault.count(); got != mintsWant {
		t.Fatalf("mints = %d, want %d (create + renewal)", got, mintsWant)
	}
	if !strings.Contains(g.config(t), fakeEKSToken(*g.clock, "MINTED-TOKEN-2")) {
		t.Fatal("the new token was not written to the connection")
	}
	if g.r.TokenRenewalFailing(renewalCluster) {
		t.Fatal("a renewal that worked left the cluster marked as failing")
	}
}

func TestTokenRenewal_GitDown_RenewsFromTheLastList_LO104(t *testing.T) {
	logs := lo104CaptureLogs(t)
	g := newRenewalRig(t, "eks-token")

	g.git.err = errors.New("git host down")
	g.advance(11 * time.Minute)
	g.r.pollOnce(context.Background())

	g.requireRenewed(t, 2)
	if !strings.Contains(logs.String(), lo104RenewedFromLastListLog) {
		t.Errorf("the log does not say the token was renewed from the last list:\n%s", logs.String())
	}
	// The pass still says Git failed: renewing a token is not a finished pass.
	if rec, _ := g.r.LastReconcile(renewalCluster); rec.Outcome != OutcomeFailed || !strings.Contains(rec.Message, "git read failed") {
		t.Errorf("the cluster's last pass should still say Git failed, got %q %q", rec.Outcome, rec.Message)
	}

	// The next pass, Git still down: the token is young now, so no more mints.
	g.advance(30 * time.Second)
	g.r.pollOnce(context.Background())
	if got := g.vault.count(); got != 2 {
		t.Fatalf("a young token was renewed again while Git was down (%d mints, want 2)", got)
	}
}

// A file that is in Git but cannot be read as a cluster list stops the pass
// the same way, and the same rule holds.
func TestTokenRenewal_BrokenClusterFile_RenewsFromTheLastList_LO104(t *testing.T) {
	g := newRenewalRig(t, "eks-token")

	g.git.files[DefaultManagedClustersPath] = []byte("apiVersion: sharko.dev/v1\nkind: ManagedClusters\nspec:\n  clusters: [ {name: 12, credsSource: [} ]\n")
	g.advance(11 * time.Minute)
	g.r.pollOnce(context.Background())

	g.requireRenewed(t, 2)
}

func lo104FailSecretLists(g *renewalRig) {
	g.client.PrependReactor("list", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("listing refused")
	})
}

func TestTokenRenewal_SecretListFails_StillRenews_LO104(t *testing.T) {
	g := newRenewalRig(t, "eks-token")

	lo104FailSecretLists(g)
	g.advance(11 * time.Minute)
	g.r.pollOnce(context.Background())

	g.requireRenewed(t, 2)
}

func TestTokenRenewal_GitDownAndSecretListFails_StillRenews_LO104(t *testing.T) {
	g := newRenewalRig(t, "eks-token")

	g.git.err = errors.New("git host down")
	lo104FailSecretLists(g)
	g.advance(11 * time.Minute)
	g.r.pollOnce(context.Background())

	g.requireRenewed(t, 2)
}

// The connectivity-check label write fails for this cluster. The renewal
// does not depend on that label, so it still runs.
func TestTokenRenewal_LabelWriteFails_StillRenews_LO104(t *testing.T) {
	g := newRenewalRig(t, "eks-token")

	var once sync.Once
	g.client.PrependReactor("get", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) {
		failed := false
		once.Do(func() { failed = true })
		if failed {
			return true, nil, errors.New("read refused once")
		}
		return false, nil, nil
	})
	g.advance(11 * time.Minute)
	g.r.pollOnce(context.Background())

	labelWriteFailed := false
	for _, e := range g.audits.Snapshot() {
		if e.Action == "sync_connectivity_check_label" && e.Result == "failure" {
			labelWriteFailed = true
		}
	}
	if !labelWriteFailed {
		t.Fatal("setup: the label write did not fail, so this test proves nothing")
	}
	g.requireRenewed(t, 2)
}

// A cluster that the last list read from Git did not have is not renewed:
// the last list is the only thing a pass without Git goes on.
func TestTokenRenewal_GitDown_OnlyClustersFromTheLastList_LO104(t *testing.T) {
	g := newRenewalRig(t, "eks-token")

	// As if the last good read had found the cluster gone from Git while its
	// Secret was still there.
	g.r.lastDesiredMu.Lock()
	g.r.lastDesired = map[string]models.ManagedClusterEntry{}
	g.r.lastDesiredMu.Unlock()

	g.git.err = errors.New("git host down")
	g.advance(11 * time.Minute)
	g.r.pollOnce(context.Background())
	if got := g.vault.count(); got != 1 {
		t.Fatalf("a cluster not in the last list was renewed (%d mints, want 1)", got)
	}
}

// Sharko restarted while Git was down: there is no list to go on. Nothing is
// minted, and the log says why the tokens will run out.
func TestTokenRenewal_GitDownSinceStart_SaysWhy_LO104(t *testing.T) {
	logs := lo104CaptureLogs(t)
	g := newRenewalRig(t, "eks-token")

	// A fresh reconciler on the same cluster, the way a restart is.
	fg := &fakeGit{files: map[string][]byte{}, err: errors.New("git host down")}
	restarted := newReconcilerForTest(t, fg, g.client, g.vault, g.audits, nil)
	restarted.nowFn = func() time.Time { return *g.clock }

	g.advance(11 * time.Minute)
	restarted.pollOnce(context.Background())
	restarted.pollOnce(context.Background())

	if got := g.vault.count(); got != 1 {
		t.Fatalf("a pass with no list minted (%d mints, want 1)", got)
	}
	if n := strings.Count(logs.String(), lo104NoListLog); n != 1 {
		t.Errorf("the no-list line should be logged once per run of failures, got %d:\n%s", n, logs.String())
	}

	// Git is back: the next pass reads the list. A later failure renews from
	// it, and the no-list line is not written again.
	fg.err = nil
	fg.files[DefaultManagedClustersPath] = renewalBody("eks-token")
	restarted.pollOnce(context.Background())
	fg.err = errors.New("git host down again")
	g.advance(11 * time.Minute)
	restarted.pollOnce(context.Background())
	if n := strings.Count(logs.String(), lo104NoListLog); n != 1 {
		t.Errorf("the no-list line came back after a good read, got %d", n)
	}
}

func TestTokenRenewal_LO104_LogWords(t *testing.T) {
	if lo104RenewedFromLastListLog != TokenRenewalFromLastListLog {
		t.Errorf("renew-from-list line =\n  %q\nwant\n  %q", TokenRenewalFromLastListLog, lo104RenewedFromLastListLog)
	}
	if lo104NoListLog != TokenRenewalNoListLog {
		t.Errorf("no-list line =\n  %q\nwant\n  %q", TokenRenewalNoListLog, lo104NoListLog)
	}
}

// newV4RenewalRig is newRenewalRig on a v4 repo: the cluster list is at
// managed-clusters.yaml and the cluster has an assignment file in
// cluster-addons/. The returned git reads every file until failPath is set.
func newV4RenewalRig(t *testing.T) (*renewalRig, *unreadableFileGit) {
	t.Helper()
	clock := renewalT0
	vault := &mintingVault{now: func() time.Time { return clock }, server: "https://eks-renew.example.invalid"}
	client := fake.NewSimpleClientset()
	audits := &auditCollector{}
	base := &fakeGit{files: map[string][]byte{
		V4ManagedClustersPath:                        renewalBody("eks-token"),
		"cluster-addons/" + renewalCluster + ".yaml": clusterAddonsYAML(renewalCluster, map[string]bool{"cert-manager": true}),
	}}
	ug := &unreadableFileGit{fakeGit: base}
	r := newReconcilerForTest(t, ug, client, vault, audits, nil)
	r.nowFn = func() time.Time { return clock }
	rig := &renewalRig{r: r, client: client, vault: vault, audits: audits, clock: &clock, git: base}

	r.pollOnce(context.Background())
	if s, err := client.CoreV1().Secrets(DefaultArgoCDNamespace).Get(context.Background(), renewalCluster, metav1.GetOptions{}); err == nil && len(s.StringData) > 0 {
		if s.Data == nil {
			s.Data = map[string][]byte{}
		}
		for k, v := range s.StringData {
			s.Data[k] = []byte(v)
		}
		s.StringData = nil
		if _, err := client.CoreV1().Secrets(DefaultArgoCDNamespace).Update(context.Background(), s, metav1.UpdateOptions{}); err != nil {
			t.Fatalf("setup: %v", err)
		}
	}
	// The first pass made the connection and stamped the addon label.
	r.pollOnce(context.Background())
	if got := vault.count(); got != 1 {
		t.Fatalf("setup: the first passes minted %d tokens, want 1 (the create)", got)
	}
	if !strings.Contains(rig.config(t), fakeEKSToken(renewalT0, "MINTED-TOKEN-1")) {
		t.Fatal("setup: the first pass did not write the first token, so nothing below proves anything")
	}
	return rig, ug
}

// MF review 2, finding 28. On a v4 repo, when Sharko cannot read a cluster's
// assignment file on a pass, it leaves that cluster's addon labels alone. It
// must still renew the EKS token: that renewal does not read the assignment
// file, and skipping it would let ArgoCD lose the cluster over one file that
// Git did not give back.
func TestTokenRenewal_AssignmentFileUnreadable_StillRenews_LO104(t *testing.T) {
	g, ug := newV4RenewalRig(t)
	key := models.V4AddonLabelKey("cert-manager")
	before := getSecret(t, g.client, renewalCluster).Labels
	if before[key] != models.LabelEnabled {
		t.Fatalf("setup: the addon label is not on the cluster Secret, so the label check below proves nothing: %v", before)
	}

	ug.failPath = "cluster-addons/" + renewalCluster + ".yaml"
	g.advance(11 * time.Minute)
	g.r.pollOnce(context.Background())

	g.requireRenewed(t, 2)

	rec, ok := g.r.LastReconcile(renewalCluster)
	if !ok {
		t.Fatal("no reconcile record for the cluster")
	}
	if rec.Outcome != OutcomeSkipped || rec.Message != AssignmentFileUnreadableTickMessage {
		t.Errorf("last pass = %q %q, want %q %q", rec.Outcome, rec.Message, OutcomeSkipped, AssignmentFileUnreadableTickMessage)
	}

	after := getSecret(t, g.client, renewalCluster).Labels
	if len(after) != len(before) {
		t.Errorf("labels changed while the assignment file could not be read:\n before %v\n after  %v", before, after)
	}
	for k, v := range before {
		if after[k] != v {
			t.Errorf("label %q changed from %q to %q while the assignment file could not be read", k, v, after[k])
		}
	}
}
