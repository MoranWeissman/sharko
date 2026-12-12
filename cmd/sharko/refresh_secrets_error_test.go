package main

// refresh_secrets_error_test.go — refresh-secrets used to drop the server's
// answer and say only "unexpected status 503". The server's sentence says
// why, so it is shown as is.

import (
	"net/http"
	"strings"
	"testing"
)

func TestRefreshSecrets_ShowsTheServerSentence(t *testing.T) {
	const sentence = "The part of Sharko that delivers addon secrets to your clusters is not running on this server."
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/secrets/reconcile" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"` + sentence + `"}`))
			return
		}
		http.NotFound(w, r)
	})
	_, err := captureStdoutT(t, func() error { return refreshSecretsCmd.RunE(refreshSecretsCmd, nil) })
	if err == nil {
		t.Fatal("a 503 was reported as success")
	}
	want := "API error (HTTP 503): " + sentence
	if err.Error() != want {
		t.Errorf("error:\n got %q\nwant %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), "unexpected status") {
		t.Errorf("the old wording came back: %q", err.Error())
	}
}
