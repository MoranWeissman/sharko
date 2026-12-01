package api

// mf_review2_catalog_name_errors_test.go — MF review 2, item B.
//
// POST /api/v1/addons picked its 409 by looking for the words "already exists
// in catalog" in the error, and PATCH /api/v1/addons/{name} picked its 404 by
// looking for "not found" anywhere in the error. Both now pick by the error's
// type (gitops.ErrAddonAlreadyInCatalog, gitops.ErrAddonNotInCatalog). A Git
// host error can carry any words; its words must not pick Sharko's answer.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/gitops"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

const catalogNamePath = "configuration/addons-catalog.yaml"

func catalogNameFiles() map[string][]byte {
	return map[string][]byte{
		catalogNamePath: []byte("applicationsets:\n  - name: cert-manager\n    repoURL: https://charts.example.com\n    chart: cert-manager\n    version: 1.14.5\n"),
	}
}

// catalogNameFakeGit is handlerFakeGitProvider with two switches: one file
// whose read fails, and a branch create that fails.
type catalogNameFakeGit struct {
	*handlerFakeGitProvider
	readFailPath string
	readErr      error
	branchErr    error
}

func (f *catalogNameFakeGit) GetFileContent(ctx context.Context, path, ref string) ([]byte, error) {
	if f.readFailPath != "" && path == f.readFailPath {
		return nil, f.readErr
	}
	return f.handlerFakeGitProvider.GetFileContent(ctx, path, ref)
}

func (f *catalogNameFakeGit) CreateBranch(ctx context.Context, name, from string) error {
	if f.branchErr != nil {
		return f.branchErr
	}
	return f.handlerFakeGitProvider.CreateBranch(ctx, name, from)
}

func newCatalogNameServer(t *testing.T, g *catalogNameFakeGit) *Server {
	t.Helper()
	srv := newIsolatedTestServer(t)
	argoStub := startArgocdStub(t, nil)
	seedActiveConnectionWithArgo(t, srv, argoStub.URL)
	srv.connSvc.SetGitProviderOverride(g)
	srv.publishGitopsCfg(orchestrator.GitOpsConfig{BaseBranch: "main"})
	srv.repoPaths = orchestrator.RepoPathsConfig{
		Catalog:         catalogNamePath,
		ManagedClusters: "configuration/managed-clusters.yaml",
	}
	return srv
}

func catalogNameDo(t *testing.T, srv *Server, method, path string, body any) (int, map[string]any, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	withRole(req, "admin")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("%s %s: answer is not JSON: %v\n%s", method, path, err, w.Body.String())
	}
	return w.Code, resp, w.Body.String()
}

func catalogNameServer(t *testing.T) (*Server, *catalogNameFakeGit) {
	t.Helper()
	g := &catalogNameFakeGit{handlerFakeGitProvider: &handlerFakeGitProvider{files: catalogNameFiles()}}
	return newCatalogNameServer(t, g), g
}

func catalogNameWantError(t *testing.T, where string, resp map[string]any, want string) {
	t.Helper()
	if got, _ := resp["error"].(string); got != want {
		t.Errorf("%s: error\n  got:  %q\n  want: %q", where, got, want)
	}
}

func catalogNameBan(t *testing.T, where, body string, banned ...string) {
	t.Helper()
	for _, b := range banned {
		if strings.Contains(body, b) {
			t.Errorf("%s: the answer has %q in it: %s", where, b, body)
		}
	}
}

// An addon the catalog does not have is a 404, on both paths of the handler
// (simple fields go through gitops.UpdateCatalogEntry, complex fields walk
// the entries in the orchestrator).
func TestConfigureAddon_NotInCatalog_Is404_ByType_MFReview2(t *testing.T) {
	srv, _ := catalogNameServer(t)

	code, resp, _ := catalogNameDo(t, srv, http.MethodPatch, "/api/v1/addons/not-here", map[string]any{"version": "2.0.0"})
	if code != http.StatusNotFound {
		t.Fatalf("simple fields: status = %d, want 404", code)
	}
	catalogNameWantError(t, "simple fields", resp, `updating addon "not-here" in catalog: addon "not-here" not found in catalog`)

	code, resp, _ = catalogNameDo(t, srv, http.MethodPatch, "/api/v1/addons/not-here", map[string]any{"sync_options": []string{"CreateNamespace=true"}})
	if code != http.StatusNotFound {
		t.Fatalf("complex fields: status = %d, want 404", code)
	}
	catalogNameWantError(t, "complex fields", resp, `addon "not-here" not found in catalog`)
}

// A catalog read that failed is a Git failure: 502 with Sharko's sentence.
// It used to be a 404, because the text of the error says "not found in
// catalog" for any failed read. The Git host's words here say "not found"
// too, and they must not pick the answer or reach it.
func TestConfigureAddon_CatalogReadFailed_Is502Not404_MFReview2(t *testing.T) {
	srv, g := catalogNameServer(t)
	g.readFailPath = catalogNamePath
	g.readErr = errors.New("upstream proxy: resource not found")

	code, resp, body := catalogNameDo(t, srv, http.MethodPatch, "/api/v1/addons/cert-manager", map[string]any{"version": "2.0.0"})
	if code == http.StatusNotFound {
		t.Fatalf("status = 404: a failed catalog read was answered as an addon the catalog does not have.\nbody: %s", body)
	}
	if code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502\nbody: %s", code, body)
	}
	catalogNameWantError(t, "catalog read failed", resp,
		"Sharko could not read the add-on catalog configuration/addons-catalog.yaml from the main branch. The server log has more detail.")
	catalogNameBan(t, "catalog read failed", body, "upstream proxy", "resource not found", "not found in catalog")
}

var configureBranchFailed = regexp.MustCompile(`^Sharko could not create the branch configure-addon-cert-manager-[0-9a-f]{8} in Git, so it opened no pull request\. The server log has more detail\.$`)

// A Git step after the catalog edit that fails with "not found" in its words
// is a 502 about that step, not a 404 for the addon.
func TestConfigureAddon_LaterGitStepSaysNotFound_Is502_MFReview2(t *testing.T) {
	srv, g := catalogNameServer(t)
	g.branchErr = errors.New("upstream proxy: ref not found")

	code, resp, body := catalogNameDo(t, srv, http.MethodPatch, "/api/v1/addons/cert-manager", map[string]any{"version": "2.0.0"})
	if code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (a failed branch create is not a missing addon)\nbody: %s", code, body)
	}
	if got, _ := resp["error"].(string); !configureBranchFailed.MatchString(got) {
		t.Errorf("error = %q, want the branch sentence %s", got, configureBranchFailed)
	}
	catalogNameBan(t, "branch create failed", body, "upstream proxy", "ref not found", "not found in catalog")
}

// An addon the catalog already has is a 409 with code addon_already_exists.
func TestAddAddon_AlreadyInCatalog_Is409_ByType_MFReview2(t *testing.T) {
	srv, _ := catalogNameServer(t)

	code, resp, body := catalogNameDo(t, srv, http.MethodPost, "/api/v1/addons", map[string]any{
		"name": "cert-manager", "chart": "cert-manager", "repo_url": "https://charts.example.com", "version": "1.14.5", "dry_run": true,
	})
	if code != http.StatusConflict {
		t.Fatalf("status = %d, want 409\nbody: %s", code, body)
	}
	if got, _ := resp["code"].(string); got != "addon_already_exists" {
		t.Errorf("code = %q, want addon_already_exists", got)
	}
	catalogNameWantError(t, "already in catalog", resp, "cert-manager is already in your catalog")
}

var addBranchFailed = regexp.MustCompile(`^Sharko could not create the branch add-addon-new-one-[0-9a-f]{8} in Git, so it opened no pull request\. The server log has more detail\.$`)

// A Git step that fails with "already exists in catalog" in its words is a
// 502 about that step. The old word match answered it with the 409 for an
// addon the catalog already has.
func TestAddAddon_LaterGitStepSaysAlreadyExists_Is502_MFReview2(t *testing.T) {
	srv, g := catalogNameServer(t)
	// The pre-fetch of the chart's values goes to a server on this machine
	// that has no charts, so the add carries on with the small stub.
	allowThisMachineChartReposForTest(t)
	charts := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(charts.Close)
	g.branchErr = errors.New("upstream proxy: this ref already exists in catalog mirror")

	code, resp, body := catalogNameDo(t, srv, http.MethodPost, "/api/v1/addons", map[string]any{
		"name": "new-one", "chart": "new-one", "repo_url": charts.URL, "version": "1.0.0",
	})
	if code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (a failed branch create is not an addon the catalog already has)\nbody: %s", code, body)
	}
	if got, _ := resp["code"].(string); got == "addon_already_exists" {
		t.Errorf("code = addon_already_exists for a failed branch create")
	}
	if got, _ := resp["error"].(string); !addBranchFailed.MatchString(got) {
		t.Errorf("error = %q, want the branch sentence %s", got, addBranchFailed)
	}
	catalogNameBan(t, "branch create failed", body, "upstream proxy", "already in your catalog", "already exists in catalog")
}

// The sentinels the handlers use come out of gitops, and the text of each
// refusal is the one it always had.
func TestCatalogNameErrors_AreTyped_TextUnchanged_MFReview2(t *testing.T) {
	data := catalogNameFiles()[catalogNamePath]

	_, err := gitops.AddCatalogEntry(data, gitops.CatalogEntryInput{Name: "cert-manager", RepoURL: "https://charts.example.com", Chart: "cert-manager", Version: "1.0.0"})
	if !errors.Is(err, gitops.ErrAddonAlreadyInCatalog) || errors.Is(err, gitops.ErrAddonNotInCatalog) {
		t.Errorf("AddCatalogEntry duplicate: err = %v, want only ErrAddonAlreadyInCatalog", err)
	}
	if err == nil || err.Error() != `addon "cert-manager" already exists in catalog` {
		t.Errorf("AddCatalogEntry duplicate text = %v", err)
	}

	_, err = gitops.RemoveCatalogEntry(data, "not-here")
	if !errors.Is(err, gitops.ErrAddonNotInCatalog) || errors.Is(err, gitops.ErrAddonAlreadyInCatalog) {
		t.Errorf("RemoveCatalogEntry missing: err = %v, want only ErrAddonNotInCatalog", err)
	}
	if err == nil || err.Error() != `addon "not-here" not found in catalog` {
		t.Errorf("RemoveCatalogEntry missing text = %v", err)
	}

	_, err = gitops.UpdateCatalogEntry(data, "not-here", map[string]string{"version": "2.0.0"})
	if !errors.Is(err, gitops.ErrAddonNotInCatalog) {
		t.Errorf("UpdateCatalogEntry missing: err = %v, want ErrAddonNotInCatalog", err)
	}
	if err == nil || err.Error() != `addon "not-here" not found in catalog` {
		t.Errorf("UpdateCatalogEntry missing text = %v", err)
	}

	// A catalog that does not parse is not "not in the catalog".
	_, err = gitops.UpdateCatalogEntry([]byte("applicationsets: [\n"), "cert-manager", map[string]string{"version": "2.0.0"})
	if err == nil || errors.Is(err, gitops.ErrAddonNotInCatalog) {
		t.Errorf("UpdateCatalogEntry on a file that does not parse: err = %v, must not be ErrAddonNotInCatalog", err)
	}
}
