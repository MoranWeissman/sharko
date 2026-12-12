package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/ai"
)

// A provider that says no to the key or the credit during a chat answers 502
// with the provider's plain sentence. A provider with a problem of its own, or
// one that asks to slow down, stays 500: trying again can help there.
func TestAgentChat_ProviderAnswer_Status(t *testing.T) {
	cases := []struct {
		name       string
		providerSt int
		said       string
		wantStatus int
	}{
		{"no credit 402", 402, `{"error":"Your credit balance is too low"}`, http.StatusBadGateway},
		{"bad key 400", 400, `{"error":{"message":"API key not valid"}}`, http.StatusBadGateway},
		{"bad key 401", 401, `{"error":"nope"}`, http.StatusBadGateway},
		{"rate limit 429", 429, `{"error":"slow down"}`, http.StatusInternalServerError},
		{"provider down 503", 503, `{"error":"overloaded"}`, http.StatusInternalServerError},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gp, argo := newV4RepoFixture(t)
			srv := newTestServerWithArgocd(t, argo.URL, "fake-token")
			srv.connSvc.SetGitProviderOverride(gp)
			llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.providerSt)
				_, _ = w.Write([]byte(c.said))
			}))
			defer llm.Close()
			srv.aiClient = ai.NewClient(ai.Config{Provider: ai.ProviderOllama, OllamaURL: llm.URL, OllamaModel: "test"})

			code, out := chatAs(t, srv, "admin", "admin", "", "hello")
			if code != c.wantStatus {
				t.Fatalf("status = %d, want %d; body=%v", code, c.wantStatus, out)
			}
			if !strings.Contains(out["error"], "The provider said:") {
				t.Errorf("error = %q, want the provider's own sentence", out["error"])
			}
			if strings.Contains(strings.ToLower(out["error"]), "try again") {
				t.Errorf("error = %q, must not say try again", out["error"])
			}
		})
	}
}
