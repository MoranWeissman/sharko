package main

import (
	"strings"
	"testing"
)

func TestAdoptPullRequestCountLine(t *testing.T) {
	if got := adoptPullRequestCountLine([]string{"u"}); got != "" {
		t.Errorf("one cluster: %q", got)
	}
	got := adoptPullRequestCountLine([]string{"https://x/pr/1", "https://x/pr/1", "https://x/pr/1"})
	if got != "All 3 clusters are in one pull request, so there is one thing to merge: https://x/pr/1" {
		t.Errorf("got %q", got)
	}
	if got := adoptPullRequestCountLine([]string{"a", "b", "a"}); !strings.Contains(got, "2 pull requests") {
		t.Errorf("got %q", got)
	}
}
