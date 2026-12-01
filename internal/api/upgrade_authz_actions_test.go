package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/authz"
)

// PRE-AUTH-8: the upgrade check and its AI summary run through named actions
// in the role table. Any logged-in user may still run them, so a viewer gets
// past the role check (and then a 400 for the empty request).
func TestUpgradeAnalysis_HasNamedViewerActions(t *testing.T) {
	for _, action := range []string{"upgrade.check", "upgrade.ai-summary"} {
		got, ok := authz.ActionRequirements[action]
		if !ok {
			t.Fatalf("%s is not in the role table", action)
		}
		if got != authz.RoleViewer {
			t.Errorf("%s needs %q, want %q (it only reads)", action, got, authz.RoleViewer)
		}
	}

	srv := newTestServer()
	for _, tc := range []struct {
		path string
		h    http.HandlerFunc
	}{
		{"/api/v1/upgrade/check", srv.handleCheckUpgrade},
		{"/api/v1/upgrade/ai-summary", srv.handleGetAISummary},
	} {
		r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(`{}`))
		r.Header.Set("X-Sharko-User", "vera")
		r.Header.Set("X-Sharko-Role", "viewer")
		w := httptest.NewRecorder()
		tc.h(w, r)
		if w.Code != http.StatusBadRequest {
			t.Errorf("POST %s as a viewer with an empty request answered %d, want 400 (past the role check): %s",
				tc.path, w.Code, w.Body.String())
		}
	}
}
