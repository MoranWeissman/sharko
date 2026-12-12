package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/operations"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// closedPRFakeGit lets a test choose what the Git host says about the setup
// pull request while the wizard waits for a merge.
type closedPRFakeGit struct {
	initFakeGit
	mu            sync.Mutex
	status        string
	statusErr     error
	fileAppears   atomic.Bool
	prsCreated    atomic.Int32
	deletedBranch []string
	fileOnCall    int32 // when > 0, the file is there from this GetFileContent call on
	fileCalls     atomic.Int32
}

func (g *closedPRFakeGit) GetFileContent(ctx context.Context, path, branch string) ([]byte, error) {
	n := g.fileCalls.Add(1)
	if g.fileAppears.Load() || (g.fileOnCall > 0 && n >= g.fileOnCall) {
		return []byte("kind: Application\n"), nil
	}
	return nil, gitprovider.ErrFileNotFound
}

func (g *closedPRFakeGit) CreatePullRequest(_ context.Context, _, _, _, _ string) (*gitprovider.PullRequest, error) {
	n := g.prsCreated.Add(1)
	return &gitprovider.PullRequest{ID: int(n), URL: fmt.Sprintf("https://git.example/pr/%d", n)}, nil
}

func (g *closedPRFakeGit) GetPullRequestStatus(_ context.Context, _ int) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.status, g.statusErr
}

func (g *closedPRFakeGit) set(status string, err error) {
	g.mu.Lock()
	g.status, g.statusErr = status, err
	g.mu.Unlock()
}

func (g *closedPRFakeGit) DeleteBranch(_ context.Context, b string) error {
	g.mu.Lock()
	g.deletedBranch = append(g.deletedBranch, b)
	g.mu.Unlock()
	return nil
}

func (g *closedPRFakeGit) deleted() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.deletedBranch...)
}

// startManualInit runs a manual-merge init in the background, the way
// handleInit does, and returns the operation id plus a stop func.
func startManualInit(t *testing.T, s *Server, gp *closedPRFakeGit) (string, func()) {
	t.Helper()
	s.SetChartProbe(func(context.Context, string, string, string) error { return nil })
	session := s.opsStore.Create("init", []string{
		"Creating bootstrap files", "Pushing to branch", "Creating pull request",
		"Waiting for PR merge", "Bootstrapping ArgoCD", "Waiting for sync",
	})
	gitops := orchestrator.GitOpsConfig{BaseBranch: "main", RepoURL: "https://github.com/test/repo", BranchPrefix: "sharko/"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runInitOperation(ctx, session.ID, orchestrator.InitRepoRequest{}, gitops, gp, nil, nil)
	}()
	// Keep the "browser" alive so the heartbeat guard never ends the wait.
	go func() {
		tk := time.NewTicker(5 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				s.opsStore.Heartbeat(session.ID)
			}
		}
	}()
	return session.ID, func() { cancel(); <-done }
}

func waitForStatus(t *testing.T, s *Server, id string, want operations.Status) *operations.Session {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sess, ok := s.opsStore.Get(id); ok && sess.Status == want {
			return sess
		}
		time.Sleep(5 * time.Millisecond)
	}
	sess, _ := s.opsStore.Get(id)
	got := operations.Status("missing")
	if sess != nil {
		got = sess.Status
	}
	t.Fatalf("operation never reached %q, stuck at %q", want, got)
	return nil
}

func withFastPoll(t *testing.T) {
	old := pollPRMergeInterval
	pollPRMergeInterval = 10 * time.Millisecond
	t.Cleanup(func() { pollPRMergeInterval = old })
}

func TestSetupPRClosedSentence_ExactText(t *testing.T) {
	const want = "The setup pull request was closed without being merged, so nothing was set up. Press Retry to open a new one."
	if SetupPRClosedSentence != want {
		t.Fatalf("sentence changed:\n got %q\nwant %q", SetupPRClosedSentence, want)
	}
	if strings.Contains(SetupPRClosedSentence, "timed out or session abandoned") {
		t.Fatal("the old wording must not come back")
	}
}

// Serious 1: a pull request closed without merging fails the operation with
// the plain sentence, deletes the branch, and lets the next Set Up open a
// NEW pull request.
func TestInit_SetupPRClosed_FailsDeletesBranchAndAllowsNewPR(t *testing.T) {
	withFastPoll(t)
	s := newInitTestServer()
	gp := &closedPRFakeGit{}
	gp.set("closed", nil)

	id, stop := startManualInit(t, s, gp)
	defer stop()
	sess := waitForStatus(t, s, id, operations.StatusFailed)

	if sess.Error != SetupPRClosedSentence {
		t.Errorf("operation error = %q, want the closed sentence", sess.Error)
	}
	if strings.Contains(sess.Error, "timed out or session abandoned") {
		t.Errorf("old wording came back: %q", sess.Error)
	}
	if got := gp.deleted(); len(got) != 1 || !strings.HasPrefix(got[0], "sharko/initialize-repository-") {
		t.Errorf("expected the setup branch to be deleted, got %v", got)
	}
	// Failed, so POST /init no longer hands this operation back as resumed.
	if w := s.opsStore.FindByTypeAndStatus("init", operations.StatusWaiting); len(w) != 0 {
		t.Fatalf("a closed pull request must not leave a waiting operation: %d", len(w))
	}
	// A second Set Up opens a second pull request.
	id2, stop2 := startManualInit(t, s, gp)
	defer stop2()
	if id2 == id {
		t.Fatal("expected a new operation id")
	}
	waitForStatus(t, s, id2, operations.StatusFailed)
	if n := gp.prsCreated.Load(); n != 2 {
		t.Errorf("CreatePullRequest calls = %d, want 2", n)
	}
}

func TestInit_SetupPRNotFound_FailsWithSameSentence(t *testing.T) {
	withFastPoll(t)
	s := newInitTestServer()
	gp := &closedPRFakeGit{}
	gp.set("", fmt.Errorf("lookup: %w", gitprovider.ErrPullRequestNotFound))
	id, stop := startManualInit(t, s, gp)
	defer stop()
	sess := waitForStatus(t, s, id, operations.StatusFailed)
	if sess.Error != SetupPRClosedSentence {
		t.Errorf("error = %q", sess.Error)
	}
}

func TestInit_SetupPROpen_KeepsWaiting(t *testing.T) {
	withFastPoll(t)
	s := newInitTestServer()
	gp := &closedPRFakeGit{}
	gp.set("open", nil)
	id, stop := startManualInit(t, s, gp)
	defer stop()
	waitForStatus(t, s, id, operations.StatusWaiting)
	time.Sleep(100 * time.Millisecond)
	sess, _ := s.opsStore.Get(id)
	if sess.Status != operations.StatusWaiting {
		t.Fatalf("an open pull request must keep waiting, got %q", sess.Status)
	}
}

// A passing 500 from the status call must never kill the wait.
func TestInit_SetupPRStatusError_KeepsWaiting(t *testing.T) {
	withFastPoll(t)
	s := newInitTestServer()
	gp := &closedPRFakeGit{}
	gp.set("", errors.New("500 internal server error"))
	id, stop := startManualInit(t, s, gp)
	defer stop()
	waitForStatus(t, s, id, operations.StatusWaiting)
	time.Sleep(100 * time.Millisecond)
	sess, _ := s.opsStore.Get(id)
	if sess.Status != operations.StatusWaiting {
		t.Fatalf("a status error must keep waiting, got %q", sess.Status)
	}
}

// The file is the merge signal and is looked at first: a file on the base
// branch wins over a "closed" answer.
func TestPollPRMerge_FileWinsOverClosedStatus(t *testing.T) {
	withFastPoll(t)
	s := newInitTestServer()
	session := s.opsStore.Create("init", []string{"a"})
	s.opsStore.Start(session.ID)
	gp := &closedPRFakeGit{}
	gp.set("closed", nil)
	gp.fileAppears.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if got := s.pollPRMerge(ctx, session.ID, gp, "main", 1); got != prWaitMerged {
		t.Fatalf("file present + closed status must count as merged, got %v", got)
	}
	// Same on the tick path: the file shows up on the second look while the
	// status already says closed. Looking at the file first means merged.
	gp2 := &closedPRFakeGit{}
	gp2.set("closed", nil)
	gp2.fileOnCall = 2
	s.opsStore.Heartbeat(session.ID)
	if got := s.pollPRMerge(ctx, session.ID, gp2, "main", 1); got != prWaitMerged {
		t.Fatalf("tick path: file must be checked before the status, got %v", got)
	}
}
