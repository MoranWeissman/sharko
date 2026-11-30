package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// AUTH-3 and AUTH-5: only the real read-only checks get the separate check
// allowance (LO-124). Everything else, including requests that look a lot
// like a check, uses the write allowance.
//
// The test uses up the write allowance first, so a request that wrongly gets
// the check allowance answers 200 here instead of 429. That is what lets it
// catch a match that is too wide; the LO-124 test only shows the right paths
// are matched.
func TestWriteRateLimiter_OnlyRealChecksGetTheCheckAllowance(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	handler := writeRateLimiter(3, time.Minute, (*TrustedProxies)(nil).ClientIP)(inner)
	do := func(method, path string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		req.RemoteAddr = "10.0.0.10:12345"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w.Code
	}
	for i := 0; i < 3; i++ {
		if code := do(http.MethodPost, "/api/v1/clusters"); code != http.StatusOK {
			t.Fatalf("write %d answered %d, want 200", i+1, code)
		}
	}

	// Real changes, and paths that only look like a check. Each must use the
	// write allowance, which is used up, so each must answer 429.
	notChecks := []struct{ method, path string }{
		// AUTH-3: a cluster named "x/diagnose" or "x/doctor", sent with an
		// encoded slash. Decoded, the path looks like a check.
		{http.MethodDelete, "/api/v1/clusters/x%2Fdiagnose"},
		{http.MethodPatch, "/api/v1/clusters/x%2Fdoctor"},
		{http.MethodPost, "/api/v1/clusters/x%2Fdiagnose"},
		// AUTH-3: a connection named "test" is a real connection.
		{http.MethodDelete, "/api/v1/connections/test"},
		{http.MethodPut, "/api/v1/connections/test"},
		// A check path with any other method is not a check.
		{http.MethodDelete, "/api/v1/clusters/prod-eu/diagnose"},
		{http.MethodPut, "/api/v1/upgrade/check"},
		// Near misses on the path.
		{http.MethodPost, "/api/v1/clusters/prod-eu/refresh"},
		{http.MethodPost, "/api/v1/clusters/prod-eu/test"},
		{http.MethodPost, "/api/v1/clusters/prod-eu/diagnose/extra"},
		{http.MethodPost, "/api/v1/clusters/prod-eu/diagnoses"},
		{http.MethodPost, "/api/v1/clusters//doctor"},
		{http.MethodPost, "/api/v1/connections/testing"},
		{http.MethodPost, "/api/v1/connections/test/extra"},
		{http.MethodPost, "/api/v1/connections"},
		{http.MethodPost, "/api/v1/upgrade/checks"},
	}
	for _, c := range notChecks {
		if code := do(c.method, c.path); code != http.StatusTooManyRequests {
			t.Errorf("%s %s answered %d after the write allowance was used up, want 429: it is not a read-only check, so it must not get the check allowance",
				c.method, c.path, code)
		}
	}

	// The real checks still get their own allowance.
	realChecks := []string{
		"/api/v1/connections/test",
		"/api/v1/upgrade/check",
		"/api/v1/clusters/prod-eu/diagnose",
		"/api/v1/clusters/my%20cluster/doctor",
	}
	for _, p := range realChecks {
		if code := do(http.MethodPost, p); code != http.StatusOK {
			t.Errorf("POST %s answered %d, want 200: it is a read-only check and has its own allowance", p, code)
		}
	}
}
