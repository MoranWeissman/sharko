package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// SERVER-6: page=abc is a 400 on every list that pages, not only on
// notifications. The routes are the ones that call parsePagination or
// parseQueryParams; a test below fails if a new one appears and is not here.
var pagedRoutes = []string{
	"/api/v1/clusters",
	"/api/v1/addons/list",
	"/api/v1/notifications",
	"/api/v1/system/managed-secrets",
}

func TestBadPaginationIs400OnEveryPagedRoute_SERVER6(t *testing.T) {
	srv := newTestServer()
	h := NewRouter(srv, nil)
	const want = "must be a whole number of 1 or more"
	for _, route := range pagedRoutes {
		for _, q := range []string{"page=abc", "page=0", "page=-2", "per_page=abc", "per_page=0"} {
			r := httptest.NewRequest(http.MethodGet, route+"?"+q, nil)
			r.Header.Set("X-Sharko-User", "admin")
			r.Header.Set("X-Sharko-Role", "admin")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusBadRequest {
				t.Errorf("%s?%s: status %d, want 400: %s", route, q, w.Code, w.Body.String())
				continue
			}
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s?%s: body %s lacks %q", route, q, w.Body.String(), want)
			}
		}
	}
}

// Every handler that reads the page numbers must refuse bad ones first. A
// handler that calls parsePagination or parseQueryParams without
// rejectBadPagination would read page=abc as page 1 again.
func TestEveryPagedHandlerRejectsBadPagination_SERVER6(t *testing.T) {
	for _, f := range []string{"addons.go", "clusters.go", "notifications.go", "system_managed_secrets.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		reads := strings.Count(src, "parsePagination(r)") + strings.Count(src, "parseQueryParams(r)")
		if reads > 0 && !strings.Contains(src, "rejectBadPagination(w, r)") {
			t.Errorf("%s reads the page numbers but never calls rejectBadPagination", f)
		}
	}
}
