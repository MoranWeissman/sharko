package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/cmstore"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// SERVER-9: a pull request opened by a logged-in user records that user, not
// "system". The adopt route builds its Git client without the user's name
// (GetActiveGitProvider, not GitProviderForTier), so the name has to come from
// the login itself. The login check now puts it on the request's context.
func TestPRUser_AdoptRecordsTheLoggedInUser(t *testing.T) {
	gp := newTakeoverFakeGP()
	srv, router, _ := takeoverTestServer(t, gp,
		[]*corev1.Secret{brownfieldSecret("prod-eu", map[string]string{"env": "prod"}, nil)}, nil)
	srv.connSvc.SetArgocdClientOverride(&adoptFakeArgocd{clusters: []models.ArgocdCluster{
		{Name: "prod-eu", Server: "https://prod-eu.example.invalid"},
	}})
	tracker := prtracker.NewTracker(cmstore.NewStore(fake.NewSimpleClientset(), "default", "sharko-pending-prs"),
		func() prtracker.GitProvider { return nil }, func(audit.Entry) {})
	srv.SetPRTracker(tracker)

	// A real user, so the real login check runs (the test seam is off).
	if err := srv.authStore.AddUser("dana", "dana-pass-for-tests", "admin"); err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	token := loginForTest(t, srv, "dana", "dana-pass-for-tests")
	authed := func(body interface{}) *http.Request {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/adopt", strings.NewReader(string(raw)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		// A name the client sends itself is never believed.
		r.Header.Set("X-Sharko-User", "someone-else")
		return r
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, authed(orchestrator.AdoptClustersRequest{Clusters: []string{"prod-eu"}, DryRun: true}))
	if w.Code != http.StatusOK {
		t.Fatalf("preview: got %d (body=%s)", w.Code, w.Body.String())
	}
	var preview orchestrator.AdoptClustersResult
	if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	var ids []string
	for _, r := range preview.Results {
		for _, wn := range r.Warnings {
			ids = append(ids, wn.ID)
		}
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, authed(orchestrator.AdoptClustersRequest{Clusters: []string{"prod-eu"}, AcknowledgedFindings: ids}))
	if w.Code != http.StatusOK {
		t.Fatalf("adopt: got %d, want 200 (body=%s)", w.Code, w.Body.String())
	}

	prs, err := tracker.ListPRs(context.Background(), "", "", "", "")
	if err != nil {
		t.Fatalf("ListPRs: %v", err)
	}
	if len(prs) == 0 {
		t.Fatal("the adopt opened no tracked pull request")
	}
	for _, pr := range prs {
		if pr.User != "dana" {
			t.Errorf("pull request %d records user %q, want %q (the logged-in user, not \"system\" and not a name the client sent)",
				pr.PRID, pr.User, "dana")
		}
	}
}

// PRE-SV-8: a user name the client sends is thrown away on every path,
// including the ones that skip the login check. A POST to the health check
// is one of those. In the real router that POST is a 405, which leaves no
// audit row (PRE-SV-9), so the audit check below runs the router's own two
// middlewares, in the router's order, over a handler that answers the POST.
func TestAuthMiddleware_StripsClientUserOnPathsThatSkipLogin(t *testing.T) {
	srv := newTestServer()
	if err := srv.authStore.AddUser("dana", "dana-pass-for-tests", "admin"); err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	var seen []string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("X-Sharko-User"))
		w.WriteHeader(http.StatusOK)
	})
	h := srv.basicAuthMiddleware(inner)
	for _, p := range []string{"/api/v1/health", "/api/v1/auth/login", "/api/v1/login", "/api/v1/webhooks/git", "/index.html"} {
		r := httptest.NewRequest(http.MethodPost, p, strings.NewReader(`{}`))
		r.Header.Set("X-Sharko-User", "admin")
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	if len(seen) != 5 {
		t.Fatalf("the paths that skip the login check reached the handler %d times, want 5", len(seen))
	}
	for i, u := range seen {
		if u != "" {
			t.Errorf("path %d reached the handler with X-Sharko-User=%q sent by the client; it must be removed", i, u)
		}
	}

	// And through the audit log: the row for a POST to the health check does
	// not carry the name the client sent. Same order as NewRouter: the login
	// check outside, the audit middleware inside it.
	answers := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	chain := srv.basicAuthMiddleware(srv.auditMiddleware(answers))
	r := httptest.NewRequest(http.MethodPost, "/api/v1/health", strings.NewReader(`{}`))
	r.Header.Set("X-Sharko-User", "spoofed-admin")
	chain.ServeHTTP(httptest.NewRecorder(), r)
	entries := srv.auditLog.List(50)
	if len(entries) == 0 {
		t.Fatal("a POST to the health check wrote no audit row; the check below would prove nothing")
	}
	for _, e := range entries {
		if e.User == "spoofed-admin" {
			t.Fatalf("an audit row carries the user name the client sent: %+v", e)
		}
	}
}
