package prtracker

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

// LO-77: a merged PR whose branch is already gone is the wanted end. It must
// not be logged as a failed delete. A real failure must still warn.
func TestPollOnce_MergedPR_BranchAlreadyGoneIsNotAWarning_LO77(t *testing.T) {
	run := func(delErr error) string {
		var buf bytes.Buffer
		old := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
		defer slog.SetDefault(old)
		gp := &mockGitProvider{statuses: map[int]string{42: "merged"}, deleteBranchErr: delErr}
		tracker, _ := newTestTracker(gp)
		ctx := context.Background()
		if err := tracker.TrackPR(ctx, PRInfo{PRID: 42, PRBranch: "sharko/x", Cluster: "prod", Operation: "register", User: "admin", LastStatus: "open"}); err != nil {
			t.Fatal(err)
		}
		tracker.PollOnce(ctx)
		return buf.String()
	}
	for _, e := range []error{
		stringErr(`delete branch "sharko/x": DELETE https://api.github.com/repos/o/r/git/refs/heads/sharko/x: 422 Reference does not exist []`),
		stringErr("delete branch: unexpected status 404"),
		stringErr("branch not found"),
	} {
		out := run(e)
		if strings.Contains(out, "failed to delete branch") {
			t.Errorf("gone branch %q was logged as a failure:\n%s", e, out)
		}
	}
	if out := run(stringErr("azure devops: DeleteBranch not yet implemented")); !strings.Contains(out, "failed to delete branch") {
		t.Errorf("a real failure must still warn:\n%s", out)
	}
}
