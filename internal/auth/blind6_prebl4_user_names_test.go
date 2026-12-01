package auth

// BLIND-6: a 32-character user name with an accent in it is more than 63
// bytes, and was called "too long, at most 63 characters" when the real
// problem is the accent. PRE-BL-4: a new user named like an existing one in
// other capitals (`Bob` next to `bob`) was allowed, the same mix-up keys
// already refuse (LO-26).

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestBLIND6_ShortNameWithAnAccentIsNotCalledTooLong(t *testing.T) {
	st := &Store{mode: ModeLocal, users: map[string]*UserAccount{}, passHash: map[string]string{}, mustChange: map[string]bool{}}
	name := strings.Repeat("é", 32) // 32 characters, 64 bytes
	_, err := st.CreateUser(name, "viewer")
	if !errors.Is(err, ErrInvalidUsername) {
		t.Fatalf("CreateUser(32 accented letters) = %v, want the sentence about which letters a name can use", err)
	}
	if err.Error() != InvalidUsernameSentence || err.Error() == UsernameTooLongSentence {
		t.Fatalf("the answer is %q, want %q", err.Error(), InvalidUsernameSentence)
	}

	// The pair: a name that really is over 63 characters is still too long,
	// and 63 plain letters are fine.
	if _, err := st.CreateUser(strings.Repeat("é", 64), "viewer"); !errors.Is(err, ErrUsernameTooLong) {
		t.Errorf("CreateUser(64 characters) = %v, want too long", err)
	}
	if _, err := st.CreateUser(strings.Repeat("a", 63), "viewer"); err != nil {
		t.Errorf("CreateUser(63 letters) = %v, want ok", err)
	}
}

func TestPREBL4_NewUserNamedLikeAUserInOtherCapitalsIsRefused(t *testing.T) {
	const want = "a user is already named \"bob\", and capital letters do not make a different name. Pick another user name."
	if got := fmt.Sprintf(UserNameTakenByUserSentence, "bob"); got != want {
		t.Fatalf("the sentence is %q, want %q", got, want)
	}

	srv := newRVServer(t, "bob:\n  enabled: true\n  role: viewer\n", nil)
	st := srv.store()
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	_, err := st.CreateUser("Bob", "viewer")
	if err == nil || err.Error() != want {
		t.Fatalf("CreateUser(Bob) next to bob = %v, want %q", err, want)
	}
	if !IsInputError(err) {
		t.Error("the refusal is not an input error, so the API would answer 500")
	}
	if _, ok := srv.secretData(t)["Bob.password"]; ok {
		t.Error("a password for Bob was written")
	}
	if strings.Contains(srv.accounts(t), "Bob:") {
		t.Error("Bob was added to the user list")
	}
}

func TestPREBL4_StaleMemoryStillRefusesTheOtherCapitals(t *testing.T) {
	// bob is in the ConfigMap, but this store has not read it yet: the
	// fresh read before the first write has to catch it.
	srv := newRVServer(t, "bob:\n  enabled: true\n  role: viewer\n", nil)
	st := srv.store()
	_, err := st.CreateUser("BOB", "viewer")
	want := fmt.Sprintf(UserNameTakenByUserSentence, "bob")
	if err == nil || err.Error() != want {
		t.Fatalf("CreateUser(BOB) with bob only in the ConfigMap = %v, want %q", err, want)
	}
	if _, ok := srv.secretData(t)["BOB.password"]; ok {
		t.Error("a password for BOB was written")
	}
}

func TestPREBL4_UsersThatAlreadyDifferOnlyInCapitalsStay(t *testing.T) {
	srv := newRVServer(t, "bob:\n  enabled: true\n  role: viewer\nBob:\n  enabled: true\n  role: admin\n", nil)
	st := srv.store()
	if err := st.reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if st.GetUser("bob") == nil || st.GetUser("Bob") == nil {
		t.Fatal("users that differ only in capitals were dropped")
	}
	if _, err := st.CreateUser("carol", "viewer"); err != nil {
		t.Fatalf("CreateUser(carol) next to bob and Bob = %v, want ok", err)
	}
}

func TestPREBL4_LocalModeRefusesTheOtherCapitalsToo(t *testing.T) {
	st := &Store{mode: ModeLocal, users: map[string]*UserAccount{}, passHash: map[string]string{}, mustChange: map[string]bool{}}
	if _, err := st.CreateUser("bob", "viewer"); err != nil {
		t.Fatalf("CreateUser(bob): %v", err)
	}
	_, err := st.CreateUser("bOB", "viewer")
	if want := fmt.Sprintf(UserNameTakenByUserSentence, "bob"); err == nil || err.Error() != want {
		t.Fatalf("CreateUser(bOB) next to bob = %v, want %q", err, want)
	}
}
