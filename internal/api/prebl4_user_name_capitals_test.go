package api

// PRE-BL-4: a new user named like an existing one in other capitals is
// refused with a plain 400, the same rule keys follow (LO-26).

import (
	"net/http"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
)

func TestPREBL4_CreateUserInOtherCapitalsAnswers400(t *testing.T) {
	st, _ := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}

	if code, msg := doCreateUser(t, s, "bob"); code != http.StatusCreated {
		t.Fatalf("create bob: %d %q", code, msg)
	}
	code, msg := doCreateUser(t, s, "Bob")
	const want = "a user is already named \"bob\", and capital letters do not make a different name. Pick another user name."
	if code != http.StatusBadRequest || msg != want {
		t.Fatalf("create Bob next to bob: %d %q, want 400 %q", code, msg, want)
	}
	if st.GetUser("Bob") != nil {
		t.Error("Bob was made anyway")
	}
}
