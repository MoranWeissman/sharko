package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/argocd"
)

// messageFor returns the sentence a connection test failure actually puts on
// the wire, read out of the real response body.
//
// It goes through connectionErrorFields rather than a formatter of its own
// because that is the production path — story P2c retired the separate
// plainConnectionError entry point, so there is now exactly one way for a
// failure to become words and these tests take it.
func messageFor(kind connectionKind, err error) string {
	msg, _ := connectionErrorFields(kind, err)["message"].(string)
	return msg
}

func TestPlainConnectionError(t *testing.T) {
	tests := []struct {
		name     string
		kind     connectionKind
		err      error
		wantNone bool
	}{
		{name: "nil error returns empty", kind: connectionKindGit, err: nil, wantNone: true},
		{name: "git network failure", kind: connectionKindGit, err: errors.New("dial tcp 1.2.3.4:443: connect: connection refused")},
		{name: "git auth failure", kind: connectionKindGit, err: errors.New("401 unauthorized")},
		{name: "argocd forbidden", kind: connectionKindArgoCD, err: errors.New("403 forbidden")},
		{name: "vault unknown failure", kind: connectionKindVault, err: errors.New("some AWS SDK internal error XYZ123")},
		{name: "unrecognized kind falls back to generic wording", kind: connectionKind("mystery"), err: errors.New("boom")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := messageFor(tt.kind, tt.err)
			if tt.wantNone {
				if got != "" {
					t.Fatalf("expected empty message for nil error, got %q", got)
				}
				return
			}
			if got == "" {
				t.Fatal("expected a non-empty plain message")
			}
			// The whole point: raw Go/SDK error text must never leak through.
			if strings.Contains(got, tt.err.Error()) {
				t.Fatalf("plain message leaked the raw error text: %q", got)
			}
			if !strings.HasPrefix(got, "Sharko can't reach") && !strings.HasPrefix(got, "Sharko can") && !strings.HasPrefix(got, "ArgoCD ") {
				t.Fatalf("expected message to open in plain first-person Sharko voice, got %q", got)
			}
		})
	}
}

// TestPlainConnectionError_KindAwareAuthHint — review findings r1, M9.
// verify.Hint's ERR_AUTH wording ("regenerate the kubeconfig/token") is
// written for cluster-registration credentials. A Git or secrets-provider
// connection test must never tell the operator to regenerate a kubeconfig —
// that's the wrong credential entirely.
func TestPlainConnectionError_KindAwareAuthHint(t *testing.T) {
	authErr := errors.New("401 unauthorized")

	gitMsg := messageFor(connectionKindGit, authErr)
	if strings.Contains(gitMsg, "kubeconfig") {
		t.Errorf("git auth message must not mention kubeconfig, got %q", gitMsg)
	}
	if !strings.Contains(gitMsg, "Git token") {
		t.Errorf("git auth message should point at the Git token/PAT, got %q", gitMsg)
	}

	vaultMsg := messageFor(connectionKindVault, authErr)
	if strings.Contains(vaultMsg, "kubeconfig") {
		t.Errorf("vault auth message must not mention kubeconfig, got %q", vaultMsg)
	}
	if !strings.Contains(vaultMsg, "secrets-provider credentials") && !strings.Contains(vaultMsg, "secrets store") {
		t.Errorf("vault auth message should point at the secrets-provider credentials, got %q", vaultMsg)
	}
}

// TestConnectionErrorFields_KindAwareAuthHint checks the hint FIELD (not just
// the message) that connectionErrorFields returns — this is the second copy
// of the cluster-flavored wording (via shapeError), which needed its own
// override (review findings r1, M9).
func TestConnectionErrorFields_KindAwareAuthHint(t *testing.T) {
	authErr := errors.New("401 unauthorized")

	gitBody := connectionErrorFields(connectionKindGit, authErr)
	gitHint, _ := gitBody["hint"].(string)
	if strings.Contains(gitHint, "kubeconfig") {
		t.Errorf("git hint field must not mention kubeconfig, got %q", gitHint)
	}
	if !strings.Contains(gitHint, "Git token") {
		t.Errorf("git hint field should point at the Git token/PAT, got %q", gitHint)
	}

	vaultBody := connectionErrorFields(connectionKindVault, authErr)
	vaultHint, _ := vaultBody["hint"].(string)
	if strings.Contains(vaultHint, "kubeconfig") {
		t.Errorf("vault hint field must not mention kubeconfig, got %q", vaultHint)
	}
	if !strings.Contains(vaultHint, "secrets-provider credentials") {
		t.Errorf("vault hint field should point at the secrets-provider credentials, got %q", vaultHint)
	}
}

// TestConnectionErrorFields_ArgocdAuthFailure_OwnSentence — F2 C: an ArgoCD
// token ArgoCD refuses is told in one whole sentence (so no hint half) and
// never in the cluster's kubeconfig words.
func TestConnectionErrorFields_ArgocdAuthFailure_OwnSentence(t *testing.T) {
	err := fmt.Errorf("checking token: %w", argocd.ErrTokenInvalid)
	body := connectionErrorFields(connectionKindArgoCD, err)
	const want = "ArgoCD did not accept Sharko's token. Make a new token for the sharko account in ArgoCD and paste it here."
	if got, _ := body["message"].(string); got != want {
		t.Errorf("message = %q, want exactly %q", got, want)
	}
	if hint, _ := body["hint"].(string); hint != "" {
		t.Errorf("a whole sentence has no hint half, got %q", hint)
	}
	if body["code"] != "ERR_AUTH" {
		t.Errorf("code = %v, want ERR_AUTH", body["code"])
	}
	if strings.Contains(fmt.Sprint(body), "kubeconfig") {
		t.Errorf("ArgoCD answer must not talk about a kubeconfig: %v", body)
	}
}
