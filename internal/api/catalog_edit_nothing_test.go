package api

// PRE-UP-9: PATCH /api/v1/catalog/addons/{name} that asks for what the entry
// already has answers 400 nothing_to_change with one sentence and opens no
// pull request. It used to open one with no change in it.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

func patchCatalogEntry(t *testing.T, srv *Server, name string, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/catalog/addons/"+name, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	withRole(req, "operator")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)
	return w
}

func TestEditCatalogEntryRoute_NothingChanges_Is400NothingToChange(t *testing.T) {
	for _, tc := range []struct {
		name string
		body map[string]interface{}
	}{
		{"same version", map[string]interface{}{"version": "6.7.1"}},
		{"same version, dry run", map[string]interface{}{"version": "6.7.1", "dry_run": true}},
		{"same namespace", map[string]interface{}{"namespace": "podinfo"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, git := newUpgradeWalkServer(t)
			before := string(git.files[config.AddonCatalogPath])
			w := patchCatalogEntry(t, srv, "podinfo", tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body=%s)", w.Code, w.Body.String())
			}
			msg, code, _ := decodeErrorBody(t, w)
			if code != CodeNothingToChange {
				t.Errorf("code = %q, want %q", code, CodeNothingToChange)
			}
			want := "Your catalog already has podinfo set this way. Nothing to change, and no pull request was opened."
			if msg != want || msg != orchestrator.CatalogEditNothingToChangeMessage("podinfo") {
				t.Errorf("message =\n  %q\nwant\n  %q", msg, want)
			}
			if len(git.prs) != 0 {
				t.Errorf("no pull request may be opened, got %v", git.prs)
			}
			if got := string(git.files[config.AddonCatalogPath]); got != before {
				t.Errorf("catalog.yaml must be untouched, got:\n%s", got)
			}
		})
	}
}

// A real change still opens one pull request.
func TestEditCatalogEntryRoute_RealChange_StillOpensPullRequest(t *testing.T) {
	srv, git := newUpgradeWalkServer(t)
	w := patchCatalogEntry(t, srv, "podinfo", map[string]interface{}{"version": "6.8.0"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	if len(git.prs) != 1 {
		t.Errorf("want one pull request, got %v", git.prs)
	}
	if got := git.catalogVersion(t, "podinfo"); got != "6.8.0" {
		t.Errorf("catalog version = %q, want 6.8.0", got)
	}
}
