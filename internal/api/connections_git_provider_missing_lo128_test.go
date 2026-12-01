package api

// LO-128: when the Git provider is missing, the API answers one clear
// sentence that names the three providers (github, azuredevops, gitea) —
// on a save and on a connection test — instead of "unsupported git host",
// "unsupported git provider: " with nothing after it, or a refusal about a
// different address.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/models"
)

const lo128ProviderMissing = "The Git provider is missing. Set it to one of the three Sharko works with: github, azuredevops or gitea."

// The words the new sentences replaced. None may come back.
var lo128OldWords = []string{
	"unsupported git host",
	"unsupported git provider",
	"git.provider is required",
	"Choose the Git provider (GitHub or Gitea)",
	"belongs to a different Git repository address",
}

func lo128NoOldWords(t *testing.T, body string) {
	t.Helper()
	for _, old := range lo128OldWords {
		if strings.Contains(body, old) {
			t.Errorf("the old words %q came back: %s", old, body)
		}
	}
}

// A save with a self-hosted (Gitea) address and no provider: 400 with the
// sentence that names the host and the three providers.
func TestCreateConnection_GiteaAddressNoProvider_NamesTheThreeProviders_LO128(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Name: "platform",
		Git:  models.GitRepoConfig{RepoURL: "https://gitea.example.test/acme/platform", Token: "git-token"},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", w.Code, w.Body.String())
	}
	var resp map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v; body = %s", err, w.Body.String())
	}
	const want = `Sharko cannot tell which Git provider runs at "gitea.example.test". Set the Git provider to one of the three Sharko works with: github, azuredevops or gitea. Then try again.`
	if resp["error"] != want {
		t.Errorf("error:\n got: %q\nwant: %q", resp["error"], want)
	}
	lo128NoOldWords(t, w.Body.String())
}

// Testing an edit of a saved Gitea connection with the provider left out:
// the answer is the provider sentence, not a refusal that says the saved
// token belongs to a different address. Nothing is contacted and the saved
// token goes nowhere.
func TestTestCredentials_SavedConnectionNoProvider_SaysProviderNotRefusal_LO128(t *testing.T) {
	own := newRecordingHost(t)
	srv := serverWithSavedConnection(t, own)

	rw := postTestCredentials(t, srv, "operator", models.CreateConnectionRequest{
		Name:   "platform",
		Git:    models.GitRepoConfig{RepoURL: own.URL + "/acme/platform"},
		Argocd: models.ArgocdConfig{ServerURL: own.URL, Namespace: "argocd"},
	})
	if rw.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rw.Code, rw.Body.String())
	}
	body := decodeTestBody(t, rw)
	const want = `Sharko cannot tell which Git provider runs at "127.0.0.1". Set the Git provider to one of the three Sharko works with: github, azuredevops or gitea. Then try again.`
	if got := body["git"]["message"]; got != want {
		t.Errorf("git.message:\n got: %v\nwant: %q", got, want)
	}
	if got := body["git"]["message_id"]; got != "gitHostNotRecognised" {
		t.Errorf("git.message_id = %v, want gitHostNotRecognised", got)
	}
	lo128NoOldWords(t, rw.Body.String())
	if own.hitCount() != 0 {
		t.Errorf("nothing should be contacted, got %d requests", own.hitCount())
	}
	if own.sawSecret(savedGitSecret) || own.sawSecret(savedArgocdSecret) {
		t.Errorf("a saved secret was sent")
	}
}

// A test with no provider and no address: the provider sentence, and the
// ArgoCD half is still tested on its own.
func TestTestCredentials_NoProviderNoAddress_SaysProviderMissing_LO128(t *testing.T) {
	argo := newRecordingHost(t)
	srv := newIsolatedTestServer(t)

	rw := postTestCredentials(t, srv, "operator", models.CreateConnectionRequest{
		Git:    models.GitRepoConfig{Owner: "acme", Repo: "platform", Token: "git-token"},
		Argocd: models.ArgocdConfig{ServerURL: argo.URL, Token: "argo-token", Namespace: "argocd"},
	})
	if rw.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rw.Code, rw.Body.String())
	}
	body := decodeTestBody(t, rw)
	if got := body["git"]["status"]; got != "error" {
		t.Errorf("git.status = %v, want error", got)
	}
	if got := body["git"]["message"]; got != lo128ProviderMissing {
		t.Errorf("git.message:\n got: %v\nwant: %q", got, lo128ProviderMissing)
	}
	if got := body["git"]["message_id"]; got != "gitProviderMissing" {
		t.Errorf("git.message_id = %v, want gitProviderMissing", got)
	}
	lo128NoOldWords(t, rw.Body.String())
	if got := body["argocd"]["status"]; got == "not_tested" {
		t.Errorf("ArgoCD does not depend on the Git provider and must still be tested")
	}
	if argo.hitCount() == 0 {
		t.Errorf("the ArgoCD server was never asked")
	}
}
