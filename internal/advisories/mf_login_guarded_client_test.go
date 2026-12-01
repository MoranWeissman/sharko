package advisories

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// mf_login_guarded_client_test.go — must-fix round (NO-LEFTOVERS-2026-11-29),
// AUTH-6. The advisories read index.yaml from the chart repository address
// in the catalog. With no client given, that fetch goes through the guarded
// client, so a chart repository on this machine is never reached.
func TestNewService_DefaultClientNeverReachesThisMachine(t *testing.T) {
	var hits atomic.Int64
	repo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("apiVersion: v1\nentries:\n  podinfo:\n  - version: \"6.8.0\"\n"))
	}))
	defer repo.Close()

	svc := NewService(nil)
	if _, err := svc.fallback.Get(context.Background(), repo.URL, "podinfo"); err == nil {
		t.Error("the release-notes fetch reached a chart repository on this machine")
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the chart repository on this machine got %d requests; want 0", n)
	}

	// Positive control: a plain client reaches the same repository, so the
	// refusal above is the check and not a broken server.
	plain := NewService(&http.Client{})
	if _, err := plain.fallback.Get(context.Background(), repo.URL, "podinfo"); err != nil {
		t.Fatalf("positive control: %v", err)
	}
	if hits.Load() == 0 {
		t.Fatal("positive control: the repository got no request")
	}
}
