package api

// LO-36 (epic no-leftovers): the person's name must travel from the request
// down to the tracked pull request.

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
)

func TestGitProviderForTier_CarriesTheUserName(t *testing.T) {
	srv, _, _ := secretPathTestServer(t, newSecretPathFakeGP(nil))
	r := httptest.NewRequest(http.MethodPost, "/api/v1/clusters", nil)
	r.Header.Set("X-Sharko-User", "alice")
	ctx, _, _, err := srv.GitProviderForTier(r.Context(), r, audit.Tier1)
	if err != nil {
		t.Fatalf("GitProviderForTier: %v", err)
	}
	if got := audit.ActorFromContext(ctx); got != "alice" {
		t.Errorf("actor = %q, want alice", got)
	}

	anon := httptest.NewRequest(http.MethodPost, "/api/v1/clusters", nil)
	ctx2, _, _, err := srv.GitProviderForTier(anon.Context(), anon, audit.Tier1)
	if err != nil {
		t.Fatalf("GitProviderForTier anon: %v", err)
	}
	if got := audit.ActorFromContext(ctx2); got != "" {
		t.Errorf("actor for an unknown caller = %q, want empty", got)
	}
}
