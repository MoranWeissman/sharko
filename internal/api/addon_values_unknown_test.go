package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// Opening the values of an add-on that does not exist used to answer 500.
// It is a plain "no such thing": 404, with the name in the sentence.
func TestAddonValues_UnknownAddonIs404(t *testing.T) {
	files := map[string][]byte{orchestrator.BootstrapRootAppPath: []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\n")}
	srv := serverWithGitOverride(t, newAnnotateV4Git(files))
	srv.SetCatalog(testCatalog(t))
	router := NewRouter(srv, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/addons/not-a-real-addon/values", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("values of an unknown add-on: %d %s, want 404", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if body["error"] != "no add-on called not-a-real-addon" {
		t.Errorf("error = %q, want %q", body["error"], "no add-on called not-a-real-addon")
	}
}
