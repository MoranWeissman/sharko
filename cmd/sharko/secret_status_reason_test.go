package main

import (
	"net/http"
	"strings"
	"testing"
)

// LO-84: the command says why, and says which run the numbers belong to.
func TestSecretStatus_SaysTheReasonAndTheRun(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		writeCLIJSON(t, w, map[string]any{
			"checked": 4, "errors": 2, "duration": "1s", "last_run": "2026-11-30T10:00:00Z",
			"last_error": "Sharko could not read the credentials for this cluster.", "last_error_cluster": "prod-eu",
		})
	})
	out, err := captureStdoutT(t, func() error { return secretStatusCmd.RunE(secretStatusCmd, nil) })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Errors:    2",
		"Reason:    Sharko could not read the credentials for this cluster. (cluster prod-eu)",
		"This is the first of 2 errors.",
		"(the numbers below are from that run only)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestSecretStatus_NeverRunSaysSo(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		writeCLIJSON(t, w, map[string]any{"checked": 0, "duration": ""})
	})
	out, _ := captureStdoutT(t, func() error { return secretStatusCmd.RunE(secretStatusCmd, nil) })
	if !strings.Contains(out, "Last run:  never. No run has finished since Sharko started.") || strings.Contains(out, "Reason:") {
		t.Errorf("wrong output:\n%s", out)
	}
}
