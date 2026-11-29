package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// LO-73: sentences say "the server log for this request id", so a failed
// call must hand the id over in its body.
func TestServerFailuresCarryTheRequestID(t *testing.T) {
	h := requestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/server":
			writeServerError(w, http.StatusInternalServerError, "x", errors.New("boom"))
		case "/plain500":
			writeError(w, http.StatusInternalServerError, "went wrong")
		case "/shaped":
			writeErrorWithCause(w, http.StatusBadGateway, "bad gateway", errors.New("boom"))
		default:
			writeError(w, http.StatusBadRequest, "bad input")
		}
	}))
	for _, path := range []string{"/server", "/plain500", "/shaped"} {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("X-Request-ID", "req-abc123")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		var body map[string]string
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["request_id"] != "req-abc123" {
			t.Errorf("%s: request_id = %q, want req-abc123 (body %v)", path, body["request_id"], body)
		}
	}
	// A refusal the person can fix has no log to look in, so no id.
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/other", nil))
	var body map[string]string
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if _, ok := body["request_id"]; ok {
		t.Errorf("a 400 should not carry a request id: %v", body)
	}
}
