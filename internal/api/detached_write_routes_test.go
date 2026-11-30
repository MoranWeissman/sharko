package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/gitprovider"
)

// cancelOnPRGit is a Git host that, the moment a pull request is opened,
// does what closing the browser tab does: it cancels the request. It records
// whether the context the work was running on survived that.
type cancelOnPRGit struct {
	*upgradeFakeGit
	cancel      context.CancelFunc
	opened      int
	ctxSurvived bool
}

func (g *cancelOnPRGit) CreatePullRequest(ctx context.Context, title, body, head, base string) (*gitprovider.PullRequest, error) {
	pr, err := g.upgradeFakeGit.CreatePullRequest(ctx, title, body, head, base)
	g.opened++
	g.cancel() // the person closes the tab
	g.ctxSurvived = ctx.Err() == nil
	return pr, err
}

// SERVER-7: a write that is made of several steps (open the pull request,
// then record it) must run to the end when the tab closes after the pull
// request is open. Each route below cancels the request inside
// CreatePullRequest and then asks whether the work context was cut with it.
func TestMultiStepWrites_SurviveTheTabClosing_SERVER7(t *testing.T) {
	cases := []struct {
		name, method, path, body string
	}{
		{"remove a cluster", http.MethodDelete, "/api/v1/clusters/spoke-1", `{"yes":true,"cleanup":"all"}`},
		{"change a cluster's add-ons", http.MethodPatch, "/api/v1/clusters/spoke-1", `{"addons":{"podinfo":false}}`},
		{"turn an add-on off on a cluster (v4)", http.MethodDelete, "/api/v1/v4/clusters/spoke-1/addons/podinfo", `{"yes":true}`},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			srv, inner := newUpgradeWalkServerWithArgoClusters(t, []argocdStubCluster{{Name: "spoke-1", Server: "https://spoke-1.example.test"}})
			reqCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			git := &cancelOnPRGit{upgradeFakeGit: inner, cancel: cancel}
			srv.connSvc.SetGitProviderOverride(git)

			req := httptest.NewRequest(c.method, c.path, bytes.NewReader([]byte(c.body))).WithContext(reqCtx)
			req.Header.Set("Content-Type", "application/json")
			withRole(req, "admin")
			w := httptest.NewRecorder()
			NewRouter(srv, nil).ServeHTTP(w, req)

			if git.opened == 0 {
				t.Fatalf("no pull request was opened, so this route does not test anything: %d %s", w.Code, w.Body.String())
			}
			if !git.ctxSurvived {
				t.Errorf("closing the tab cut the work in two: the context the work ran on was cancelled with the request")
			}
		})
	}
}
