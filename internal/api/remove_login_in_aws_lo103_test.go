package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// LO-103: removing a cluster whose login lives in AWS Secrets Manager left
// that login in AWS with no word on screen. Sharko did not put it there, so
// it does not delete it. The remove screen (the consequences read) and the
// remove result now say plainly that it stays, and where.

const lo103Where = `Sharko does not delete this cluster's login. It stays in AWS Secrets Manager in region eu-west-1, under the name "clusters/prod-eu" or "prod-eu". Delete it there if you no longer need it.`

const lo103After = "Until it is deleted in AWS, Test Secrets Store still counts it, and adding clusters from the secrets store offers this cluster again."

const lo103Means = "Sharko did not put this login in AWS, so it does not delete it. " + lo103After

func lo103GP(registry string) *takeoverFakeGP {
	gp := newTakeoverFakeGP()
	gp.files[orchestrator.V4ManagedClustersPath] = []byte(registry)
	return gp
}

// lo103Server is the takeover test server with the given backend block on its
// active connection.
func lo103Server(t *testing.T, gp *takeoverFakeGP, provider *models.ProviderConfig) (*Server, http.Handler) {
	t.Helper()
	lo101Env(t)
	srv, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{takenOverSecret()}, fakeAppSetReader{})
	if err := srv.connSvc.Create(models.CreateConnectionRequest{
		Name:     "takeover-test",
		Git:      models.GitRepoConfig{Provider: models.GitProviderGitHub, Owner: "o", Repo: "r"},
		Argocd:   models.ArgocdConfig{ServerURL: "https://argocd.invalid", Token: "t", Insecure: true},
		Provider: provider,
	}); err != nil {
		t.Fatalf("save the backend on the connection: %v", err)
	}
	if err := srv.connSvc.SetActive("takeover-test"); err != nil {
		t.Fatalf("activate connection: %v", err)
	}
	srv.connSvc.SetGitProviderOverride(gp)
	if got := srv.connSvc.GetProviderConfig(); got == nil || got.Type != provider.Type {
		t.Fatalf("setup: the backend is not on the active connection: %+v", got)
	}
	return srv, router
}

var lo103AWS = &models.ProviderConfig{Type: "aws-sm", Region: "eu-west-1", Prefix: "clusters/"}

func lo103Consequences(t *testing.T, router http.Handler) UnregisterConsequencesResponse {
	t.Helper()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/unregister/consequences", "operator", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("consequences: got %d (body=%s)", w.Code, w.Body.String())
	}
	var resp UnregisterConsequencesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return resp
}

func TestUnregisterConsequences_SaysTheLoginStaysInAWS_LO103(t *testing.T) {
	for _, source := range []string{"eks-token", "secret-kubeconfig"} {
		t.Run(source, func(t *testing.T) {
			_, router := lo103Server(t, lo103GP("clusters:\n  - name: prod-eu\n    credsSource: "+source+"\n    labels: {}\n"), lo103AWS)
			resp := lo103Consequences(t, router)
			c := consequenceByID(resp, "login-in-aws")
			if c == nil {
				t.Fatalf("the remove screen says nothing about the login left in AWS: %+v", resp.Consequences)
			}
			if c.Title != "Its login stays in AWS Secrets Manager" {
				t.Errorf("title = %q", c.Title)
			}
			if c.Detail != lo103Where {
				t.Errorf("detail =\n  %q\nwant\n  %q", c.Detail, lo103Where)
			}
			if c.WhatItMeans != lo103Means {
				t.Errorf("what_it_means =\n  %q\nwant\n  %q", c.WhatItMeans, lo103Means)
			}
			if c.Severity != "info" {
				t.Errorf("severity = %q, want info", c.Severity)
			}
		})
	}
}

// A stored secret path is the name Sharko reads, so it is the name the
// sentence gives. With no prefix there is only one name.
func TestUnregisterConsequences_LoginNameFollowsTheSecretPath_LO103(t *testing.T) {
	gp := lo103GP("clusters:\n  - name: prod-eu\n    secretPath: team-a/prod-eu-login\n    credsSource: secret-kubeconfig\n    labels: {}\n")
	_, router := lo103Server(t, gp, &models.ProviderConfig{Type: "aws-sm", Region: "us-east-1"})
	c := consequenceByID(lo103Consequences(t, router), "login-in-aws")
	if c == nil {
		t.Fatal("no login-in-aws consequence")
	}
	want := `Sharko does not delete this cluster's login. It stays in AWS Secrets Manager in region us-east-1, under the name "team-a/prod-eu-login". Delete it there if you no longer need it.`
	if c.Detail != want {
		t.Errorf("detail =\n  %q\nwant\n  %q", c.Detail, want)
	}
}

// The line is only there when the login really is in AWS: a pasted login
// lives in ArgoCD, and a Kubernetes Secrets backend is not AWS.
func TestUnregisterConsequences_NoAWSLineWhenTheLoginIsNotInAWS_LO103(t *testing.T) {
	cases := map[string]struct {
		registry string
		provider *models.ProviderConfig
	}{
		"pasted login":     {"clusters:\n  - name: prod-eu\n    credsSource: inline-kubeconfig\n    labels: {}\n", lo103AWS},
		"kubernetes store": {"clusters:\n  - name: prod-eu\n    credsSource: secret-kubeconfig\n    labels: {}\n", &models.ProviderConfig{Type: "k8s-secrets", Namespace: "sharko"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, router := lo103Server(t, lo103GP(tc.registry), tc.provider)
			resp := lo103Consequences(t, router)
			if c := consequenceByID(resp, "login-in-aws"); c != nil {
				t.Errorf("no AWS line expected, got %+v", c)
			}
			for _, c := range resp.Consequences {
				if strings.Contains(c.Detail+c.WhatItMeans, "AWS Secrets Manager") {
					t.Errorf("consequence %q talks about AWS: %+v", c.ID, c)
				}
			}
		})
	}
}

func lo103Remove(t *testing.T, router http.Handler, body map[string]interface{}) (int, map[string]interface{}) {
	t.Helper()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodDelete, "/api/v1/clusters/prod-eu", "admin", body))
	var out map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestRemoveCluster_ResultSaysTheLoginStaysInAWS_LO103(t *testing.T) {
	want := lo103Where + " " + lo103After
	for name, body := range map[string]map[string]interface{}{
		"preview": {"yes": true, "dry_run": true},
		"removal": {"yes": true, "cleanup": "git"},
	} {
		t.Run(name, func(t *testing.T) {
			_, router := lo103Server(t, lo103GP("clusters:\n  - name: prod-eu\n    credsSource: eks-token\n    labels: {}\n"), lo103AWS)
			code, out := lo103Remove(t, router, body)
			if code != http.StatusOK && code != http.StatusMultiStatus {
				t.Fatalf("status = %d, body = %v", code, out)
			}
			if out["login_kept"] != want {
				t.Errorf("login_kept =\n  %q\nwant\n  %q\n(body %v)", out["login_kept"], want, out)
			}
		})
	}
}

func TestRemoveCluster_NoLoginLineForAPastedLogin_LO103(t *testing.T) {
	_, router := lo103Server(t, lo103GP("clusters:\n  - name: prod-eu\n    credsSource: inline-kubeconfig\n    labels: {}\n"), lo103AWS)
	code, out := lo103Remove(t, router, map[string]interface{}{"yes": true, "dry_run": true})
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %v", code, out)
	}
	if _, has := out["login_kept"]; has {
		t.Errorf("a pasted login is not in AWS; login_kept = %v", out["login_kept"])
	}
}
