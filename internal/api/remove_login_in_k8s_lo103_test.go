package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/models"
)

// LO-103, the Kubernetes Secrets backend: removing a cluster whose login is
// read from a Kubernetes Secret leaves that Secret alone, the same as AWS.
// The remove screen and the remove result now say so, and give the Secret's
// name and namespace. Nothing about AWS is said for this backend.

const lo103K8sWhere = `Sharko does not delete this cluster's login. It stays in the Kubernetes Secret "prod-eu" in namespace cluster-logins. Delete it there if you no longer need it.`

const lo103K8sAfter = "While it is there, Test Secrets Store can still count it, and adding clusters from the secrets store can offer this cluster again."

const lo103K8sMeans = "Sharko did not put this login there, so it does not delete it. " + lo103K8sAfter

var lo103K8s = &models.ProviderConfig{Type: "k8s-secrets", Namespace: "cluster-logins"}

// lo103BannedForK8s is what the Kubernetes line must never say: it is not AWS.
var lo103BannedForK8s = []string{"AWS", "Secrets Manager", "Until it is deleted in AWS", "under the name", "region"}

func lo103NoAWSWords(t *testing.T, what, text string) {
	t.Helper()
	for _, banned := range lo103BannedForK8s {
		if strings.Contains(text, banned) {
			t.Errorf("%s talks about AWS (%q): %q", what, banned, text)
		}
	}
}

func TestUnregisterConsequences_SaysTheLoginStaysInAKubernetesSecret_LO103(t *testing.T) {
	for _, tc := range []struct{ source, providerType string }{
		{"secret-kubeconfig", "k8s-secrets"},
		{"eks-token", "k8s-secrets"},
		{"secret-kubeconfig", "kubernetes"},
	} {
		t.Run(tc.source+"/"+tc.providerType, func(t *testing.T) {
			provider := &models.ProviderConfig{Type: tc.providerType, Namespace: "cluster-logins"}
			_, router := lo103Server(t, lo103GP("clusters:\n  - name: prod-eu\n    credsSource: "+tc.source+"\n    labels: {}\n"), provider)
			resp := lo103Consequences(t, router)
			c := consequenceByID(resp, "login-in-k8s-secret")
			if c == nil {
				t.Fatalf("the remove screen says nothing about the login left in the Kubernetes Secret: %+v", resp.Consequences)
			}
			if c.Title != "Its login stays in a Kubernetes Secret" {
				t.Errorf("title = %q", c.Title)
			}
			if c.Detail != lo103K8sWhere {
				t.Errorf("detail =\n  %q\nwant\n  %q", c.Detail, lo103K8sWhere)
			}
			if c.WhatItMeans != lo103K8sMeans {
				t.Errorf("what_it_means =\n  %q\nwant\n  %q", c.WhatItMeans, lo103K8sMeans)
			}
			if c.Severity != "info" {
				t.Errorf("severity = %q, want info", c.Severity)
			}
			if aws := consequenceByID(resp, "login-in-aws"); aws != nil {
				t.Errorf("a Kubernetes Secrets backend got the AWS line: %+v", aws)
			}
			lo103NoAWSWords(t, "the Kubernetes line", c.Title+" "+c.Detail+" "+c.WhatItMeans)
		})
	}
}

// A stored secret path is the Secret name Sharko reads. A connection with no
// namespace reads the "sharko" namespace, so that is the namespace given.
func TestUnregisterConsequences_KubernetesSecretNameAndDefaultNamespace_LO103(t *testing.T) {
	gp := lo103GP("clusters:\n  - name: prod-eu\n    secretPath: prod-eu-login\n    credsSource: secret-kubeconfig\n    labels: {}\n")
	_, router := lo103Server(t, gp, &models.ProviderConfig{Type: "k8s-secrets"})
	c := consequenceByID(lo103Consequences(t, router), "login-in-k8s-secret")
	if c == nil {
		t.Fatal("no login-in-k8s-secret consequence")
	}
	want := `Sharko does not delete this cluster's login. It stays in the Kubernetes Secret "prod-eu-login" in namespace sharko. Delete it there if you no longer need it.`
	if c.Detail != want {
		t.Errorf("detail =\n  %q\nwant\n  %q", c.Detail, want)
	}
}

// A pasted login lives in ArgoCD, not in the Kubernetes Secrets backend.
func TestUnregisterConsequences_NoKubernetesLineForAPastedLogin_LO103(t *testing.T) {
	_, router := lo103Server(t, lo103GP("clusters:\n  - name: prod-eu\n    credsSource: inline-kubeconfig\n    labels: {}\n"), lo103K8s)
	resp := lo103Consequences(t, router)
	if c := consequenceByID(resp, "login-in-k8s-secret"); c != nil {
		t.Errorf("a pasted login is not in a Kubernetes Secret; got %+v", c)
	}
}

func TestRemoveCluster_ResultSaysTheLoginStaysInAKubernetesSecret_LO103(t *testing.T) {
	want := lo103K8sWhere + " " + lo103K8sAfter
	for name, body := range map[string]map[string]interface{}{
		"preview": {"yes": true, "dry_run": true},
		"removal": {"yes": true, "cleanup": "git"},
	} {
		t.Run(name, func(t *testing.T) {
			_, router := lo103Server(t, lo103GP("clusters:\n  - name: prod-eu\n    credsSource: secret-kubeconfig\n    labels: {}\n"), lo103K8s)
			code, out := lo103Remove(t, router, body)
			if code != http.StatusOK && code != http.StatusMultiStatus {
				t.Fatalf("status = %d, body = %v", code, out)
			}
			if out["login_kept"] != want {
				t.Errorf("login_kept =\n  %q\nwant\n  %q\n(body %v)", out["login_kept"], want, out)
			}
			got, _ := out["login_kept"].(string)
			lo103NoAWSWords(t, "login_kept", got)
		})
	}
}

func TestRemoveCluster_NoKubernetesLoginLineForAPastedLogin_LO103(t *testing.T) {
	_, router := lo103Server(t, lo103GP("clusters:\n  - name: prod-eu\n    credsSource: inline-kubeconfig\n    labels: {}\n"), lo103K8s)
	code, out := lo103Remove(t, router, map[string]interface{}{"yes": true, "dry_run": true})
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %v", code, out)
	}
	if _, has := out["login_kept"]; has {
		t.Errorf("a pasted login is not in a Kubernetes Secret; login_kept = %v", out["login_kept"])
	}
}
