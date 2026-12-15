package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestListCatalogAddons_SaysWhileSignaturesAreChecked: the signature check
// runs in the background after startup, so the list must say when it is
// still going. Without this the "Signed only" filter shows a count that is
// still going up as if it were final (RC-420, finding 1).
//
// Break-test: drop SignaturesChecking from the response and the first
// assertion fails (the field is missing and decodes as false).
func TestListCatalogAddons_SaysWhileSignaturesAreChecked(t *testing.T) {
	cat := testCatalog(t)
	srv := serverWithCatalog(t, cat)

	get := func() (raw string, checking bool) {
		t.Helper()
		rw := httptest.NewRecorder()
		srv.handleListCatalogAddons(rw, httptest.NewRequest(http.MethodGet, "/api/v1/marketplace/addons", nil))
		if rw.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rw.Code)
		}
		var body catalogListResponse
		if err := json.Unmarshal(rw.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return rw.Body.String(), body.SignaturesChecking
	}

	cat.SetSignaturesChecking(true)
	if _, checking := get(); !checking {
		t.Fatal("signatures_checking = false while the check is still running")
	}
	cat.SetSignaturesChecking(false)
	raw, checking := get()
	if checking {
		t.Fatal("signatures_checking = true after the check ended")
	}
	// The key is always there, so a client never has to guess.
	if !strings.Contains(raw, `"signatures_checking":false`) {
		t.Fatalf("response has no signatures_checking key: %s", raw)
	}
}
