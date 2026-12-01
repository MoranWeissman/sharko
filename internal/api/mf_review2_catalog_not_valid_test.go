package api

// MF review 2, finding 10: turning an add-on on for a v4 cluster with a
// catalog.yaml that Git gives back but that is not valid said Sharko
// "could not read" the file from the main branch. It now says the file is
// not valid. The status stays 502.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

func TestEnableAddonV4_CatalogNotValid_SaysTheFileIsNotValid(t *testing.T) {
	srv, git := newUpgradeWalkServer(t)
	git.files[config.AddonCatalogPath] = []byte("apiVersion: sharko.dev/v1\nkind: AddonCatalog\naddons: [unclosed\n")

	raw, _ := json.Marshal(map[string]interface{}{"yes": true})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/v4/clusters/spoke-1/addons/podinfo", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	withRole(req, "admin")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %s", w.Code, w.Body.String())
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v: %s", err, w.Body.String())
	}
	const want = "The add-on catalog catalog.yaml in Git is not valid. Fix the file, then try again."
	if body.Error != want {
		t.Errorf("error =\n  %q\nwant\n  %q", body.Error, want)
	}
	if want != orchestrator.CatalogNotValidError(config.AddonCatalogPath) {
		t.Errorf("CatalogNotValidError changed: %q", orchestrator.CatalogNotValidError(config.AddonCatalogPath))
	}
	for _, banned := range []string{"could not read the add-on catalog", "yaml:", "unclosed", "reading catalog.yaml"} {
		if strings.Contains(w.Body.String(), banned) {
			t.Errorf("the answer carries %q: %s", banned, w.Body.String())
		}
	}
}
