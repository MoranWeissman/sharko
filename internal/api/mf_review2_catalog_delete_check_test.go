package api

// MF review 2, finding 21: removing an add-on from the catalog (and its
// preview, and its impact report) first checks which clusters use it. When
// one cluster-addons file could not be read or was not valid, the answer
// said "Sharko could not make the change in Git", though nothing was being
// changed yet. A file that is not valid is now 422 cluster_file_invalid,
// and a file Git did not give back is a 502 that says which file and why.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-github/v68/github"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/testutil/rawleak"
)

// mfr2DeleteServer is the upgrade-walk repo with keda in the catalog too.
// keda is on no cluster, so a delete only has to check the cluster files.
func mfr2DeleteServer(t *testing.T) (*Server, *upgradeFakeGit) {
	t.Helper()
	srv, git := newUpgradeWalkServer(t)
	body, err := config.SaveAddonCatalog(config.AddonCatalogSpec{Addons: map[string]config.AddonCatalogEntry{
		"podinfo": {RepoURL: walkPodinfoRepo, Chart: "podinfo", Version: "6.7.1", Namespace: "podinfo"},
		"keda":    {RepoURL: "https://kedacore.github.io/charts", Chart: "keda", Version: "2.14.0", Namespace: "keda"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	git.files[config.AddonCatalogPath] = body
	return srv, git
}

func mfr2Delete(t *testing.T, srv *Server, body string) (int, map[string]interface{}, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/catalog/addons/keda", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	withRole(req, "admin")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)
	var out map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v: %s", err, w.Body.String())
	}
	return w.Code, out, w.Body.String()
}

var mfr2DeleteBodies = map[string]string{
	"preview":         `{"dry_run":true}`,
	"for real":        `{"yes":true}`,
	"no confirmation": `{}`,
}

func TestDeleteFromCatalog_ClusterFileNotValid_Is422ClusterFileInvalid(t *testing.T) {
	const want = "cluster-addons/spoke-2.yaml is not a valid cluster file, so Sharko could not check which clusters use keda. Nothing was changed. Fix that file in Git, then try again."
	if got := orchestrator.CatalogDeleteClusterFileInvalidMessage("cluster-addons/spoke-2.yaml", "keda"); got != want {
		t.Fatalf("CatalogDeleteClusterFileInvalidMessage changed:\n  %q", got)
	}
	for name, body := range mfr2DeleteBodies {
		t.Run(name, func(t *testing.T) {
			srv, git := mfr2DeleteServer(t)
			git.files["cluster-addons/spoke-2.yaml"] = []byte("apiVersion: sharko.dev/v1\nkind: ClusterAddons\naddons: [unclosed\n")

			code, out, raw := mfr2Delete(t, srv, body)
			if code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", code, raw)
			}
			if out["code"] != CodeClusterFileInvalid {
				t.Errorf("code = %v, want %q", out["code"], CodeClusterFileInvalid)
			}
			if out["error"] != want {
				t.Errorf("error =\n  %v\nwant\n  %q", out["error"], want)
			}
			for _, banned := range []string{"could not make the change in Git", "checking cluster usage", "parsing cluster-addons", "yaml:", "unclosed"} {
				if strings.Contains(raw, banned) {
					t.Errorf("the answer carries %q: %s", banned, raw)
				}
			}
			if len(git.prs) != 0 {
				t.Errorf("no pull request may be opened, got %v", git.prs)
			}
		})
	}
}

// clusterFileRefusedGit is a Git host that refuses to give back one file.
type clusterFileRefusedGit struct {
	*upgradeFakeGit
	path string
	err  error
}

func (g *clusterFileRefusedGit) GetFileContent(ctx context.Context, path, ref string) ([]byte, error) {
	if path == g.path {
		return nil, g.err
	}
	return g.upgradeFakeGit.GetFileContent(ctx, path, ref)
}

func TestDeleteFromCatalog_ClusterFileNotRead_SaysWhichFileAndWhy(t *testing.T) {
	const want = "Sharko could not read cluster-addons/spoke-2.yaml from the repository's default branch, so it could not check which clusters use keda. Nothing was changed. " +
		"The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."
	if got := orchestrator.CatalogDeleteClusterReadFailedMessage("cluster-addons/spoke-2.yaml", "", "keda") + orchestrator.GitHostNotAllowedReason; got != want {
		t.Fatalf("the read-failed sentence changed:\n  %q", got)
	}
	for name, body := range mfr2DeleteBodies {
		t.Run(name, func(t *testing.T) {
			srv, git := mfr2DeleteServer(t)
			u, _ := url.Parse("https://git.example.invalid/repos/acme/gitops/contents/cluster-addons/spoke-2.yaml")
			srv.connSvc.SetGitProviderOverride(&clusterFileRefusedGit{upgradeFakeGit: git, path: "cluster-addons/spoke-2.yaml", err: &github.ErrorResponse{
				Response: &http.Response{StatusCode: http.StatusForbidden, Request: &http.Request{Method: http.MethodGet, URL: u}},
				Message:  "zz-host-words",
			}})

			code, out, raw := mfr2Delete(t, srv, body)
			if code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502: %s", code, raw)
			}
			if out["error"] != want {
				t.Errorf("error =\n  %v\nwant\n  %q", out["error"], want)
			}
			for _, banned := range []string{"could not make the change in Git", "checking cluster usage", "zz-host-words", "git.example.invalid", "403"} {
				if rawleak.Contains(raw, banned) {
					t.Errorf("the answer carries %q: %s", banned, raw)
				}
			}
			if len(git.prs) != 0 {
				t.Errorf("no pull request may be opened, got %v", git.prs)
			}
		})
	}
}
