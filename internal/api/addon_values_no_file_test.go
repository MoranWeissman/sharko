package api

// PRE-UP-3: an add-on that is in the catalog but has no global values file
// used to answer 500 on GET /addons/{name}/values, and the add-on page asks
// for it on every add-on. No file is normal: the answer is empty values.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
)

func getAddonValues(t *testing.T, srv *Server, name string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/addons/"+name+"/values", nil)
	withRole(req, "viewer")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)
	return w
}

func TestAddonValues_InCatalogWithNoValuesFile_IsEmpty(t *testing.T) {
	srv, git := newUpgradeWalkServer(t)
	srv.SetCatalog(testCatalog(t))
	delete(git.files, "values/global/podinfo.yaml")

	w := getAddonValues(t, srv, "podinfo")
	if w.Code != http.StatusOK {
		t.Fatalf("an add-on in the catalog with no values file: %d %s, want 200", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if body["addon_name"] != "podinfo" {
		t.Errorf("addon_name = %v, want podinfo", body["addon_name"])
	}
	if v, ok := body["values_yaml"]; !ok || v != "" {
		t.Errorf("values_yaml = %v (present %v), want an empty string", v, ok)
	}
}

// Still a 404 for a name that is not in the catalog at all.
func TestAddonValues_NotInCatalogWithNoValuesFile_Is404(t *testing.T) {
	srv, _ := newUpgradeWalkServer(t)
	srv.SetCatalog(testCatalog(t))

	w := getAddonValues(t, srv, "not-a-real-addon")
	if w.Code != http.StatusNotFound {
		t.Fatalf("an unknown add-on: %d %s, want 404", w.Code, w.Body.String())
	}
	if msg, _, _ := decodeErrorBody(t, w); msg != "no add-on called not-a-real-addon" {
		t.Errorf("message = %q", msg)
	}
}

// A blank catalog.yaml cannot say whether the add-on exists, so it gets the
// one blank-catalog sentence, not a 500.
func TestAddonValues_BlankCatalogWithNoValuesFile_Is422(t *testing.T) {
	srv, git := newUpgradeWalkServer(t)
	srv.SetCatalog(testCatalog(t))
	delete(git.files, "values/global/podinfo.yaml")
	git.files[config.AddonCatalogPath] = []byte("\n")

	assertBlankCatalogResponse(t, "values of an add-on", getAddonValues(t, srv, "podinfo"))
}
