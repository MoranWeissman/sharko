package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// LO-91: the server now answers an un-adopt that did not happen with 502 (or
// 409), not 200. The command still says "failed", prints the plain sentence
// the server sends, and exits non-zero.
func TestUnadoptCluster_FailedAnswer_ExitsNonZeroWithThePlainSentence(t *testing.T) {
	const sentence = "Git commit failed during unadoption — nothing was changed on the cluster's ArgoCD connection"
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": sentence, "detail": "creating branch: refused", "name": "prod-eu", "status": "failed", "message": sentence,
		})
	})
	resetFlags(unadoptClusterCmd)
	setFlags(t, unadoptClusterCmd, map[string]string{"yes": "true"})
	out, err := captureStdoutT(t, func() error {
		return unadoptClusterCmd.RunE(unadoptClusterCmd, []string{"prod-eu"})
	})
	if err == nil {
		t.Fatalf("a failed un-adopt exited 0:\n%s", out)
	}
	if !strings.Contains(out, "Un-adopting cluster prod-eu... failed") {
		t.Fatalf("progress line does not say failed:\n%s", out)
	}
	if want := "API error (HTTP 502): " + sentence; err.Error() != want {
		t.Fatalf("error:\n%s\nwant:\n%s", err.Error(), want)
	}
}
