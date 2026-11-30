package ai

// Story A of epic NO-LEFTOVERS-2026-11-29, item LO-07: the release notes in an
// upgrade can cover every version the upgrade moves over, so the prompt no
// longer calls them the notes "for target version".

import (
	"strings"
	"testing"
)

func TestBuildUpgradePrompt_ReleaseNotesAreNotCalledTheTargetsOnly(t *testing.T) {
	notes := "Release notes for both versions after 6.7.1, up to 6.9.0, newest first.\n\n## Release: 6.9.0 (6.9.0)\n\nA."
	prompt := BuildUpgradePrompt("podinfo", "6.7.1", "6.9.0", 0, 0, 0, "", "", notes)
	if !strings.Contains(prompt, "\n\nRelease notes:\n"+notes) {
		t.Errorf("prompt must hold the notes under \"Release notes:\":\n%s", prompt)
	}
	if strings.Contains(prompt, "Release notes for target version") {
		t.Errorf("the notes are not the target version's only:\n%s", prompt)
	}
}
