//go:build e2e && install

package install

import (
	"errors"
	"testing"
)

// A spoke we cannot reach must never look empty.
func TestLeftoversFailClosed(t *testing.T) {
	down := func(args ...string) runResult {
		return runResult{Out: "connection refused", Err: errors.New("exit status 1")}
	}
	if got := leftoversFrom(down, "spoke2", "metrics-server"); len(got) == 0 {
		t.Fatal("an unreachable spoke was reported as empty")
	}
	n := 0
	failSecond := func(args ...string) runResult {
		n++
		if n == 2 {
			return runResult{Err: errors.New("timeout")}
		}
		return runResult{}
	}
	if got := leftoversFrom(failSecond, "spoke2", "metrics-server"); len(got) == 0 {
		t.Fatal("a failed second read was reported as empty")
	}
	ok := func(args ...string) runResult { return runResult{} }
	if got := leftoversFrom(ok, "spoke2", "metrics-server"); len(got) != 0 {
		t.Fatalf("a readable empty spoke reported leftovers: %v", got)
	}
	has := func(args ...string) runResult { return runResult{Out: "deployment.apps/metrics-server\n"} }
	if got := leftoversFrom(has, "spoke2", "metrics-server"); len(got) != 1 {
		t.Fatalf("want 1 leftover, got %v", got)
	}
}
