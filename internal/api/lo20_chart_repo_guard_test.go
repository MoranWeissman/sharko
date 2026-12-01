package api

// lo20_chart_repo_guard_test.go — leftover LO-20 (2026-11-29).
//
// An operator's add-to-catalog fetched a typed chart repository address with
// no address check, while a viewer's check routes had one. Now add, edit and
// the v3 add check the typed address first and fetch through the guarded
// client, and one Helm value lets private networks through for operators and
// admins.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/internal/security"
)

// The sentences, typed out in full: a test that quotes the code passes
// whatever the code decided to say.
const (
	lo20PrivateSentence  = "Sharko does not use the chart repository address http://10.0.0.5/charts, because it is inside a private network. Nothing was changed. If the repository really lives inside your network, whoever installed Sharko can allow that with the Helm value chartRepos.allowPrivateNetworks: true."
	lo20LoopbackSentence = "Sharko never uses the chart repository address http://127.0.0.1:9/charts: it points at Sharko's own machine or at the machine's own network setup, and no chart repository lives there. Nothing was changed."
	lo20MetadataSentence = "Sharko never uses the chart repository address http://169.254.169.254/latest/: it points at Sharko's own machine or at the machine's own network setup, and no chart repository lives there. Nothing was changed."
	lo20HostListSentence = "Sharko does not use the chart repository address https://charts.example.com/x, because its host is not on the list of hosts Sharko may fetch from. Nothing was changed. Whoever installed Sharko keeps that list."
)

func lo20Do(t *testing.T, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func lo20WantRefused(t *testing.T, w *httptest.ResponseRecorder, sentence string) {
	t.Helper()
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 — the typed address was not checked before Sharko went on.\nbody: %s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, w.Body.String())
	}
	if got, _ := resp["code"].(string); got != CodeChartRepoAddressBlocked {
		t.Errorf("code = %q, want %q", got, CodeChartRepoAddressBlocked)
	}
	if got, _ := resp["error"].(string); got != sentence {
		t.Errorf("sentence:\n  got:  %q\n  want: %q", got, sentence)
	}
}

func lo20WantNotRefused(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	var resp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if got, _ := resp["code"].(string); got == CodeChartRepoAddressBlocked {
		t.Fatalf("the address was refused by the address check: %s", w.Body.String())
	}
}

func lo20CatalogAdd(repo string) map[string]any {
	return map[string]any{
		"addons":  []map[string]any{{"name": "inside-chart", "chart": "inside-chart", "repo_url": repo, "version": "1.0.0"}},
		"dry_run": true,
	}
}

func TestLO20_AddToCatalogChecksTheTypedAddress(t *testing.T) {
	t.Setenv(chartReposAllowPrivateEnv, "")
	cases := map[string]string{
		"http://10.0.0.5/charts":         lo20PrivateSentence,
		"http://127.0.0.1:9/charts":      lo20LoopbackSentence,
		"http://169.254.169.254/latest/": lo20MetadataSentence,
	}
	for repo, sentence := range cases {
		t.Run(repo, func(t *testing.T) {
			lo20WantRefused(t, lo20Do(t, http.MethodPost, "/api/v1/catalog/addons", lo20CatalogAdd(repo)), sentence)
		})
	}
}

func TestLO20_CatalogEditChecksANewAddress(t *testing.T) {
	t.Setenv(chartReposAllowPrivateEnv, "")
	w := lo20Do(t, http.MethodPatch, "/api/v1/catalog/addons/inside-chart", map[string]any{"repo_url": "http://10.0.0.5/charts", "dry_run": true})
	lo20WantRefused(t, w, lo20PrivateSentence)

	// An edit that does not touch the address is not refused by this check.
	w = lo20Do(t, http.MethodPatch, "/api/v1/catalog/addons/inside-chart", map[string]any{"version": "1.2.3", "dry_run": true})
	lo20WantNotRefused(t, w)
}

func TestLO20_V3AddChecksTheTypedAddress(t *testing.T) {
	t.Setenv(chartReposAllowPrivateEnv, "")
	w := lo20Do(t, http.MethodPost, "/api/v1/addons", map[string]any{"name": "inside-chart", "chart": "inside-chart", "repo_url": "http://127.0.0.1:9/charts", "version": "1.0.0"})
	lo20WantRefused(t, w, lo20LoopbackSentence)
}

// TestLO20_TheHelmValueLetsOnlyPrivateNetworksThrough: with the setting on, a
// private address passes the check; this machine and the cloud machine
// settings never do.
func TestLO20_TheHelmValueLetsOnlyPrivateNetworksThrough(t *testing.T) {
	t.Setenv(chartReposAllowPrivateEnv, "true")
	lo20WantNotRefused(t, lo20Do(t, http.MethodPost, "/api/v1/catalog/addons", lo20CatalogAdd("http://10.0.0.5/charts")))
	lo20WantNotRefused(t, lo20Do(t, http.MethodPatch, "/api/v1/catalog/addons/inside-chart", map[string]any{"repo_url": "http://10.0.0.5/charts", "dry_run": true}))
	lo20WantRefused(t, lo20Do(t, http.MethodPost, "/api/v1/catalog/addons", lo20CatalogAdd("http://127.0.0.1:9/charts")), lo20LoopbackSentence)
	lo20WantRefused(t, lo20Do(t, http.MethodPost, "/api/v1/catalog/addons", lo20CatalogAdd("http://169.254.169.254/latest/")), lo20MetadataSentence)
	lo20WantRefused(t, lo20Do(t, http.MethodPost, "/api/v1/addons", map[string]any{"name": "inside-chart", "chart": "inside-chart", "repo_url": "http://[fd00:ec2::254]/", "version": "1.0.0"}),
		"Sharko never uses the chart repository address http://[fd00:ec2::254]/: it points at Sharko's own machine or at the machine's own network setup, and no chart repository lives there. Nothing was changed.")
}

// TestLO20_PublicAndOCIAddressesAreNotRefused is the positive control: a door
// that refused everything would pass every case above.
func TestLO20_PublicAndOCIAddressesAreNotRefused(t *testing.T) {
	t.Setenv(chartReposAllowPrivateEnv, "")
	for _, repo := range []string{"https://charts.jetstack.io", "http://8.8.8.8/charts", "oci://registry.example.com/charts", ""} {
		if got := checkTypedChartRepoAddress(repo, false); got != "" {
			t.Errorf("%q refused: %s", repo, got)
		}
	}
	lo20WantNotRefused(t, lo20Do(t, http.MethodPost, "/api/v1/catalog/addons", lo20CatalogAdd("http://8.8.8.8/charts")))
	// A host name that does not resolve is left to the "could not check"
	// warning, as before: it is not this check's to refuse.
	if got := checkTypedChartRepoAddress("https://does-not-resolve.invalid/charts", false); got != "" {
		t.Errorf("an unresolvable host was refused by the address check: %s", got)
	}
}

func TestLO20_HostListSentence(t *testing.T) {
	if got := chartRepoRefusalSentence("https://charts.example.com/x", &securitySSRFErrorForTest{"not_in_allowlist"}); got != "" {
		// securitySSRFErrorForTest is not an SSRFError, so nothing is said.
		t.Fatalf("a foreign error got a sentence: %s", got)
	}
	got := chartRepoRefusalSentence("https://charts.example.com/x", lo20SSRF("https://charts.example.com/x", "not_in_allowlist"))
	if got != lo20HostListSentence {
		t.Errorf("sentence:\n  got:  %q\n  want: %q", got, lo20HostListSentence)
	}
	// A login written into the address never travels in the sentence.
	got = chartRepoRefusalSentence("http://user:lo20-not-a-real-secret@10.0.0.5/charts", lo20SSRF("http://user:lo20-not-a-real-secret@10.0.0.5/charts", "private_net"))
	if strings.Contains(got, "lo20-not-a-real-secret") || strings.Contains(got, "user:") {
		t.Errorf("the sentence carries the login: %s", got)
	}
	// dns, malformed and scheme refusals are left to later steps.
	for _, reason := range []string{"dns: no such host", "malformed", "host", "scheme must be http or https (got ftp)"} {
		if got := chartRepoRefusalSentence("https://x.example/", lo20SSRF("https://x.example/", reason)); got != "" {
			t.Errorf("reason %q got a sentence: %s", reason, got)
		}
	}
}

// TestLO20_ViewerCheckRoutes: with the setting on, an operator's check of a
// private address goes through to the fetch; a viewer's is still refused, in
// the short form. With the setting off, the operator hears which Helm value
// would allow it.
func TestLO20_ViewerCheckRoutes(t *testing.T) {
	q := "/api/v1/catalog/validate?repo=" + url.QueryEscape("http://10.0.0.5/charts") + "&chart=inside-chart"
	rq := "/api/v1/catalog/repo-charts?repo=" + url.QueryEscape("http://10.0.0.5/charts")
	run := func(role, path string, h func(http.ResponseWriter, *http.Request)) map[string]any {
		// A short deadline: with the setting on, the operator's call goes on
		// to fetch from 10.0.0.5, which does not answer here.
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		req := withRole(httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx), role)
		w := httptest.NewRecorder()
		h(w, req)
		var resp map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return resp
	}
	s := newIsolatedTestServer(t)

	t.Setenv(chartReposAllowPrivateEnv, "")
	for _, h := range []struct {
		path string
		fn   func(http.ResponseWriter, *http.Request)
	}{{q, s.handleValidateCatalogChart}, {rq, s.handleListRepoCharts}} {
		op := run("operator", h.path, h.fn)
		if op["error_code"] != string(validateErrSSRFBlocked) || op["message"] != lo20PrivateSentence {
			t.Errorf("%s operator, setting off: %v", h.path, op)
		}
		v := run("viewer", h.path, h.fn)
		if v["error_code"] != string(validateErrSSRFBlocked) || !strings.HasPrefix(v["message"].(string), "this URL is not allowed: ") {
			t.Errorf("%s viewer, setting off: %v", h.path, v)
		}
	}

	t.Setenv(chartReposAllowPrivateEnv, "true")
	for _, h := range []struct {
		path string
		fn   func(http.ResponseWriter, *http.Request)
	}{{q, s.handleValidateCatalogChart}, {rq, s.handleListRepoCharts}} {
		v := run("viewer", h.path, h.fn)
		if v["error_code"] != string(validateErrSSRFBlocked) || !strings.HasPrefix(v["message"].(string), "this URL is not allowed: ") {
			t.Errorf("%s viewer, setting on: still want the refusal, got %v", h.path, v)
		}
		op := run("operator", h.path, h.fn)
		if op["error_code"] == string(validateErrSSRFBlocked) {
			t.Errorf("%s operator, setting on: the private address was refused: %v", h.path, op)
		}
	}
}

// TestLO20_TypedFetchesGoThroughTheGuardedClient: the lookups an add or an
// edit with a typed address makes never connect to this machine, with the
// setting on or off. Before LO-20 they used the plain fetcher.
func TestLO20_TypedFetchesGoThroughTheGuardedClient(t *testing.T) {
	var calls atomic.Int32
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte("apiVersion: v1\nentries:\n  inside-chart:\n  - version: 1.0.0\n    urls: [inside-chart-1.0.0.tgz]\n"))
	}))
	t.Cleanup(inside.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := newIsolatedTestServer(t)
	for _, allowPrivate := range []bool{false, true} {
		if _, err := s.fetchChartValuesForV4CatalogOpts(ctx, "inside-chart", inside.URL, "inside-chart", "1.0.0", true, allowPrivate); err == nil {
			t.Errorf("allowPrivate=%v: the values fetch read a server on this machine", allowPrivate)
		}
		if _, _, _, err := chartVersionExistsWith(ctx, typedChartRepoFetcher(allowPrivate), inside.URL, "inside-chart", "1.0.0"); err == nil {
			t.Errorf("allowPrivate=%v: the version check read a server on this machine", allowPrivate)
		}
		if _, err := chartDefaultsWith(ctx, typedChartRepoFetcher(allowPrivate), inside.URL, "inside-chart", "1.0.0"); err == nil {
			t.Errorf("allowPrivate=%v: the defaults fetch read a server on this machine", allowPrivate)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("the server on this machine was connected to %d times", n)
	}
}

type securitySSRFErrorForTest struct{ reason string }

func (e *securitySSRFErrorForTest) Error() string { return e.reason }

func lo20SSRF(raw, reason string) error {
	return &security.SSRFError{URL: raw, Reason: reason}
}

// allowThisMachineChartReposForTest lets this test serve a chart repository
// from an httptest server on this machine through the add routes, and turns
// that off again when the test ends. Never use it in a test that runs with
// t.Parallel: the switch is shared by the whole package.
func allowThisMachineChartReposForTest(t *testing.T) {
	t.Helper()
	thisMachineChartReposForTest.Store(true)
	t.Cleanup(func() { thisMachineChartReposForTest.Store(false) })
}

// The test switch is off unless a test turns it on, so every other test (and
// production) runs the real check.
func TestLO20_TheTestSwitchIsOffByDefault(t *testing.T) {
	if thisMachineChartReposForTest.Load() {
		t.Fatal("thisMachineChartReposForTest is on outside a test that asked for it")
	}
	if got := checkTypedChartRepoAddress("http://127.0.0.1:9/charts", false); got != lo20LoopbackSentence {
		t.Fatalf("with the test switch off, this machine got %q, want %q", got, lo20LoopbackSentence)
	}
}
