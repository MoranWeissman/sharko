package api

// ai_unsupported_provider_test.go — the e2e suite (tests/e2e/lifecycle/
// ai_test.go TestConfigValidate) expects a provider name Sharko does not
// support to be refused with 400 and the whole sentence
// "unsupported provider: <name>". It cannot run here, so this test pins the
// same answer on all three AI routes that take a provider.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAIRoutes_UnsupportedProviderIsA400WithTheWholeSentence(t *testing.T) {
	srv, h := walkCServer(t, "operator")
	admin := walkCLogin(t, srv, "root-admin")

	for _, path := range []string{"/api/v1/ai/config", "/api/v1/ai/test-config", "/api/v1/ai/provider"} {
		t.Run(path, func(t *testing.T) {
			rw := walkCCall(t, h, admin, http.MethodPost, path, map[string]string{"provider": "definitely-not-a-real-provider"})
			if rw.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rw.Code, rw.Body.String())
			}
			const want = "unsupported provider: definitely-not-a-real-provider"
			if got := walkCError(rw); got != want {
				t.Errorf("error = %q, want %q", got, want)
			}
			if strings.Contains(rw.Body.String(), `"status"`) {
				t.Errorf("answer must not be the old 200-style status:error body: %s", rw.Body.String())
			}
		})
	}
}

// An unknown secrets-provider type is a soft error: 200 with status:error and
// one plain sentence. The e2e suite (ai_test.go ProvidersTestConfig) pins the
// same sentence.
func TestProvidersTestConfig_UnknownTypeIsA200WithOneSentence(t *testing.T) {
	srv, h := walkCServer(t, "operator")
	admin := walkCLogin(t, srv, "root-admin")
	rw := walkCCall(t, h, admin, http.MethodPost, "/api/v1/providers/test-config", map[string]string{"type": "definitely-not-a-real-type"})
	if rw.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rw.Code, rw.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rw.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "error" {
		t.Errorf("status field = %v, want \"error\"", body["status"])
	}
	const want = "Sharko can't reach your secrets store. Check the connection settings and try again."
	if body["message"] != want {
		t.Errorf("message = %q, want %q", body["message"], want)
	}
	for _, banned := range []string{"unknown cluster-test provider type", "unknown provider type"} {
		if strings.Contains(rw.Body.String(), banned) {
			t.Errorf("answer carries old wording %q: %s", banned, rw.Body.String())
		}
	}
}
