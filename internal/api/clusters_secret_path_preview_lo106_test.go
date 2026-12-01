package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// LO-106: changing a cluster's secret name (the UI's "Secret name" field,
// secret_path in the API). The preview listed the file with no change lines,
// so it could not show what changes, and the pull request title used the API
// field name: "Update secret_path for cluster X". The preview now shows the
// lines that change, and the title says what happens in the UI's words.

func TestSecretNameOperation_Words_LO106(t *testing.T) {
	if got := secretNameOperation("prod-eu", "clusters/prod/prod-eu"); got != "change the secret name for cluster prod-eu" {
		t.Errorf("change = %q", got)
	}
	if got := secretNameOperation("prod-eu", ""); got != "set the secret name for cluster prod-eu back to the cluster name" {
		t.Errorf("clear = %q", got)
	}
}

const lo106OldTitleWords = "Update secret_path"

// lo106TitleGP records the title of every pull request it is asked to open.
type lo106TitleGP struct {
	*secretPathFakeGP
	mu     sync.Mutex
	titles []string
}

func (g *lo106TitleGP) CreatePullRequest(ctx context.Context, title, body, head, base string) (*gitprovider.PullRequest, error) {
	g.mu.Lock()
	g.titles = append(g.titles, title)
	g.mu.Unlock()
	return g.secretPathFakeGP.CreatePullRequest(ctx, title, body, head, base)
}

func lo106Server(t *testing.T, managedClusters string) (*Server, http.Handler, *lo106TitleGP) {
	t.Helper()
	base := newSecretPathFakeGP(map[string][]byte{
		orchestrator.BootstrapRootAppPath:  []byte("kind: Application\n"), // makes this a v4 repo
		orchestrator.V4ManagedClustersPath: []byte(managedClusters),
	})
	srv, router, _ := secretPathTestServer(t, base)
	gp := &lo106TitleGP{secretPathFakeGP: base}
	srv.connSvc.SetGitProviderOverride(gp)
	return srv, router, gp
}

// lo106Title is the title a pull request gets: the commit prefix, then the
// words for what it does.
func lo106Title(srv *Server, words string) string {
	return srv.gitopsConfig().CommitPrefix + " " + words
}

func lo106Patch(t *testing.T, router http.Handler, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	r := httptest.NewRequest(http.MethodPatch, "/api/v1/clusters/prod-eu", strings.NewReader(string(raw)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Sharko-User", "admin-user")
	r.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

type lo106DryRun struct {
	DryRun struct {
		PRTitle      string `json:"pr_title"`
		FilesToWrite []struct {
			Path   string `json:"path"`
			Action string `json:"action"`
			Diff   string `json:"diff"`
		} `json:"files_to_write"`
	} `json:"dry_run"`
}

func lo106HasLine(diff, prefix, text string) bool {
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, prefix) && !strings.HasPrefix(line, prefix+prefix+prefix) && strings.Contains(line, text) {
			return true
		}
	}
	return false
}

func TestSecretPathPreview_ShowsTheLinesThatChange_LO106(t *testing.T) {
	srv, router, gp := lo106Server(t, "clusters:\n  - name: prod-eu\n    secretPath: clusters/old/prod-eu\n")

	w := lo106Patch(t, router, map[string]interface{}{"secret_path": "clusters/prod/prod-eu", "dry_run": true})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	var resp lo106DryRun
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.DryRun.FilesToWrite) != 1 {
		t.Fatalf("files_to_write = %+v, want one file", resp.DryRun.FilesToWrite)
	}
	f := resp.DryRun.FilesToWrite[0]
	if f.Path != orchestrator.V4ManagedClustersPath || f.Action != "update" {
		t.Errorf("file = %s %s, want %s update", f.Path, f.Action, orchestrator.V4ManagedClustersPath)
	}
	if !lo106HasLine(f.Diff, "-", "secretPath: clusters/old/prod-eu") {
		t.Errorf("the preview does not show the old secret name going away:\n%s", f.Diff)
	}
	if !lo106HasLine(f.Diff, "+", "secretPath: clusters/prod/prod-eu") {
		t.Errorf("the preview does not show the new secret name:\n%s", f.Diff)
	}

	want := lo106Title(srv, "change the secret name for cluster prod-eu")
	if resp.DryRun.PRTitle != want {
		t.Errorf("pr_title = %q, want %q", resp.DryRun.PRTitle, want)
	}
	if strings.Contains(resp.DryRun.PRTitle, lo106OldTitleWords) || strings.Contains(resp.DryRun.PRTitle, "secret_path") {
		t.Errorf("pr_title still uses the API field name: %q", resp.DryRun.PRTitle)
	}
	if gp.wrote(orchestrator.V4ManagedClustersPath) || len(gp.titles) != 0 {
		t.Error("a preview must not write a file or open a pull request")
	}
}

func TestSecretPathPreview_ClearingTheName_LO106(t *testing.T) {
	srv, router, _ := lo106Server(t, "clusters:\n  - name: prod-eu\n    secretPath: clusters/old/prod-eu\n")

	w := lo106Patch(t, router, map[string]interface{}{"secret_path": "", "dry_run": true})
	var resp lo106DryRun
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	want := lo106Title(srv, "set the secret name for cluster prod-eu back to the cluster name")
	if resp.DryRun.PRTitle != want {
		t.Errorf("pr_title = %q, want %q", resp.DryRun.PRTitle, want)
	}
	if len(resp.DryRun.FilesToWrite) != 1 || !lo106HasLine(resp.DryRun.FilesToWrite[0].Diff, "-", "secretPath: clusters/old/prod-eu") {
		t.Errorf("the preview does not show the secret name going away: %+v", resp.DryRun.FilesToWrite)
	}
}

// The pull request a real change opens carries the same title as the preview.
// The new name is not in the title: the same words make the branch name.
func TestSecretPathChange_PullRequestTitle_LO106(t *testing.T) {
	srv, router, gp := lo106Server(t, "clusters:\n  - name: prod-eu\n")

	w := lo106Patch(t, router, map[string]interface{}{"secret_path": "clusters/prod/prod-eu"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	gp.mu.Lock()
	titles := append([]string(nil), gp.titles...)
	gp.mu.Unlock()
	want := lo106Title(srv, "change the secret name for cluster prod-eu")
	if len(titles) != 1 || titles[0] != want {
		t.Errorf("pull request titles = %q, want [%q]", titles, want)
	}
	if strings.Contains(w.Body.String(), "secret_path updated") || strings.Contains(strings.Join(titles, " "), "secret_path") {
		t.Errorf("the answer or the title still uses the API field name: %s %q", w.Body.String(), titles)
	}
}
