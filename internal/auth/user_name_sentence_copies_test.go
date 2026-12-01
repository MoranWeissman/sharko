package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUserNameSentence_UICopyMatchesServer ties the helper text under the
// Username field in the UI to the sentence the server sends back. The UI
// shows it before the user types, so it is a typed copy; this test makes a
// change to one without the other fail.
func TestUserNameSentence_UICopyMatchesServer(t *testing.T) {
	const want = "A user name can use letters, numbers, dots, dashes and underscores, with no spaces, up to 63 characters."
	if InvalidUsernameSentence != want {
		t.Fatalf("InvalidUsernameSentence = %q, want %q", InvalidUsernameSentence, want)
	}

	path := filepath.Join("..", "..", "ui", "src", "views", "UserManagement.tsx")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	src := string(b)
	if n := strings.Count(src, InvalidUsernameSentence); n != 1 {
		t.Errorf("%s holds the exact user-name sentence %d time(s), want exactly 1:\n%q", path, n, InvalidUsernameSentence)
	}
	// The old sentence said nothing about the length (leftover LO-27).
	const old = "A user name can use letters, numbers, dots, dashes and underscores, with no spaces."
	if strings.Contains(src, old) || InvalidUsernameSentence == old {
		t.Errorf("%s still holds the old user-name sentence with no length in it", path)
	}
}

// Leftover LO-27: a name that is too long gets its own sentence, not the
// general one.
func TestLO27_TooLongUserNameSentence(t *testing.T) {
	const want = "This user name is too long. A user name can be at most 63 characters."
	if UsernameTooLongSentence != want {
		t.Fatalf("UsernameTooLongSentence = %q, want %q", UsernameTooLongSentence, want)
	}
	s := newTestStore(t)
	_, err := s.CreateUser(strings.Repeat("a", 64), "viewer")
	if err == nil || err.Error() != want {
		t.Fatalf("64 letters: got %v, want %q", err, want)
	}
	if !IsInputError(err) {
		t.Errorf("must be an input error (400), got %T", err)
	}
	// 63 letters is fine.
	if _, err := s.CreateUser(strings.Repeat("b", 63), "viewer"); err != nil {
		t.Errorf("63 letters must be allowed: %v", err)
	}
	// A short bad name still gets the general sentence.
	if _, err := s.CreateUser("john doe", "viewer"); err == nil || err.Error() != InvalidUsernameSentence {
		t.Errorf("a bad short name: got %v", err)
	}
}
