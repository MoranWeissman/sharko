package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func runCatalogAdd(t *testing.T, status int, body map[string]any) (string, error) {
	t.Helper()
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	})
	resetFlags(addToCatalogCmd)
	setFlags(t, addToCatalogCmd, map[string]string{"version": "1.0.0"})
	return captureStdoutT(t, func() error { return addToCatalogCmd.RunE(addToCatalogCmd, []string{"cert-manager"}) })
}

// LO-78 and LO-79: with no personal token the answer is wrapped. The command
// must still say what happened, and must never print the code word.
func TestAddToCatalog_NoPersonalTokenStillSaysDoneAndNeverPrintsTheCodeWord(t *testing.T) {
	out, err := runCatalogAdd(t, 201, map[string]any{
		"result":              map[string]any{"pr_url": "https://git.example/pr/3", "added": []string{"cert-manager"}},
		"attribution_warning": "no_per_user_pat",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Review and merge: https://git.example/pr/3") {
		t.Errorf("missing the pull request link:\n%s", out)
	}
	if !strings.Contains(out, "shared Git credential, not one tied to you") {
		t.Errorf("missing the plain note:\n%s", out)
	}
	if strings.Contains(out, "no_per_user_pat") {
		t.Errorf("code word printed:\n%s", out)
	}
}

// The wrapped "already in the catalog" answer (HTTP 200) must not say failed.
func TestAddToCatalog_NoPersonalTokenAlreadyThereDoesNotSayFailed(t *testing.T) {
	out, err := runCatalogAdd(t, 200, map[string]any{
		"result": map[string]any{
			"already_in_catalog": []string{"cert-manager"},
			"message":            "cert-manager is already in the catalog.",
		},
		"attribution_warning": "no_per_user_pat",
	})
	if err != nil {
		t.Fatalf("an addon that is already there is not an error: %v", err)
	}
	if strings.Contains(out, "failed") || strings.Contains(out, "no_per_user_pat") {
		t.Errorf("wrong wording:\n%s", out)
	}
	if !strings.Contains(out, "nothing to do") || !strings.Contains(out, "cert-manager is already in the catalog.") {
		t.Errorf("missing the plain answer:\n%s", out)
	}
}
