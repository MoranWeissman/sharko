package api

// A catalog.yaml that is in the repo but blank gets ONE sentence and a 422
// empty_catalog_file at every door that reads it (UPGRADES-3, PRE-UP-8).

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
)

const wantBlankCatalogAnswer = "catalog.yaml is in your repo but has nothing in it — it needs the two header lines first: apiVersion: sharko.dev/v1 and kind: AddonCatalog. Delete the file if you meant to start from scratch; Sharko treats a missing catalog.yaml as an empty catalog."

func assertBlankCatalogResponse(t *testing.T, door string, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("%s: status = %d, want 422 (body=%s)", door, w.Code, w.Body.String())
	}
	msg, code, _ := decodeErrorBody(t, w)
	if code != CodeEmptyCatalogFile {
		t.Errorf("%s: code = %q, want %q", door, code, CodeEmptyCatalogFile)
	}
	if msg != wantBlankCatalogAnswer {
		t.Errorf("%s: message =\n  %q\nwant\n  %q", door, msg, wantBlankCatalogAnswer)
	}
	for _, old := range []string{"reading catalog.yaml:", "catalog.yaml is empty:", "loading the catalog:"} {
		if strings.Contains(msg, old) {
			t.Errorf("%s: the answer still carries %q: %q", door, old, msg)
		}
	}
}

func TestBlankCatalog_UpgradeRoutes_Answer422WithOneSentence(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		body map[string]interface{}
	}{
		{"one cluster, dry run", "/api/v1/addons/podinfo/upgrade", map[string]interface{}{"version": "6.8.0", "cluster": "spoke-1", "dry_run": true}},
		{"one cluster", "/api/v1/addons/podinfo/upgrade", map[string]interface{}{"version": "6.8.0", "cluster": "spoke-1"}},
		{"all clusters", "/api/v1/addons/podinfo/upgrade", map[string]interface{}{"version": "6.8.0"}},
		{"chosen clusters", "/api/v1/addons/podinfo/upgrade-clusters", map[string]interface{}{"version": "6.8.0", "clusters": []string{"spoke-1"}, "yes": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, git := newUpgradeWalkServer(t)
			git.files[config.AddonCatalogPath] = []byte("\n")
			w := postUpgrade(t, srv, tc.path, "operator", tc.body)
			assertBlankCatalogResponse(t, tc.name, w)
			if len(git.prs) != 0 {
				t.Errorf("no pull request may be opened, got %v", git.prs)
			}
		})
	}
}

func TestBlankCatalog_ReadRoutes_Answer422WithOneSentence(t *testing.T) {
	for _, path := range []string{
		"/api/v1/catalog/addons",
		"/api/v1/catalog/addons/podinfo",
		"/api/v1/addons/podinfo/changelog",
	} {
		t.Run(path, func(t *testing.T) {
			srv, git := newUpgradeWalkServer(t)
			srv.SetCatalog(testCatalog(t))
			git.files[config.AddonCatalogPath] = []byte("\n")
			req := httptest.NewRequest(http.MethodGet, path, nil)
			withRole(req, "viewer")
			w := httptest.NewRecorder()
			NewRouter(srv, nil).ServeHTTP(w, req)
			assertBlankCatalogResponse(t, path, w)
		})
	}
}
