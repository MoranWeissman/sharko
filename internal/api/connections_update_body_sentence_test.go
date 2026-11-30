package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Saving a connection reads the body twice: once as raw JSON, to see which
// provider keys were really sent (LO-101), and once into the request. Both
// reads must answer a bad body with the plain sentence from LO-81, never the
// old "invalid request body" and never Go's own error words.
func TestUpdateConnection_BadBodyGetsThePlainSentence_LO81(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	cases := []struct {
		name string
		body string
		want string
	}{
		// The first read fails: the body is not JSON at all.
		{"not JSON", "{nope", "request body is not valid JSON"},
		{"empty", "", "request body is empty: send a JSON body"},
		// The first read works (it is JSON); the second read fails.
		{"wrong kind of value", `{"name": 5}`, `the "name" field in the request body has the wrong kind of value: Sharko needs text there and found a number`},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/connections/patch-handler-test", strings.NewReader(c.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (body=%s)", c.name, w.Code, w.Body.String())
		}
		var got struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s: answer is not JSON: %v (body=%s)", c.name, err, w.Body.String())
		}
		if got.Error != c.want {
			t.Errorf("%s: error = %q, want %q", c.name, got.Error, c.want)
		}
		for _, banned := range []string{"invalid request body", "json:", "cannot unmarshal", "invalid character", "EOF"} {
			if strings.Contains(got.Error, banned) {
				t.Errorf("%s: answer still has %q: %q", c.name, banned, got.Error)
			}
		}
	}
}
