package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// LO-69: a registration that only opened a pull request must not say
// "Cluster registered:".
func TestAddCluster_OnlyAPullRequestOpenedDoesNotSayRegistered(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  "success",
			"cluster": map[string]any{"name": "prod-eu", "server": "https://x"},
			"git":     map[string]any{"mode": "pr", "pr_url": "https://git.example/pr/9", "merged": false},
		})
	})
	resetFlags(addClusterCmd)
	out, err := captureStdoutT(t, func() error { return addClusterCmd.RunE(addClusterCmd, []string{"prod-eu"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "PR opened, waiting for merge: https://git.example/pr/9") {
		t.Errorf("missing the waiting line:\n%s", out)
	}
	if !strings.Contains(out, "Cluster prod-eu is not registered yet. It is registered once the pull request is merged.") {
		t.Errorf("missing the not-yet line:\n%s", out)
	}
	if strings.Contains(out, "Cluster registered:") {
		t.Errorf("must not say registered while the pull request waits:\n%s", out)
	}
}

// A registration whose pull request was merged still says registered.
func TestAddCluster_MergedPullRequestSaysRegistered(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  "success",
			"cluster": map[string]any{"name": "prod-eu"},
			"git":     map[string]any{"mode": "pr", "pr_url": "https://git.example/pr/9", "merged": true},
		})
	})
	resetFlags(addClusterCmd)
	out, _ := captureStdoutT(t, func() error { return addClusterCmd.RunE(addClusterCmd, []string{"prod-eu"}) })
	if !strings.Contains(out, "Cluster registered:") {
		t.Errorf("merged registration should say registered:\n%s", out)
	}
}
