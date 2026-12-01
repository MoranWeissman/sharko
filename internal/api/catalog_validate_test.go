package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/helm"
)

// catalog_validate_test.go — V121-4.1 unit tests for the /catalog/validate
// endpoint. We exercise the no-network branches (input validation, error
// classification, cache hit reshape) directly. The upstream Helm fetch is left
// to integration tests since it crosses a network boundary.

func TestValidateRepoURL_AcceptsValid(t *testing.T) {
	for _, in := range []string{
		"https://charts.jetstack.io",
		"http://example.test/charts",
		"https://example.test:8443/path",
	} {
		if err := validateRepoURL(in); err != nil {
			t.Errorf("validateRepoURL(%q) = %v, want nil", in, err)
		}
	}
}

func TestValidateRepoURL_RejectsInvalid(t *testing.T) {
	for _, in := range []string{
		"",
		"not a url",
		"ftp://example.test",
		"file:///etc/passwd",
		"https://",
		"http://",
	} {
		if err := validateRepoURL(in); err == nil {
			t.Errorf("validateRepoURL(%q) = nil, want error", in)
		}
	}
}

// TestValidateRepoURL_RejectsGitTransportSchemes pins the Git transport family
// at the /catalog/validate door.
//
// The reject list above uses ftp and file. Those cover the "obvious garbage"
// half of what this function is for. They do NOT cover ssh:// and git://,
// which is the family that matters most here, because validateRepoURL's own
// scheme check is the only thing standing between an operator-supplied address
// and the server dialling it — and golang.org/x/crypto/ssh is linked into this
// binary by way of internal/gitprovider -> code.gitea.io/sdk/gitea.
//
// This test also pins that the refusal comes from the SCHEME rule rather than
// from credsafe further down the same function. credsafe is structural: it asks
// whether an address has a place for a credential to sit, never what its scheme
// is, so it lets ssh://host/org/repo through as credential-free. Verified by
// probe against the real function. That is correct for credsafe and it is
// exactly why the scheme check has to be tested on its own — delete it and
// credsafe would not notice.
func TestValidateRepoURL_RejectsGitTransportSchemes(t *testing.T) {
	for _, in := range []string{
		"ssh://git.example.test/org/repo",
		"ssh://git.example.test/org/repo.git",
		"git://git.example.test/org/repo.git",
		"git+ssh://git.example.test/org/repo",
	} {
		err := validateRepoURL(in)
		if err == nil {
			t.Errorf("validateRepoURL(%q) = nil, want error", in)
			continue
		}
		if !strings.Contains(err.Error(), "must use http or https") {
			t.Errorf("validateRepoURL(%q) was refused, but not by the scheme rule: %v. "+
				"credsafe lets an ssh:// address through as credential-free, so if this stops "+
				"passing the scheme rule is what went missing.", in, err)
		}
	}
}

// realChartIndexError is the error a real helm.Fetcher returns for a chart
// repository that answers with status and body (status 0: nothing listens).
// A plain client, so it can reach this machine.
func realChartIndexError(t *testing.T, status int, body string) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	addr := srv.URL
	if status == 0 {
		srv.Close()
	} else {
		t.Cleanup(srv.Close)
	}
	_, err := helm.NewFetcherWithClient(&http.Client{}).ListVersions(context.Background(), addr, "demo")
	if err == nil {
		t.Fatalf("the fetch from %s succeeded — the case proves nothing", addr)
	}
	return err
}

// TestClassifyValidateError_AllBranches pins the whole message for each kind
// of failure, from the error a real fetcher gives, and bans the repository's
// own words (LO raw API answers): the YAML error that quotes the index, and
// the network error with the address in it.
func TestClassifyValidateError_AllBranches(t *testing.T) {
	const repo = "https://example.test"
	cases := []struct {
		name   string
		err    error
		want   validateErrorCode
		msg    string
		banned []string
		rawHas string // proves the ban means something: the raw error does say it
	}{
		{
			name: "context deadline → timeout",
			err:  context.DeadlineExceeded,
			want: validateErrTimeout,
			msg:  "timed out fetching index.yaml from https://example.test",
		},
		{
			name: "wrapped deadline still classifies as timeout",
			err:  wrapErr(context.DeadlineExceeded),
			want: validateErrTimeout,
			msg:  "timed out fetching index.yaml from https://example.test",
		},
		{
			name: "chart missing → chart_not_found",
			err:  realChartIndexError(t, http.StatusOK, "apiVersion: v1\nentries:\n  other: []\n"),
			want: validateErrChartNotFound,
			msg:  "chart demo is not present in this repository's index.yaml",
		},
		{
			name: "yaml parse failure → index_parse_error",
			// The YAML error quotes the line it could not read.
			err:    realChartIndexError(t, http.StatusOK, "entries: s3cr3t\n"),
			want:   validateErrIndexParseError,
			msg:    "index.yaml at https://example.test is malformed",
			banned: []string{"s3cr3t", "yaml:", "parsing index", "unmarshal"},
			rawHas: "s3cr3t",
		},
		{
			name: "non-200 status → repo_unreachable",
			err:  realChartIndexError(t, http.StatusNotFound, "no such file"),
			want: validateErrRepoUnreachable,
			msg:  "could not fetch index.yaml from https://example.test: fetching index returned status 404",
		},
		{
			name:   "network error → repo_unreachable",
			err:    realChartIndexError(t, 0, ""),
			want:   validateErrRepoUnreachable,
			msg:    "could not fetch index.yaml from https://example.test: the chart index request did not complete (the connection was refused)",
			banned: []string{"dial tcp", "127.0.0.1", "Get \""},
			rawHas: "did not complete",
		},
		{
			name:   "io error → repo_unreachable",
			err:    errors.New("reading index: unexpected EOF"),
			want:   validateErrRepoUnreachable,
			msg:    "could not fetch index.yaml from https://example.test. The server log has more detail.",
			banned: []string{"unexpected EOF", "reading index"},
		},
		{
			name:   "unknown error falls back to repo_unreachable",
			err:    errors.New("something weird at https://user:pw@mirror.example.test"),
			want:   validateErrRepoUnreachable,
			msg:    "could not fetch index.yaml from https://example.test. The server log has more detail.",
			banned: []string{"something weird", "user:pw"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.rawHas != "" && !strings.Contains(c.err.Error(), c.rawHas) {
				t.Fatalf("the real error %q does not say %q — the ban below proves nothing", c.err, c.rawHas)
			}
			out := classifyValidateError(c.err, repo, "demo")
			if out.Valid {
				t.Fatal("Valid=true, want false")
			}
			if out.ErrorCode != c.want {
				t.Errorf("ErrorCode = %q, want %q", out.ErrorCode, c.want)
			}
			if out.Message != c.msg {
				t.Errorf("Message:\n got: %q\nwant: %q", out.Message, c.msg)
			}
			for _, b := range c.banned {
				if strings.Contains(out.Message, b) {
					t.Errorf("Message %q carries the repository's own words %q", out.Message, b)
				}
			}
			if out.Repo != repo || out.Chart != "demo" {
				t.Errorf("repo/chart not echoed: got repo=%q chart=%q", out.Repo, out.Chart)
			}
		})
	}
}

func TestHandleValidateCatalogChart_RejectsMissingParams(t *testing.T) {
	srv := &Server{}
	cases := []string{
		"/api/v1/catalog/validate",
		"/api/v1/catalog/validate?repo=",
		"/api/v1/catalog/validate?chart=cert-manager",
		"/api/v1/catalog/validate?repo=https://example.test",
	}
	for _, target := range cases {
		t.Run(target, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			rw := httptest.NewRecorder()
			srv.handleValidateCatalogChart(rw, req)
			if rw.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rw.Code)
			}
		})
	}
}

func TestHandleValidateCatalogChart_RejectsBadURL(t *testing.T) {
	srv := &Server{}
	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/catalog/validate?repo=ftp://nope&chart=cert-manager",
		nil,
	)
	rw := httptest.NewRecorder()
	srv.handleValidateCatalogChart(rw, req)

	// Bad URL is structured failure (200 + invalid_input), not 400 — keeps
	// the UI's switch table consistent with all other failure modes.
	if rw.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rw.Code)
	}
	var body catalogValidateResponse
	if err := json.NewDecoder(rw.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Valid {
		t.Fatal("Valid=true, want false")
	}
	if body.ErrorCode != validateErrInvalidInput {
		t.Errorf("ErrorCode = %q, want %q", body.ErrorCode, validateErrInvalidInput)
	}
}

func TestHandleValidateCatalogChart_BlocksSSRF(t *testing.T) {
	srv := &Server{}
	// Loopback IP literal — guaranteed offline-safe (no DNS lookup) and a
	// canonical SSRF target. Expect 200 + ssrf_blocked, matching the
	// "structured failure" envelope the rest of the taxonomy uses.
	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/catalog/validate?repo=http://127.0.0.1&chart=cert-manager",
		nil,
	)
	rw := httptest.NewRecorder()
	srv.handleValidateCatalogChart(rw, req)

	if rw.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rw.Code)
	}
	var body catalogValidateResponse
	if err := json.NewDecoder(rw.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Valid {
		t.Fatal("Valid=true, want false")
	}
	if body.ErrorCode != validateErrSSRFBlocked {
		t.Errorf("ErrorCode = %q, want %q", body.ErrorCode, validateErrSSRFBlocked)
	}
	// No caller header here means an admin (callerRole), who gets the plain
	// sentence (leftover LO-20). A viewer still gets "this URL is not
	// allowed", pinned in TestLO20_ViewerCheckRoutes.
	const want = "Sharko never uses the chart repository address http://127.0.0.1: it points at Sharko's own machine or at the machine's own network setup, and no chart repository lives there. Nothing was changed."
	if body.Message != want {
		t.Errorf("Message = %q, want %q", body.Message, want)
	}
}

func TestHandleValidateCatalogChart_CacheHitServesWithoutFetcher(t *testing.T) {
	resetCatalogVersionsCacheForTest()
	t.Cleanup(resetCatalogVersionsCacheForTest)

	// Pre-populate the cache with a versions response — handler should serve
	// directly without touching the network. Trailing slash is stripped to
	// match the handler's normalisation.
	cached := buildVersionsResponse("cert-manager", "cert-manager", "https://charts.jetstack.io",
		toChartVersionsForTest([]string{"1.20.2", "1.20.1", "1.20.0-rc.1"}),
	)
	storeCachedVersions("validate|https://charts.jetstack.io|cert-manager", cached)

	srv := &Server{}
	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/catalog/validate?repo=https://charts.jetstack.io/&chart=cert-manager",
		nil,
	)
	rw := httptest.NewRecorder()
	srv.handleValidateCatalogChart(rw, req)

	if rw.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rw.Code)
	}
	var body catalogValidateResponse
	if err := json.NewDecoder(rw.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Valid {
		t.Fatal("Valid=false, want true (cache hit)")
	}
	if body.Chart != "cert-manager" {
		t.Errorf("chart = %q, want cert-manager", body.Chart)
	}
	if body.Repo != "https://charts.jetstack.io" {
		t.Errorf("repo = %q, want trailing-slash stripped", body.Repo)
	}
	if body.LatestStable == "" || body.LatestStable == "1.20.0-rc.1" {
		t.Errorf("latest_stable = %q, want a stable version", body.LatestStable)
	}
	if len(body.Versions) != 3 {
		t.Errorf("versions length = %d, want 3", len(body.Versions))
	}
}

// ─── helpers ─────────────────────────────────────────────────────────────────

// wrapErr returns an error that wraps inner so errors.Is still walks through
// to the sentinel. Mirrors what context.WithTimeout produces in the handler.
func wrapErr(inner error) error {
	return &timeoutWrapper{inner: inner}
}

type timeoutWrapper struct{ inner error }

func (w *timeoutWrapper) Error() string { return "fetching index: " + w.inner.Error() }
func (w *timeoutWrapper) Unwrap() error { return w.inner }

// toChartVersionsForTest builds helm.ChartVersion entries with just a Version
// set — enough for buildVersionsResponse to sort and pick a latest_stable.
func toChartVersionsForTest(versions []string) []helm.ChartVersion {
	out := make([]helm.ChartVersion, len(versions))
	for i, v := range versions {
		out[i] = helm.ChartVersion{Version: v}
	}
	return out
}
