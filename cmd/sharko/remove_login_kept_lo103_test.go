package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// LO-103: `sharko remove-cluster` prints where the cluster's login stays in
// AWS Secrets Manager or in a Kubernetes Secret, both when the removal is
// done and while its pull request waits.

const lo103CLILine = `Sharko does not delete this cluster's login. It stays in AWS Secrets Manager in region eu-west-1, under the name "clusters/prod-eu" or "prod-eu". Delete it there if you no longer need it. Until it is deleted in AWS, Test Secrets Store still counts it, and adding clusters from the secrets store offers this cluster again.`

const lo103CLIK8sLine = `Sharko does not delete this cluster's login. It stays in the Kubernetes Secret "prod-eu" in namespace cluster-logins. Delete it there if you no longer need it. While it is there, Test Secrets Store can still count it, and adding clusters from the secrets store can offer this cluster again.`

func TestRemoveCluster_PrintsWhereTheLoginStays_LO103(t *testing.T) {
	type tc struct {
		body map[string]interface{}
		line string
	}
	done := func() map[string]interface{} {
		return map[string]interface{}{"name": "prod-eu", "status": "success", "git": map[string]interface{}{"pr_url": "https://example.invalid/pr/1", "merged": true}}
	}
	waiting := func() map[string]interface{} {
		return map[string]interface{}{"name": "prod-eu", "status": "success", "git": map[string]interface{}{"pr_url": "https://example.invalid/pr/1", "merged": false}}
	}
	cases := map[string]tc{
		"done":                       {done(), lo103CLILine},
		"waiting":                    {waiting(), lo103CLILine},
		"done, Kubernetes Secret":    {done(), lo103CLIK8sLine},
		"waiting, Kubernetes Secret": {waiting(), lo103CLIK8sLine},
	}
	for name, c := range cases {
		body, line := c.body, c.line
		t.Run(name, func(t *testing.T) {
			body["login_kept"] = line
			startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(body)
			})
			resetFlags(removeClusterCmd)
			setFlags(t, removeClusterCmd, map[string]string{"yes": "true"})
			out, err := captureStdoutT(t, func() error {
				return removeClusterCmd.RunE(removeClusterCmd, []string{"prod-eu"})
			})
			_ = err
			if !strings.Contains(out, "  "+line+"\n") {
				t.Errorf("remove-cluster does not say where the login stays:\n%s", out)
			}
		})
	}
}

func TestRemoveCluster_NoLoginLineWhenTheServerSendsNone_LO103(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"name": "prod-eu", "status": "success"})
	})
	resetFlags(removeClusterCmd)
	setFlags(t, removeClusterCmd, map[string]string{"yes": "true"})
	out, _ := captureStdoutT(t, func() error {
		return removeClusterCmd.RunE(removeClusterCmd, []string{"prod-eu"})
	})
	if strings.Contains(out, "AWS Secrets Manager") {
		t.Errorf("no login line expected:\n%s", out)
	}
}
