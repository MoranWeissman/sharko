package api

// lo22_delete_user_keys_test.go — LO-22: a delete that stopped half way (the
// user list was written, the Secret was not) used to leave every API key the
// user made still working. The keys are now revoked before anything else, and
// when they cannot be revoked nothing is deleted.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/auth"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// failSecretUpdates makes every update of the named Secret fail. Other
// Secrets keep working.
func failSecretUpdates(cs *fake.Clientset, name string) {
	cs.PrependReactor("update", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		ua, ok := a.(k8stesting.UpdateAction)
		if !ok {
			return false, nil, nil
		}
		if sec, ok := ua.GetObject().(*corev1.Secret); ok && sec.Name == name {
			return true, nil, errors.New("storage is down")
		}
		return false, nil, nil
	})
}

func lo22Setup(t *testing.T) (*Server, *auth.Store, *fake.Clientset, string) {
	t.Helper()
	st, cs := newTestAuthStoreWithClient(t)
	if err := st.InitTokenPersistence(context.Background()); err != nil {
		t.Fatalf("InitTokenPersistence: %v", err)
	}
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	if code, msg := doCreateUser(t, s, "dana"); code != http.StatusCreated {
		t.Fatalf("create: %d %q", code, msg)
	}
	key, err := st.CreateTokenFor("dana", "dana-key", "viewer", 30)
	if err != nil {
		t.Fatalf("CreateTokenFor: %v", err)
	}
	if _, _, err := st.AuthenticateToken(key); err != nil {
		t.Fatalf("the key must work before the delete: %v", err)
	}
	return s, st, cs, key
}

func lo22Delete(t *testing.T, s *Server, name string) (int, map[string]interface{}) {
	t.Helper()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/users/"+name, nil)
	req.SetPathValue("username", name)
	req.Header.Set("X-Sharko-User", "admin")
	req.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	s.handleDeleteUser(w, req)
	var body map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body
}

func TestLO22_HalfFailedDeleteStillRevokesTheKeys(t *testing.T) {
	s, st, cs, key := lo22Setup(t)
	// The user list can be written, the user's own Secret cannot.
	failSecretUpdates(cs, "sharko-auth")

	code, body := lo22Delete(t, s, "dana")
	if code != http.StatusInternalServerError {
		t.Fatalf("a delete that stopped half way must be 500, got %d (%v)", code, body)
	}
	// AUTH-11: the answer is a plain sentence now, not the store's text.
	msg, _ := body["error"].(string)
	const want = `User "dana" was deleted and cannot log in any more, but their old password and any saved GitHub token could not be cleared. Nobody can use them, and a new user with this name starts without them. The API key they created, dana-key, was revoked. A revoked key stops working for good.`
	if msg != want {
		t.Errorf("error = %q\nwant    %q", msg, want)
	}
	if strings.Contains(msg, "was removed from the user list, but the password and GitHub token entries could not be taken out of the Secret") {
		t.Errorf("the answer still carries the store's text: %q", msg)
	}
	if _, _, err := st.AuthenticateToken(key); err == nil {
		t.Fatal("the deleted user's API key still works after a delete that stopped half way")
	}
	revoked, _ := body["revoked_api_keys"].([]interface{})
	if len(revoked) != 1 || revoked[0] != "dana-key" {
		t.Errorf("revoked_api_keys = %v, want [dana-key]", body["revoked_api_keys"])
	}
	// The revoke is saved, so it holds after a restart.
	sec, err := cs.CoreV1().Secrets("default").Get(context.Background(), auth.APITokensSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("reading the keys Secret: %v", err)
	}
	for _, v := range sec.Data {
		if strings.Contains(string(v), "dana-key") {
			t.Error("the revoked key is still in the saved keys")
		}
	}
}

func TestLO22_KeysThatCannotBeRevokedStopTheDelete(t *testing.T) {
	s, st, cs, key := lo22Setup(t)
	failSecretUpdates(cs, auth.APITokensSecretName)

	code, body := lo22Delete(t, s, "dana")
	if code != http.StatusInternalServerError {
		t.Fatalf("keys that cannot be revoked must be 500, got %d (%v)", code, body)
	}
	const want = `User "dana" was not deleted, because the API keys they created could not be revoked. Nothing was changed. Try again.`
	if msg, _ := body["error"].(string); msg != want {
		t.Errorf("error = %q, want %q", msg, want)
	}
	if st.GetUser("dana") == nil {
		t.Error("the user was deleted although the keys could not be revoked")
	}
	cm, err := cs.CoreV1().ConfigMaps("default").Get(context.Background(), "sharko-auth-users", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("reading the user list: %v", err)
	}
	if !strings.Contains(cm.Data["accounts"], "dana") {
		t.Error("the user was taken out of the saved user list although the keys could not be revoked")
	}
	if _, _, err := st.AuthenticateToken(key); err != nil {
		t.Errorf("nothing was changed, so the key must still work: %v", err)
	}
}

func TestLO22_SentenceExactText(t *testing.T) {
	const want = "User %q was not deleted, because the API keys they created could not be revoked. Nothing was changed. Try again."
	if UserNotDeletedKeysNotRevokedSentence != want {
		t.Errorf("UserNotDeletedKeysNotRevokedSentence = %q, want %q", UserNotDeletedKeysNotRevokedSentence, want)
	}
}
