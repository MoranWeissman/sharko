package main

import (
	"strings"
	"testing"
)

// LO-67: a merged pull request whose follow-up work was given up must not
// print as plain "merged".
func TestPRStatusTextSaysWhenTheFinishWasGivenUp(t *testing.T) {
	if got := prStatusText("merged", false); got != "merged" {
		t.Errorf("plain merged = %q", got)
	}
	got := prStatusText("merged", true)
	want := "merged, but the work Sharko does after it kept failing, so Sharko stopped trying. Finish it by hand: look at the cluster and its ArgoCD connection."
	if got != want {
		t.Errorf("gave up = %q, want exactly %q", got, want)
	}
	// SERVER-5: the old words read as if the pull request failed.
	if strings.Contains(got, "the work after it failed") {
		t.Errorf("old wording is back: %q", got)
	}
	if got == "merged" || !strings.Contains(got, "Finish it by hand") {
		t.Errorf("gave up must not read as plain merged: %q", got)
	}
}
