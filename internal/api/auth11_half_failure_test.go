package api

// auth11_half_failure_test.go — AUTH-11. A reset turns the user's API keys
// off first and then saves the new password. When the save failed, the
// answer was the store's own text ("updating Secret: ...") and nothing said
// the keys were already gone. A delete that stopped half way answered the
// same raw text. Both now answer a plain sentence that names the revoked
// keys; the error goes to the server log, found by the request id.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MoranWeissman/sharko/internal/logging"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// auth11FailUpdates makes updates of the named object of the given resource
// fail while *on is true.
func auth11FailUpdates(cs *fake.Clientset, resource, name string, on *atomic.Bool) {
	cs.PrependReactor("update", resource, func(a k8stesting.Action) (bool, runtime.Object, error) {
		if !on.Load() {
			return false, nil, nil
		}
		ua, ok := a.(k8stesting.UpdateAction)
		if !ok {
			return false, nil, nil
		}
		switch o := ua.GetObject().(type) {
		case *corev1.Secret:
			if o.Name == name {
				return true, nil, errors.New("storage is down")
			}
		case *corev1.ConfigMap:
			if o.Name == name {
				return true, nil, errors.New("storage is down")
			}
		}
		return false, nil, nil
	})
}

// auth11Call runs a reset or a delete with a request id on the answer, the
// way requestIDMiddleware sets it.
func auth11Call(t *testing.T, s *Server, method, name, body string) (int, map[string]interface{}) {
	t.Helper()
	path := "/api/v1/users/" + name
	if method == http.MethodPost {
		path += "/reset-password"
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.SetPathValue("username", name)
	req.Header.Set("X-Sharko-User", "admin")
	req.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	// What requestIDMiddleware does: the id on the context and the answer.
	w.Header().Set("X-Request-ID", "req-auth11")
	req = req.WithContext(logging.WithRequestID(req.Context(), "req-auth11"))
	if method == http.MethodPost {
		s.handleResetPassword(w, req)
	} else {
		s.handleDeleteUser(w, req)
	}
	var out map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// auth11NoRawText fails when the answer still carries the store's own words.
func auth11NoRawText(t *testing.T, msg string) {
	t.Helper()
	for _, raw := range []string{
		"updating Secret", "updating ConfigMap", "storage is down",
		"removing user", "was removed from the user list",
		"the password and GitHub token entries could not be taken out of the Secret",
	} {
		if strings.Contains(msg, raw) {
			t.Errorf("the answer still carries the store's text %q: %q", raw, msg)
		}
	}
}

func TestAUTH11_ResetThatStopsAfterTheKeysSaysTheKeysAreRevoked(t *testing.T) {
	s, st, cs, key := lo22Setup(t)
	var on atomic.Bool
	on.Store(true)
	auth11FailUpdates(cs, "secrets", "sharko-auth", &on)

	var code int
	var out map[string]interface{}
	logs := captureSlog(t, func() { code, out = auth11Call(t, s, http.MethodPost, "dana", "") })

	if code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (%v)", code, out)
	}
	const want = `The password of "dana" was not reset. Try again. The API key they created, dana-key, was revoked. A revoked key stops working for good.`
	msg, _ := out["error"].(string)
	if msg != want {
		t.Errorf("error = %q\nwant    %q", msg, want)
	}
	auth11NoRawText(t, msg)
	if got := lo21Revoked(t, out); len(got) != 1 || got[0] != "dana-key" {
		t.Errorf("revoked_api_keys = %v, want [dana-key]", got)
	}
	if out["request_id"] != "req-auth11" {
		t.Errorf("request_id = %v, want req-auth11", out["request_id"])
	}
	if out["temp_password"] != nil {
		t.Error("a temporary password was handed out although the reset did not happen")
	}
	if _, _, err := st.AuthenticateToken(key); err == nil {
		t.Error("the answer says the key was revoked, but it still works")
	}
	// The failure is in the server log, with the request id.
	for _, part := range []string{"a password reset stopped half way", `"username":"dana"`, "req-auth11"} {
		if !strings.Contains(logs, part) {
			t.Errorf("the server log does not carry %q:\n%s", part, logs)
		}
	}
}

func TestAUTH11_ResetThatKeptTheKeysSaysNothingChanged(t *testing.T) {
	s, st, cs, key := lo22Setup(t)
	var on atomic.Bool
	on.Store(true)
	auth11FailUpdates(cs, "secrets", "sharko-auth", &on)

	code, out := auth11Call(t, s, http.MethodPost, "dana", `{"revoke_api_keys": false}`)
	if code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (%v)", code, out)
	}
	const want = `The password of "dana" was not reset. Nothing was changed. Try again.`
	msg, _ := out["error"].(string)
	if msg != want {
		t.Errorf("error = %q\nwant    %q", msg, want)
	}
	auth11NoRawText(t, msg)
	if got := lo21Revoked(t, out); len(got) != 0 {
		t.Errorf("revoked_api_keys = %v, want none", got)
	}
	if _, _, err := st.AuthenticateToken(key); err != nil {
		t.Errorf("the keys were kept, so the key must still work: %v", err)
	}
}

func TestAUTH11_DeleteThatCouldNotTouchTheUserListNamesTheRevokedKeys(t *testing.T) {
	s, st, cs, key := lo22Setup(t)
	var on atomic.Bool
	on.Store(true)
	auth11FailUpdates(cs, "configmaps", "sharko-auth-users", &on)

	code, out := auth11Call(t, s, http.MethodDelete, "dana", "")
	if code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (%v)", code, out)
	}
	const want = `User "dana" was not deleted. Try again. The API key they created, dana-key, was revoked. A revoked key stops working for good.`
	msg, _ := out["error"].(string)
	if msg != want {
		t.Errorf("error = %q\nwant    %q", msg, want)
	}
	auth11NoRawText(t, msg)
	if out["request_id"] != "req-auth11" {
		t.Errorf("request_id = %v, want req-auth11", out["request_id"])
	}
	if st.GetUser("dana") == nil {
		t.Error("the answer says the user was not deleted, but the user is gone")
	}
	if _, _, err := st.AuthenticateToken(key); err == nil {
		t.Error("the answer says the key was revoked, but it still works")
	}
}

func TestAUTH11_DeleteThatLeftThePasswordBehindSaysTheUserIsGone(t *testing.T) {
	s, st, cs, _ := lo22Setup(t)
	const encKey = "auth11-test-encryption-key-32byt"
	if err := st.SetUserGitHubToken("dana", "old-dana-github-token", encKey); err != nil {
		t.Fatalf("SetUserGitHubToken: %v", err)
	}
	var on atomic.Bool
	on.Store(true)
	auth11FailUpdates(cs, "secrets", "sharko-auth", &on)

	code, out := auth11Call(t, s, http.MethodDelete, "dana", "")
	if code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (%v)", code, out)
	}
	const want = `User "dana" was deleted and cannot log in any more, but their old password and any saved GitHub token could not be cleared. Nobody can use them, and a new user with this name starts without them. The API key they created, dana-key, was revoked. A revoked key stops working for good.`
	msg, _ := out["error"].(string)
	if msg != want {
		t.Errorf("error = %q\nwant    %q", msg, want)
	}
	auth11NoRawText(t, msg)
	if st.GetUser("dana") != nil {
		t.Fatal("the answer says the user was deleted, but the user is still there")
	}
	sec, err := cs.CoreV1().Secrets("default").Get(context.Background(), "sharko-auth", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sec.Data["dana.github_token"]; !ok {
		t.Fatal("test setup: the old GitHub token should still be in the Secret after this delete")
	}

	// A login reads the Secret again, so the old token is back in memory
	// under a name with no user.
	_ = st.ValidateCredentials("someone", "anything")

	// The sentence promises a new user with this name starts without them.
	on.Store(false)
	if code, msg := doCreateUser(t, s, "dana"); code != http.StatusCreated {
		t.Fatalf("create dana again: %d %q", code, msg)
	}
	// While the Secret cannot be read, a token lookup uses what Sharko holds
	// in memory: the old token must be gone from there too.
	var readsFail atomic.Bool
	readsFail.Store(true)
	cs.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		if readsFail.Load() {
			return true, nil, errors.New("storage is down")
		}
		return false, nil, nil
	})
	if st.HasUserGitHubToken("dana") {
		t.Error("the new dana got the old dana's GitHub token (from memory)")
	}
	readsFail.Store(false)
	if st.HasUserGitHubToken("dana") {
		t.Error("the new dana got the old dana's GitHub token")
	}
	sec, err = cs.CoreV1().Secrets("default").Get(context.Background(), "sharko-auth", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sec.Data["dana.github_token"]; ok {
		t.Error("the old dana's GitHub token is still saved for the new dana")
	}
	// A login reads the Secret again: still no token.
	if st.ValidateCredentials("dana", "wrong") || st.HasUserGitHubToken("dana") {
		t.Error("after a reload the new dana has the old dana's GitHub token")
	}
}

func TestAUTH11_SentencesExactText(t *testing.T) {
	pins := map[string]string{
		PasswordNotResetSentence:            "The password of %q was not reset. Nothing was changed. Try again.",
		PasswordNotResetKeysRevokedSentence: "The password of %q was not reset. Try again.",
		UserNotDeletedSentence:              "User %q was not deleted. Nothing was changed. Try again.",
		UserNotDeletedKeysRevokedSentence:   "User %q was not deleted. Try again.",
		UserDeletedEntriesLeftSentence:      "User %q was deleted and cannot log in any more, but their old password and any saved GitHub token could not be cleared. Nobody can use them, and a new user with this name starts without them.",
	}
	for got, want := range pins {
		if got != want {
			t.Errorf("sentence = %q, want %q", got, want)
		}
	}
	if got := revokedKeysNote(nil); got != "" {
		t.Errorf("no keys: %q, want nothing", got)
	}
	if got, want := revokedKeysNote([]string{"ci-key", "laptop"}), " The API keys they created were revoked: ci-key, laptop. A revoked key stops working for good."; got != want {
		t.Errorf("two keys: %q, want %q", got, want)
	}
}
