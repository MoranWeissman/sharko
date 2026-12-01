package api

// lo21_reset_keys_test.go — LO-21: an admin password reset used to leave the
// user's API keys working. A reset now revokes them too, unless the admin
// says to keep them ("revoke_api_keys": false).

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/auth"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func lo21Reset(t *testing.T, s *Server, name, body string) (int, map[string]interface{}) {
	t.Helper()
	var rdr *bytes.Reader
	if body == "" {
		rdr = bytes.NewReader(nil)
	} else {
		rdr = bytes.NewReader([]byte(body))
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users/"+name+"/reset-password", rdr)
	req.SetPathValue("username", name)
	req.Header.Set("X-Sharko-User", "admin")
	req.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	s.handleResetPassword(w, req)
	var out map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func lo21Revoked(t *testing.T, out map[string]interface{}) []string {
	t.Helper()
	raw, ok := out["revoked_api_keys"].([]interface{})
	if !ok {
		t.Fatalf("revoked_api_keys missing or not a list: %v", out["revoked_api_keys"])
	}
	names := make([]string, 0, len(raw))
	for _, n := range raw {
		names = append(names, n.(string))
	}
	return names
}

func TestLO21_ResetRevokesTheKeysWhenNothingIsSaid(t *testing.T) {
	s, st, _, key := lo22Setup(t)

	code, out := lo21Reset(t, s, "dana", "")
	if code != http.StatusOK {
		t.Fatalf("reset: %d %v", code, out)
	}
	if got := lo21Revoked(t, out); len(got) != 1 || got[0] != "dana-key" {
		t.Errorf("revoked_api_keys = %v, want [dana-key]", got)
	}
	if out["temp_password"] == "" || out["temp_password"] == nil {
		t.Error("no temporary password in the answer")
	}
	if _, _, err := st.AuthenticateToken(key); err == nil {
		t.Fatal("the user's API key still works after a password reset")
	}
}

func TestLO21_ResetRevokesTheKeysWhenAskedTo(t *testing.T) {
	s, st, _, key := lo22Setup(t)
	code, out := lo21Reset(t, s, "dana", `{"revoke_api_keys": true}`)
	if code != http.StatusOK {
		t.Fatalf("reset: %d %v", code, out)
	}
	if _, _, err := st.AuthenticateToken(key); err == nil {
		t.Fatal("the user's API key still works after a reset that was asked to revoke it")
	}
}

func TestLO21_ResetCanKeepTheKeys(t *testing.T) {
	s, st, _, key := lo22Setup(t)

	code, out := lo21Reset(t, s, "dana", `{"revoke_api_keys": false}`)
	if code != http.StatusOK {
		t.Fatalf("reset: %d %v", code, out)
	}
	if got := lo21Revoked(t, out); len(got) != 0 {
		t.Errorf("revoked_api_keys = %v, want none", got)
	}
	if _, _, err := st.AuthenticateToken(key); err != nil {
		t.Errorf("the admin asked to keep the keys, but the key stopped working: %v", err)
	}
}

func TestLO21_KeysThatCannotBeRevokedStopTheReset(t *testing.T) {
	s, st, cs, key := lo22Setup(t)
	before, err := cs.CoreV1().Secrets("default").Get(context.Background(), "sharko-auth", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	oldHash := string(before.Data["dana.password"])
	failSecretUpdates(cs, auth.APITokensSecretName)

	code, out := lo21Reset(t, s, "dana", "")
	if code != http.StatusInternalServerError {
		t.Fatalf("keys that cannot be revoked must be 500, got %d (%v)", code, out)
	}
	const want = `The password of "dana" was not reset, because the API keys they created could not be revoked. Nothing was changed. Try again, or reset without revoking the keys.`
	if msg, _ := out["error"].(string); msg != want {
		t.Errorf("error = %q, want %q", msg, want)
	}
	if out["temp_password"] != nil {
		t.Error("a temporary password was handed out although nothing was changed")
	}
	after, err := cs.CoreV1().Secrets("default").Get(context.Background(), "sharko-auth", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(after.Data["dana.password"]) != oldHash {
		t.Error("the password was changed although the answer says nothing was changed")
	}
	if _, _, err := st.AuthenticateToken(key); err != nil {
		t.Errorf("nothing was changed, so the key must still work: %v", err)
	}
}

func TestLO21_BadBodyIs400(t *testing.T) {
	s, st, _, key := lo22Setup(t)
	code, out := lo21Reset(t, s, "dana", `{"revoke_api_keys": "maybe"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("a bad body must be 400, got %d (%v)", code, out)
	}
	if _, _, err := st.AuthenticateToken(key); err != nil {
		t.Errorf("a refused reset must not revoke the key: %v", err)
	}
}

func TestLO21_UnknownUserIs404AndRevokesNothing(t *testing.T) {
	s, st, _, key := lo22Setup(t)
	code, out := lo21Reset(t, s, "nobody", "")
	if code != http.StatusNotFound {
		t.Fatalf("unknown user must be 404, got %d (%v)", code, out)
	}
	if _, _, err := st.AuthenticateToken(key); err != nil {
		t.Errorf("a reset of another name revoked dana's key: %v", err)
	}
}

func TestLO21_SentenceExactText(t *testing.T) {
	const want = "The password of %q was not reset, because the API keys they created could not be revoked. Nothing was changed. Try again, or reset without revoking the keys."
	if PasswordNotResetKeysNotRevokedSentence != want {
		t.Errorf("PasswordNotResetKeysNotRevokedSentence = %q, want %q", PasswordNotResetKeysNotRevokedSentence, want)
	}
}
