package api

// LO raw API answers. About fifty handlers answered a 5xx with the failed
// call's own error text. These tests drive the real handlers, through
// NewRouter, with a realistic error from the other side (the Git host,
// Kubernetes, ArgoCD, a chart repository, the AI provider) and pin the
// whole answer, then ban the other side's words.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-github/v68/github"

	"github.com/MoranWeissman/sharko/internal/ai"
	"github.com/MoranWeissman/sharko/internal/engineversion"
	"github.com/MoranWeissman/sharko/internal/helm"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// lorawWords stands for whatever the other side said.
const lorawWords = "RAW-UPSTREAM-WORDS"

// lorawAddress stands for an address inside the other side's words.
const lorawAddress = "git.example.invalid"

// lorawSecret stands for a value in a file Sharko read. Parsers quote the
// line they could not read, so it must never reach an answer.
const lorawSecret = "zz-not-a-real-token-88"

func lorawNoRaw(t *testing.T, body string, banned ...string) {
	t.Helper()
	for _, b := range lorawLeaks(body, banned...) {
		t.Errorf("the answer still carries %q:\n%s", b, body)
	}
}

// lorawLeaks lists the banned words found in body.
func lorawLeaks(body string, banned ...string) []string {
	var found []string
	for _, b := range append([]string{lorawWords, lorawAddress, lorawSecret}, banned...) {
		if strings.Contains(body, b) {
			found = append(found, b)
		}
	}
	return found
}

// lorawWithout removes Sharko's own branch name from a body before the
// banned-word check. The name ends in random hex that can contain "403" or
// "401", and that is not the Git host's status leaking.
func lorawWithout(body string, names ...string) string {
	for _, n := range names {
		body = strings.ReplaceAll(body, n, "")
	}
	return body
}

func TestLORawAPI_NoRawCheck_IgnoresBranchNameButCatchesStatus(t *testing.T) {
	branch := "upgrade-engine-pin-from-0.0.1-to-0.5.0-340403d0"
	ok := `{"error":"Sharko could not create the branch ` + branch + ` in Git"}`
	if got := lorawLeaks(lorawWithout(ok, branch), "403"); len(got) != 0 {
		t.Fatalf("a branch name with 403 in its suffix must pass, got %v", got)
	}
	if got := lorawLeaks(ok, "403"); len(got) != 1 {
		t.Fatalf("expected the unstripped body to be flagged, got %v", got)
	}
	bad := ok + " 403 Forbidden"
	if got := lorawLeaks(lorawWithout(bad, branch), "403"); len(got) != 1 {
		t.Fatalf("a raw 403 Forbidden must still fail, got %v", got)
	}
}

// lorawErrorField is the `error` field of an answer.
func lorawErrorField(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("answer is not JSON: %v\n%s", err, w.Body.String())
	}
	msg, _ := body["error"].(string)
	return msg
}

// lorawGitHostErr is the error the GitHub client gives for an HTTP status:
// its own text names the request, the address and the host's message.
func lorawGitHostErr(status int) error {
	u, _ := url.Parse("https://" + lorawAddress + "/repos/acme/gitops/git/refs")
	return &github.ErrorResponse{
		Response: &http.Response{StatusCode: status, Request: &http.Request{Method: http.MethodPost, URL: u}},
		Message:  lorawWords,
	}
}

// ── Git ────────────────────────────────────────────────────────────────

// lorawBranchFailGit is the walk repo with a Git host that refuses to make
// a branch.
type lorawBranchFailGit struct {
	*upgradeFakeGit
	err      error
	mu       sync.Mutex
	branches []string
}

func (f *lorawBranchFailGit) CreateBranch(_ context.Context, branch, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.branches = append(f.branches, branch)
	return f.err
}

func lorawEnginePin(version string) []byte {
	return []byte(`apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: sharko-engine
  namespace: argocd
spec:
  project: default
  sources:
    - repoURL: ghcr.io/example-org/charts
      chart: ` + engineversion.BundledChartName + `
      targetRevision: ` + version + `
    - repoURL: https://github.com/example-org/fleet-gitops.git
      targetRevision: main
      ref: values
  destination:
    server: https://kubernetes.default.svc
    namespace: argocd
`)
}

func TestLORawAPI_EnginePinUpgrade_BranchRefused_SaysStepAndKind(t *testing.T) {
	srv, walk := newUpgradeWalkServer(t)
	walk.files[orchestrator.EnginePinPath] = lorawEnginePin("0.0.1")
	git := &lorawBranchFailGit{upgradeFakeGit: walk, err: lorawGitHostErr(http.StatusForbidden)}
	srv.connSvc.SetGitProviderOverride(git)

	w := postUpgrade(t, srv, "/api/v1/engine/pin/upgrade", "admin", map[string]interface{}{})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if len(git.branches) != 1 {
		t.Fatalf("want one branch tried, got %v", git.branches)
	}
	want := orchestrator.GitCreateBranchFailedError(git.branches[0], orchestrator.GitHostNotAllowedReason)
	if !strings.HasPrefix(want, "Sharko could not create the branch "+git.branches[0]+" in Git, so it opened no pull request. "+
		"The Git host says Sharko's Git token is not allowed to do this.") {
		t.Fatalf("the sentence itself changed: %q", want)
	}
	if got := lorawErrorField(t, w); got != want {
		t.Fatalf("error:\n got %q\nwant %q", got, want)
	}
	lorawNoRaw(t, lorawWithout(w.Body.String(), git.branches[0]), "403", "creating branch", "POST https")
}

// A pin file that is not in the shape Sharko writes: both engine routes say
// so in Sharko's words, without the file's lines.
func TestLORawAPI_EnginePin_NotValid_BothRoutes(t *testing.T) {
	cases := []struct {
		name, method, path string
		status             int
	}{
		{"check", http.MethodGet, "/api/v1/engine/pin", http.StatusBadGateway},
		{"upgrade", http.MethodPost, "/api/v1/engine/pin/upgrade", http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, walk := newUpgradeWalkServer(t)
			walk.files[orchestrator.EnginePinPath] = []byte("kind: Application\nspec:\n  token: " + lorawSecret + "\n bad: [unclosed\n")
			w := getJSON(t, srv, c.method, c.path, "admin")
			if w.Code != c.status {
				t.Fatalf("status %d, want %d: %s", w.Code, c.status, w.Body.String())
			}
			if got := lorawErrorField(t, w); got != orchestrator.EnginePinNotValidError {
				t.Fatalf("error %q", got)
			}
			lorawNoRaw(t, w.Body.String(), "yaml:", "reading engine pin")
		})
	}
}

// lorawReadFailGit refuses to read one file.
type lorawReadFailGit struct {
	*upgradeFakeGit
	path string
	err  error
}

func (f *lorawReadFailGit) GetFileContent(ctx context.Context, path, ref string) ([]byte, error) {
	if path == f.path {
		return nil, f.err
	}
	return f.upgradeFakeGit.GetFileContent(ctx, path, ref)
}

func lorawPatchSecretPath(t *testing.T, srv *Server) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/clusters/spoke-1", strings.NewReader(`{"secret_path":"spoke-1-kubeconfig"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, withRole(req, "admin"))
	return w
}

func TestLORawAPI_SecretPath_ClusterListNotValid_NoParserWords(t *testing.T) {
	srv, walk := newUpgradeWalkServerWithArgoClusters(t, []argocdStubCluster{{Name: "spoke-1", Server: "https://spoke-1.example.test"}})
	walk.files[orchestrator.V4ManagedClustersPath] = []byte("clusters:\n  - name: spoke-1\n    token: " + lorawSecret + "\n bad: [unclosed\n")

	w := lorawPatchSecretPath(t, srv)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if got := lorawErrorField(t, w); got != orchestrator.ClusterListNotValidForSecretPathError {
		t.Fatalf("error %q", got)
	}
	lorawNoRaw(t, w.Body.String(), "yaml:", "line ")
	if len(walk.prs) != 0 {
		t.Errorf("a pull request was opened: %v", walk.prs)
	}
}

func TestLORawAPI_SecretPath_ReadRefused_SaysKind(t *testing.T) {
	srv, walk := newUpgradeWalkServerWithArgoClusters(t, []argocdStubCluster{{Name: "spoke-1", Server: "https://spoke-1.example.test"}})
	srv.connSvc.SetGitProviderOverride(&lorawReadFailGit{upgradeFakeGit: walk, path: orchestrator.V4ManagedClustersPath, err: lorawGitHostErr(http.StatusUnauthorized)})

	w := lorawPatchSecretPath(t, srv)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	want := "Sharko could not read managed-clusters.yaml from Git. The Git host did not accept Sharko's Git token. Check the Git token in Settings."
	if got := lorawErrorField(t, w); got != want {
		t.Fatalf("error:\n got %q\nwant %q", got, want)
	}
	lorawNoRaw(t, w.Body.String(), "401", "reading managed-clusters")
}

// ── the migration ──────────────────────────────────────────────────────

func TestLORawAPI_MigrationPreview_ClusterListNotValid_NoParserWords(t *testing.T) {
	files := migrationV3Files()
	files["configuration/managed-clusters.yaml"] = []byte("clusters:\n  - name: prod-eu\n    token: " + lorawSecret + "\n   bad: [unclosed\n")
	srv := newMigrationTestServer(t, files)

	w := getJSON(t, srv, http.MethodPost, "/api/v1/migration/preview", "admin")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	want := "configuration/managed-clusters.yaml in Git is not valid, so Sharko could not migrate this repo. Fix the file, then try again."
	if got := lorawErrorField(t, w); got != want {
		t.Fatalf("error:\n got %q\nwant %q", got, want)
	}
	lorawNoRaw(t, w.Body.String(), "yaml:", "reading configuration")
}

// ── ArgoCD ─────────────────────────────────────────────────────────────

func TestLORawAPI_ObservabilityOverview_ArgoCD(t *testing.T) {
	refused := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"`+lorawWords+` permission denied: clusters, get, sharko-sa","code":7}`)
	}))
	t.Cleanup(refused.Close)

	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	cases := []struct {
		name, argoURL, want string
		banned              []string
	}{
		{
			name:    "not allowed",
			argoURL: refused.URL,
			want: "Sharko's ArgoCD account is not allowed to list clusters and applications. " +
				"Grant that account permission to list clusters and applications in ArgoCD and try again.",
			banned: []string{"permission denied", "sharko-sa", "listing clusters", "403"},
		},
		{
			name:    "not reachable",
			argoURL: closedURL,
			want: "Sharko could not reach the ArgoCD API to list clusters and applications. Check that the ArgoCD server " +
				"address on the connection is correct and that ArgoCD is reachable from Sharko, then try again.",
			banned: []string{"dial tcp", "connection refused", "127.0.0.1", "listing clusters"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := newIsolatedTestServer(t)
			seedActiveConnectionWithArgo(t, srv, c.argoURL)
			w := getJSON(t, srv, http.MethodGet, "/api/v1/observability/overview", "admin")
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if got := lorawErrorField(t, w); got != c.want {
				t.Fatalf("error:\n got %q\nwant %q", got, c.want)
			}
			lorawNoRaw(t, w.Body.String(), c.banned...)
		})
	}
}

// ── a chart repository ─────────────────────────────────────────────────

// lorawCannedIndex answers every request with one index.yaml body.
type lorawCannedIndex string

func (b lorawCannedIndex) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/x-yaml"}},
		Body:       io.NopCloser(strings.NewReader(string(b))),
		Request:    r,
	}, nil
}

func TestLORawAPI_CatalogValidate_IndexNotValid_NoRepoWords(t *testing.T) {
	t.Setenv(chartReposAllowPrivateEnv, "true")
	old := typedRepoFetcherPrivateOK
	typedRepoFetcherPrivateOK = helm.NewFetcherWithClient(&http.Client{Transport: lorawCannedIndex("entries: " + lorawSecret + "\n")})
	t.Cleanup(func() { typedRepoFetcherPrivateOK = old })
	srv := newIsolatedTestServer(t)

	w := getJSON(t, srv, http.MethodGet, "/api/v1/catalog/validate?repo=http://10.0.0.5/charts&chart=lorawdemo", "operator")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got catalogValidateResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Valid || got.ErrorCode != validateErrIndexParseError || got.Message != "index.yaml at http://10.0.0.5/charts is malformed" {
		t.Fatalf("answer %+v", got)
	}
	lorawNoRaw(t, w.Body.String(), "yaml:", "parsing index", "unmarshal")
}

// MF review 2, finding 26: the chart-name list for the add-on form reads the
// same index.yaml and must give the same answer for one that is not valid,
// without the YAML reader's words.
func TestLORawAPI_RepoCharts_IndexNotValid_NoRepoWords(t *testing.T) {
	t.Setenv(chartReposAllowPrivateEnv, "true")
	old := typedRepoFetcherPrivateOK
	typedRepoFetcherPrivateOK = helm.NewFetcherWithClient(&http.Client{Transport: lorawCannedIndex("entries: " + lorawSecret + "\n")})
	t.Cleanup(func() { typedRepoFetcherPrivateOK = old })
	srv := newIsolatedTestServer(t)

	w := getJSON(t, srv, http.MethodGet, "/api/v1/catalog/repo-charts?repo=http://10.0.0.5/charts", "operator")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got repoChartsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Valid || got.ErrorCode != validateErrIndexParseError || got.Message != "index.yaml at http://10.0.0.5/charts is malformed" {
		t.Fatalf("answer %+v", got)
	}
	lorawNoRaw(t, w.Body.String(), "yaml:", "parsing index", "unmarshal")
}

// ── the AI provider ────────────────────────────────────────────────────

func TestLORawAPI_AITest_AnswerNotJSON_NoParserWords(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "<html>"+lorawWords+" proxy says hello</html>")
	}))
	t.Cleanup(provider.Close)

	srv := newIsolatedTestServer(t)
	srv.aiClient = ai.NewClient(ai.Config{Provider: ai.ProviderOllama, OllamaURL: provider.URL, OllamaModel: "m"})

	w := getJSON(t, srv, http.MethodPost, "/api/v1/ai/test", "admin")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if got := lorawErrorField(t, w); got != "Sharko could not get an answer from the AI provider. The server log has more detail." {
		t.Fatalf("error %q", got)
	}
	lorawNoRaw(t, w.Body.String(), "parsing ollama", "invalid character", "<html>")
}

// MF review 2, finding 27: the test of an AI setup that is not saved yet
// (Settings, AI Provider, Test) gets an answer it cannot read, for example
// a proxy page. The message is Sharko's sentence, not the JSON reader's.
func TestLORawAPI_AITestConfig_AnswerNotJSON_NoParserWords(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "<html>"+lorawWords+" proxy says hello</html>")
	}))
	t.Cleanup(provider.Close)
	srv := newIsolatedTestServer(t)

	body, _ := json.Marshal(map[string]string{"provider": "ollama", "ollama_url": provider.URL, "model": "m"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ai/test-config", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	withRole(req, "admin")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "error" || got.Message != "Sharko could not get an answer from the AI provider. The server log has more detail." {
		t.Fatalf("answer %+v", got)
	}
	lorawNoRaw(t, w.Body.String(), "parsing ollama", "invalid character", "<html>")
}

// ── Kubernetes where Sharko runs ───────────────────────────────────────

// Outside a cluster, client-go's own words name its environment variables.
// The answer says which step failed instead.
func TestLORawAPI_SaveDashboards_NoKubernetes_SaysStep(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	srv := newIsolatedTestServer(t)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/embedded-dashboards", strings.NewReader(`[]`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, withRole(req, "admin"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if got := lorawErrorField(t, w); got != "Sharko could not save the dashboards. The server log has more detail." {
		t.Fatalf("error %q", got)
	}
	lorawNoRaw(t, w.Body.String(), "KUBERNETES_SERVICE", "in-cluster", "failed to save dashboards")
}

// ── checking a personal GitHub token ───────────────────────────────────

func TestLORawAPI_GitHubTokenCheck_SaysKind(t *testing.T) {
	unreadable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "<html>"+lorawWords+"</html>")
	}))
	t.Cleanup(unreadable.Close)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedURL := "http://" + ln.Addr().String() + "/user"
	ln.Close()

	old := githubUserAPIURL
	t.Cleanup(func() { githubUserAPIURL = old })
	for _, c := range []struct{ url, want string }{
		{closedURL, "Sharko could not reach GitHub to check the token. The server log has more detail."},
		{unreadable.URL, "Sharko could not read GitHub's answer about the token. The server log has more detail."},
	} {
		githubUserAPIURL = c.url
		_, err := validateGitHubToken(context.Background(), lorawSecret)
		if err == nil || err.Error() != c.want {
			t.Fatalf("%s: got %v, want %q", c.url, err, c.want)
		}
		lorawNoRaw(t, err.Error(), "dial tcp", "connection refused", "invalid character", "127.0.0.1")
	}
}
