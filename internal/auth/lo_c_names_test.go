package auth

// Leftovers story C (2026-11-29): names of keys and users.

import "testing"

// LO-26: a key "Admin" next to the user "admin" looks like the admin at a
// glance. Capitals do not make a different name.
func TestLO26_KeyAndUserNamesClashInAnyCapitals(t *testing.T) {
	s := walkCStore(t)
	for _, name := range []string{"Alice", "ALICE", "aLiCe"} {
		_, err := s.CreateTokenFor("alice", name, "viewer", 0)
		const want = `a user is already named "alice". Pick another name for the API key.`
		if err == nil || err.Error() != want {
			t.Errorf("key %q next to the user alice: got %v, want %q", name, err, want)
		}
	}
	if _, err := s.CreateTokenFor("alice", "ci-Bot", "viewer", 0); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ci-bot", "CI-BOT"} {
		_, err := s.CreateUser(name, "viewer")
		const want = `an API key is already named "ci-Bot". Pick another user name, or revoke that key first.`
		if err == nil || err.Error() != want {
			t.Errorf("user %q next to the key ci-Bot: got %v, want %q", name, err, want)
		} else if !IsInputError(err) {
			t.Errorf("must be an input error (400), got %T", err)
		}
	}
	// A name that only shares some letters is fine.
	if _, err := s.CreateTokenFor("alice", "alice-ci", "viewer", 0); err != nil {
		t.Errorf("alice-ci must be allowed: %v", err)
	}
}
