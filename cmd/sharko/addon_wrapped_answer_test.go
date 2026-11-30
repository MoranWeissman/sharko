package main

// PRE-SV-7: with no personal token the server wraps the answer of add-addon
// and configure-addon as {"result": ..., "attribution_warning": ...}. The
// commands read the top level only, so the pull request link was lost.

import (
	"net/http"
	"strings"
	"testing"
)

const wrappedAddonAnswer = `{"result":{"status":"success","git":{"pr_url":"https://git.example/org/repo/pull/12","branch":"sharko/add-podinfo"}},"attribution_warning":"no_per_user_pat"}`

func TestAddAddon_KeepsThePRLinkWhenTheAnswerIsWrapped_PRESV7(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(wrappedAddonAnswer))
	})
	resetFlags(addAddonCmd)
	setFlags(t, addAddonCmd, map[string]string{"chart": "podinfo", "repo": "https://charts.example/org/charts", "version": "6.7.1"})
	out, err := captureStdoutT(t, func() error { return addAddonCmd.RunE(addAddonCmd, []string{"podinfo"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "  Git: PR https://git.example/org/repo/pull/12\n") {
		t.Errorf("the pull request link is missing:\n%s", out)
	}
	if !strings.Contains(out, "  Note: the pull request was committed using Sharko's shared Git credential") {
		t.Errorf("the shared-credential note is missing:\n%s", out)
	}
}

func TestConfigureAddon_KeepsThePRLinkWhenTheAnswerIsWrapped_PRESV7(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(wrappedAddonAnswer))
	})
	resetFlags(configureAddonCmd)
	setFlags(t, configureAddonCmd, map[string]string{"version": "6.8.0"})
	out, err := captureStdoutT(t, func() error { return configureAddonCmd.RunE(configureAddonCmd, []string{"podinfo"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "  Git: PR https://git.example/org/repo/pull/12\n") {
		t.Errorf("the pull request link is missing:\n%s", out)
	}
}

func TestAddAddon_FlatAnswerStillPrintsTheLink_PRESV7(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"status":"success","git":{"pr_url":"https://git.example/org/repo/pull/13"}}`))
	})
	resetFlags(addAddonCmd)
	setFlags(t, addAddonCmd, map[string]string{"chart": "podinfo", "repo": "https://charts.example/org/charts", "version": "6.7.1"})
	out, err := captureStdoutT(t, func() error { return addAddonCmd.RunE(addAddonCmd, []string{"podinfo"}) })
	if err != nil || !strings.Contains(out, "  Git: PR https://git.example/org/repo/pull/13\n") || strings.Contains(out, "Note:") {
		t.Errorf("err=%v out:\n%s", err, out)
	}
}
