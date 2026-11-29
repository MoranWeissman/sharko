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
	want := "merged (the work after it failed and Sharko stopped trying, finish it by hand)"
	if got != want {
		t.Errorf("gave up = %q, want exactly %q", got, want)
	}
	if got == "merged" || !strings.Contains(got, "finish it by hand") {
		t.Errorf("gave up must not read as plain merged: %q", got)
	}
}
