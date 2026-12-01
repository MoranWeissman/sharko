package api

// users_status_test.go — CreateUser and DeleteUser answer 400 only when what
// the caller asked for was wrong, and 500 when saving to storage failed.
// Before, a storage failure came back as 400, which told the caller to fix a
// request that was fine.

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/auth"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// newTestAuthStoreWithClient is newTestAuthStore, but it also hands back the
// fake client so a test can make chosen calls fail.
func newTestAuthStoreWithClient(t *testing.T) (*auth.Store, *fake.Clientset) {
	t.Helper()
	cs := fake.NewSimpleClientset(
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "sharko-auth-users", Namespace: "default"},
			Data:       map[string]string{"accounts": ""},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "sharko-auth", Namespace: "default"},
			Data:       map[string][]byte{},
		},
	)
	st := auth.NewStore()
	st.SetClientForTest(cs, "default", "sharko-auth")
	return st, cs
}

func doCreateUser(t *testing.T, s *Server, name string) (int, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"username": name, "role": "viewer"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users", bytes.NewReader(body))
	req.Header.Set("X-Sharko-User", "admin")
	req.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	s.handleCreateUser(w, req)
	return w.Code, errorField(t, w)
}

func doDeleteUser(t *testing.T, s *Server, name string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/users/"+name, nil)
	req.SetPathValue("username", name)
	req.Header.Set("X-Sharko-User", "admin")
	req.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	s.handleDeleteUser(w, req)
	return w.Code, errorField(t, w)
}

func errorField(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	msg, _ := body["error"].(string)
	return msg
}

// failUpdates makes every update of resource fail the way a real cluster
// does when Sharko's service account lost its rights: a Forbidden that
// names the object, the namespace and the service account.
func failUpdates(cs *fake.Clientset, resource string) {
	cs.PrependReactor("update", resource, func(a k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: resource}, "sharko-users-zz7",
			errors.New(`User "system:serviceaccount:sharko-ns-zz7:sharko" cannot update resource "`+resource+`" in API group "" in the namespace "sharko-ns-zz7"`))
	})
}

// userStoreNotAllowed is the reason sentence the three storage failures
// below end with: Kubernetes said no, in Sharko's words.
const userStoreNotAllowed = "Kubernetes did not let Sharko do this. Check what Sharko's service account is allowed to do in its namespace."

// assertNoUserStoreWords fails when an answer carries the store's own text
// or Kubernetes' words (LO raw API answers).
func assertNoUserStoreWords(t *testing.T, body string) {
	t.Helper()
	for _, banned := range []string{"updating Secret", "updating ConfigMap", "storage is down",
		"zz7", "system:serviceaccount", "forbidden", "cannot update resource"} {
		if strings.Contains(body, banned) {
			t.Errorf("the answer carries %q, the store's or Kubernetes' own words: %s", banned, body)
		}
	}
}

func TestHandleCreateUser_StorageFailureIs500(t *testing.T) {
	st, cs := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	failUpdates(cs, "secrets")

	code, msg := doCreateUser(t, s, "dana")
	if code != http.StatusInternalServerError {
		t.Errorf("a storage failure must be 500, got %d (%q)", code, msg)
	}
	const want = "Sharko could not save the new user. " + userStoreNotAllowed
	if msg != want {
		t.Errorf("error = %q, want %q", msg, want)
	}
	assertNoUserStoreWords(t, msg)
}

func TestHandleCreateUser_AlreadyExistsIs400(t *testing.T) {
	st, _ := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	if code, msg := doCreateUser(t, s, "dana"); code != http.StatusCreated {
		t.Fatalf("first create: %d %q", code, msg)
	}
	code, msg := doCreateUser(t, s, "dana")
	if code != http.StatusBadRequest {
		t.Errorf("a user that already exists must be 400, got %d", code)
	}
	if msg != `user "dana" already exists` {
		t.Errorf("error = %q", msg)
	}
}

func TestHandleDeleteUser_StorageFailureIs500(t *testing.T) {
	st, cs := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	if code, msg := doCreateUser(t, s, "dana"); code != http.StatusCreated {
		t.Fatalf("create: %d %q", code, msg)
	}
	failUpdates(cs, "configmaps")

	code, msg := doDeleteUser(t, s, "dana")
	if code != http.StatusInternalServerError {
		t.Errorf("a storage failure must be 500, got %d (%q)", code, msg)
	}
	// AUTH-11: a plain sentence, not the store's text.
	const want = `User "dana" was not deleted. Nothing was changed. Try again.`
	if msg != want {
		t.Errorf("error = %q, want %q", msg, want)
	}
	if strings.Contains(msg, "updating ConfigMap") || strings.Contains(msg, "removing user") {
		t.Errorf("the answer still carries the store's text: %q", msg)
	}
}

func TestHandleDeleteUser_NotFoundIs404(t *testing.T) {
	st, _ := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	code, msg := doDeleteUser(t, s, "nobody")
	if code != http.StatusNotFound {
		t.Errorf("an unknown user must be 404, got %d", code)
	}
	if msg != `user "nobody" not found` {
		t.Errorf("error = %q", msg)
	}
	if strings.Contains(msg, "$2a$") {
		t.Error("hash in error")
	}
}

func doUpdateUser(t *testing.T, s *Server, name, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/users/"+name, strings.NewReader(body))
	req.SetPathValue("username", name)
	req.Header.Set("X-Sharko-User", "admin")
	req.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	s.handleUpdateUser(w, req)
	return w.Code, errorField(t, w)
}

func doResetPassword(t *testing.T, s *Server, name string) (int, string, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users/"+name+"/reset-password", nil)
	req.SetPathValue("username", name)
	req.Header.Set("X-Sharko-User", "admin")
	req.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	s.handleResetPassword(w, req)
	return w.Code, errorField(t, w), w.Body.String()
}

// Updating a user: a storage failure is 500, an unknown user is 404 and an
// unknown role is 400.
func TestHandleUpdateUser_StorageFailureIs500(t *testing.T) {
	st, cs := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	if code, msg := doCreateUser(t, s, "dana"); code != http.StatusCreated {
		t.Fatalf("create: %d %q", code, msg)
	}
	failUpdates(cs, "configmaps")

	code, msg := doUpdateUser(t, s, "dana", `{"role":"operator"}`)
	if code != http.StatusInternalServerError {
		t.Errorf("a storage failure must be 500, got %d (%q)", code, msg)
	}
	const want = "Sharko could not save the changes to this user. " + userStoreNotAllowed
	if msg != want {
		t.Errorf("error = %q, want %q", msg, want)
	}
	assertNoUserStoreWords(t, msg)
}

func TestHandleUpdateUser_NotFoundIs404(t *testing.T) {
	st, _ := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	code, msg := doUpdateUser(t, s, "nobody", `{"role":"viewer"}`)
	if code != http.StatusNotFound {
		t.Errorf("an unknown user must be 404, got %d", code)
	}
	if msg != `user "nobody" not found` {
		t.Errorf("error = %q", msg)
	}
}

func TestHandleUpdateUser_BadRoleIs400(t *testing.T) {
	st, _ := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	if code, msg := doCreateUser(t, s, "dana"); code != http.StatusCreated {
		t.Fatalf("create: %d %q", code, msg)
	}
	code, msg := doUpdateUser(t, s, "dana", `{"role":"boss"}`)
	if code != http.StatusBadRequest {
		t.Errorf("an unknown role must be 400, got %d", code)
	}
	if msg != "role must be admin, operator, or viewer" {
		t.Errorf("error = %q", msg)
	}
}

// Resetting a password: a storage failure is 500, an unknown user is 404,
// and the answer to a failure carries no password or hash.
func TestHandleResetPassword_StorageFailureIs500(t *testing.T) {
	st, cs := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	if code, msg := doCreateUser(t, s, "dana"); code != http.StatusCreated {
		t.Fatalf("create: %d %q", code, msg)
	}
	failUpdates(cs, "secrets")

	code, msg, body := doResetPassword(t, s, "dana")
	if code != http.StatusInternalServerError {
		t.Errorf("a storage failure must be 500, got %d (%q)", code, msg)
	}
	// AUTH-11: a plain sentence, not the store's text.
	const want = `The password of "dana" was not reset. Nothing was changed. Try again.`
	if msg != want {
		t.Errorf("error = %q, want %q", msg, want)
	}
	if strings.Contains(msg, "updating Secret") {
		t.Errorf("the answer still carries the store's text: %q", msg)
	}
	if strings.Contains(body, "temp_password") || strings.Contains(body, "$2a$") {
		t.Errorf("a failed reset answer holds a password or hash: %s", body)
	}
}

func TestHandleResetPassword_NotFoundIs404(t *testing.T) {
	st, _ := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	code, msg, _ := doResetPassword(t, s, "nobody")
	if code != http.StatusNotFound {
		t.Errorf("an unknown user must be 404, got %d", code)
	}
	if msg != `user "nobody" not found` {
		t.Errorf("error = %q", msg)
	}
}

func doUpdatePassword(t *testing.T, s *Server, user, current, next string) (int, string, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"current_password": current, "new_password": next})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/update-password", bytes.NewReader(body))
	req.Header.Set("X-Sharko-User", user)
	req.Header.Set("X-Sharko-Role", "viewer")
	w := httptest.NewRecorder()
	s.handleUpdatePassword(w, req)
	return w.Code, errorField(t, w), w.Body.String()
}

// Changing your own password (L14): a storage failure is 500, a wrong current
// password is 401, a too-short new password is 400. The status is picked by
// error type, so these hold even if the storage error's words change.
func TestHandleUpdatePassword_StorageFailureIs500(t *testing.T) {
	st, cs := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	pass, err := st.CreateUser("dana", "viewer")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	failUpdates(cs, "secrets")

	const next = "a-brand-new-password-1"
	code, msg, body := doUpdatePassword(t, s, "dana", pass, next)
	if code != http.StatusInternalServerError {
		t.Errorf("a storage failure must be 500, got %d (%q)", code, msg)
	}
	const want = "Sharko could not save the new password. " + userStoreNotAllowed
	if msg != want {
		t.Errorf("error = %q, want %q", msg, want)
	}
	assertNoUserStoreWords(t, body)
	if strings.Contains(body, next) || strings.Contains(body, pass) || strings.Contains(body, "$2a$") {
		t.Errorf("a failed password change answer holds a password or hash: %s", body)
	}
}

// A storage error whose words happen to say "incorrect" or "at least" must
// still be 500. The old handler looked for those words in the error text.
func TestHandleUpdatePassword_StorageErrorWordsDoNotPickTheStatus(t *testing.T) {
	st, cs := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	pass, err := st.CreateUser("dana", "viewer")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	cs.PrependReactor("update", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("disk quota incorrect, needs at least 1 GB")
	})
	code, msg, _ := doUpdatePassword(t, s, "dana", pass, "a-brand-new-password-1")
	if code != http.StatusInternalServerError {
		t.Errorf("a storage failure must be 500 whatever its words, got %d (%q)", code, msg)
	}
}

func TestHandleUpdatePassword_WrongCurrentIs401(t *testing.T) {
	st, _ := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	if _, err := st.CreateUser("dana", "viewer"); err != nil {
		t.Fatalf("create: %v", err)
	}
	code, msg, _ := doUpdatePassword(t, s, "dana", "not-the-password", "a-brand-new-password-1")
	if code != http.StatusUnauthorized {
		t.Errorf("a wrong current password must be 401, got %d", code)
	}
	if msg != "current password is incorrect" {
		t.Errorf("error = %q", msg)
	}
}

func TestHandleUpdatePassword_ShortNewPasswordIs400(t *testing.T) {
	st, _ := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	pass, err := st.CreateUser("dana", "viewer")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	code, msg, _ := doUpdatePassword(t, s, "dana", pass, "short")
	if code != http.StatusBadRequest {
		t.Errorf("a too-short new password must be 400, got %d", code)
	}
	if msg != "new password must be at least 12 characters" {
		t.Errorf("error = %q", msg)
	}
}
