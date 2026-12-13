package install

import (
	"strings"
	"testing"
)

func TestPickPrevious(t *testing.T) {
	tags := []string{"v4.0.1", "v4.1.0", "v4.1.1-rc1", "v4.1.0-beta", "v3.9.9", "v4.1.0x", "latest", "v10.0.0-rc.1", "v4.0.10"}
	got, err := PickPrevious(tags, "")
	if err != nil || got != "v4.1.0" {
		t.Fatalf("PR and nightly runs: got %q, %v, wanted v4.1.0", got, err)
	}
	// The release lane: the candidate's own tag exists in Git but is not published.
	got, err = PickPrevious(append(tags, "v4.1.2"), "v4.1.2")
	if err != nil || got != "v4.1.0" {
		t.Fatalf("release lane must skip its own tag: got %q, %v, wanted v4.1.0", got, err)
	}
	// Order is by number, not by text: v4.0.10 is above v4.0.9.
	got, _ = PickPrevious([]string{"v4.0.9", "v4.0.10", "v4.0.2"}, "")
	if got != "v4.0.10" {
		t.Fatalf("numeric order: got %q, wanted v4.0.10", got)
	}
}

func TestPickPreviousNothingToPick(t *testing.T) {
	if _, err := PickPrevious([]string{"v4.1.0"}, "v4.1.0"); err == nil {
		t.Fatal("only the candidate's own tag: this must be an error")
	}
	if _, err := PickPrevious([]string{"v4.1.0-rc1", "main"}, ""); err == nil {
		t.Fatal("no plain tag: this must be an error")
	}
}

func TestOwnsUsers(t *testing.T) {
	for tag, want := range map[string]bool{"v4.1.0": false, "v4.0.9": false, "v4.1.1": false, "v4.1.2": false, "v4.2.0": true, "v5.0.0": true} {
		got, err := OwnsUsers(tag)
		if err != nil || got != want {
			t.Errorf("OwnsUsers(%s) = %v, %v, wanted %v", tag, got, err, want)
		}
	}
	if _, err := OwnsUsers("4.2.0"); err == nil {
		t.Error("a tag without the v must be refused")
	}
}

func TestCannotBePulledSentence(t *testing.T) {
	want := "The last release v4.1.0 cannot be pulled. A user upgrading from it would fail here too."
	if got := PrevReleaseCannotBePulled("v4.1.0"); got != want {
		t.Fatalf("got %q", got)
	}
}

// The version in this file and the version the docs name must be the same.
// If the launch tag is not 4.2.0, both change together or this fails.
func TestUsersOwnedSinceMatchesDocs(t *testing.T) {
	v, err := docsBoundaryVersion()
	if err != nil {
		t.Fatal(err)
	}
	if v != UsersOwnedSince {
		t.Fatalf("docs/site/operator/upgrading-and-rollback.md says users are kept by Sharko \"From %s\", but tests/install UsersOwnedSince is %q. Change them together", v, UsersOwnedSince)
	}
	if !strings.HasPrefix(BoundarySentence, "From "+UsersOwnedSince) {
		t.Fatalf("BoundarySentence %q does not start with the boundary version %s", BoundarySentence, UsersOwnedSince)
	}
}
