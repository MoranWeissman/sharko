package api

import (
	"net/http"
	"strings"
	"testing"
)

// CT-10: remove-cluster with a cleanup value that is not all, git or none
// answered 502 (a gateway error). It is the caller's mistake, so it is 400,
// with the same sentence.
func TestRemoveCluster_UnknownCleanupAnswers400WithTheSentence_CT10(t *testing.T) {
	_, router := lo103Server(t, lo103GP("clusters:\n  - name: prod-eu\n    credsSource: secret-kubeconfig\n    labels: {}\n"), lo103K8s)
	code, out := lo103Remove(t, router, map[string]interface{}{"yes": true, "cleanup": "bogus"})
	if code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %v)", code, out)
	}
	const want = `invalid cleanup scope "bogus": must be all, git, or none`
	got, _ := out["error"].(string)
	if got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	if strings.Contains(got, "Sharko could not") || out["failed_step"] != nil {
		t.Errorf("answer still looks like a gateway failure: %v", out)
	}
}
