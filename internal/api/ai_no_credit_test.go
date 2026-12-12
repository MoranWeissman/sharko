package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Walk C4: a valid key on an account with no credit answers 402. The test
// call says so, and marks key_accepted so the form lets the admin save.
// A refused key (401) must not carry the mark.
func TestAITestConfig_402_KeyAcceptedMark(t *testing.T) {
	for _, tc := range []struct {
		status       int
		body         string
		wantAccepted bool
		wantMessage  string
	}{
		{402, `{"error":{"message":"Your prepayment credits are depleted."}}`, true,
			`custom-openai returned 402: the provider took the API key, but the account has no credit left. Add credit or billing at the provider. The provider said: "Your prepayment credits are depleted."`},
		{401, `{"error":{"message":"bad key"}}`, false,
			`custom-openai returned 401: the provider refused the API key. The provider said: "bad key"`},
	} {
		llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		srv := newFleetTestServer(t)
		body, _ := json.Marshal(map[string]string{"provider": "custom-openai", "api_key": "k-123456789", "model": "m", "base_url": llm.URL})
		w := httptest.NewRecorder()
		srv.handleTestAIConfig(w, httptest.NewRequest(http.MethodPost, "/api/v1/ai/test-config", bytes.NewReader(body)))
		llm.Close()

		var got map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if got["status"] != "error" || got["message"] != tc.wantMessage {
			t.Errorf("%d: answer %v\nwant message %q", tc.status, got, tc.wantMessage)
		}
		accepted, _ := got["key_accepted"].(bool)
		if accepted != tc.wantAccepted {
			t.Errorf("%d: key_accepted = %v, want %v (%v)", tc.status, accepted, tc.wantAccepted, got)
		}
	}
}
