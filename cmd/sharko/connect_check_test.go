package main

// connect_check_test.go — `sharko connect test` used to print "ok" for any
// 200, but the server always answers 200 and puts the result in git.status
// and argocd.status. `sharko connect` saved and switched to a connection
// without checking it. Now the test reads each part, shows the server's
// sentence and fails when a part failed; connect checks the Git details
// with /connections/test-credentials first and saves nothing when Git says no.

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

const connectGitSentence = "Sharko can't reach your Git host with this token. Check the token and try again."

func connectTestServer(t *testing.T, answer string) {
	t.Helper()
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/connections/test" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(answer))
			return
		}
		http.NotFound(w, r)
	})
}

func runConnectTest(t *testing.T) (string, error) {
	t.Helper()
	return captureStdoutT(t, func() error { return connectTestCmd.RunE(connectTestCmd, nil) })
}

func TestConnectTest_GitErrorFailsAndShowsTheServerSentence(t *testing.T) {
	connectTestServer(t, `{"git":{"status":"error","message":"`+connectGitSentence+`","request_id":"req-1"},"argocd":{"status":"not_tested","message":"ArgoCD was not tested."}}`)
	out, err := runConnectTest(t)
	if err == nil {
		t.Fatal("a failed Git test exited 0")
	}
	want := "the connection test found a problem with Git. Fix it, then run sharko connect again with the same name."
	if err.Error() != want {
		t.Errorf("error:\n got %q\nwant %q", err.Error(), want)
	}
	if !strings.Contains(out, "  Git:    failed. "+connectGitSentence+"\n") {
		t.Errorf("the server's sentence is missing:\n%s", out)
	}
	if !strings.Contains(out, "  ArgoCD: not tested. ArgoCD was not tested.\n") {
		t.Errorf("not_tested must be printed as not tested:\n%s", out)
	}
	// The old output: "Testing active connection... ok".
	if strings.Contains(out, "... ok") || strings.Contains(out, "ArgoCD: ok") || strings.Contains(out, "Git:    ok") {
		t.Errorf("a failed test printed ok:\n%s", out)
	}
}

func TestConnectTest_ArgoCDErrorFails(t *testing.T) {
	connectTestServer(t, `{"git":{"status":"ok"},"argocd":{"status":"error","message":"ArgoCD said no."}}`)
	out, err := runConnectTest(t)
	want := "the connection test found a problem with ArgoCD. Fix it, then run sharko connect again with the same name."
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
	if !strings.Contains(out, "  Git:    ok\n") || !strings.Contains(out, "  ArgoCD: failed. ArgoCD said no.\n") {
		t.Errorf("output:\n%s", out)
	}
}

func TestConnectTest_BothOK(t *testing.T) {
	connectTestServer(t, `{"git":{"status":"ok"},"argocd":{"status":"ok"}}`)
	out, err := runConnectTest(t)
	if err != nil {
		t.Fatalf("both ok, got %v", err)
	}
	if !strings.Contains(out, "  Git:    ok\n") || !strings.Contains(out, "  ArgoCD: ok\n") {
		t.Errorf("output:\n%s", out)
	}
}

func TestConnect_GitRefusedSavesNothing(t *testing.T) {
	var creates, actives, checks atomic.Int32
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/connections/test-credentials":
			checks.Add(1)
			_, _ = w.Write([]byte(`{"git":{"status":"error","message":"` + connectGitSentence + `"},"argocd":{"status":"ok"}}`))
		case "/api/v1/connections/":
			creates.Add(1)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		case "/api/v1/connections/active":
			actives.Add(1)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	})
	resetFlags(connectCmd)
	t.Cleanup(func() { resetFlags(connectCmd) })
	setFlags(t, connectCmd, map[string]string{
		"name": "prod", "git-provider": "github", "git-repo": "https://github.com/org/addons", "git-token": "wrong",
	})
	out, err := captureStdoutT(t, func() error { return connectCmd.RunE(connectCmd, nil) })
	want := "Sharko checked the Git details first and Git turned them down: Sharko can't reach your Git host with this token. Check the token and try again. Nothing was saved."
	if err == nil || err.Error() != want {
		t.Fatalf("error:\n got %v\nwant %q", err, want)
	}
	if checks.Load() != 1 || creates.Load() != 0 || actives.Load() != 0 {
		t.Errorf("checks=%d creates=%d actives=%d, want 1/0/0", checks.Load(), creates.Load(), actives.Load())
	}
	if strings.Contains(out, "wrong") {
		t.Errorf("the token was printed:\n%s", out)
	}
}

func TestConnect_GitOKSavesAndSwitches(t *testing.T) {
	var creates, actives atomic.Int32
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/connections/test-credentials":
			_, _ = w.Write([]byte(`{"git":{"status":"ok"},"argocd":{"status":"not_tested"}}`))
		case "/api/v1/connections/":
			creates.Add(1)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		case "/api/v1/connections/active":
			actives.Add(1)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	})
	resetFlags(connectCmd)
	t.Cleanup(func() { resetFlags(connectCmd) })
	setFlags(t, connectCmd, map[string]string{
		"name": "prod", "git-provider": "gitea", "git-repo": "https://gitea.example.com/org/addons", "git-token": "tok",
	})
	if _, err := captureStdoutT(t, func() error { return connectCmd.RunE(connectCmd, nil) }); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if creates.Load() != 1 || actives.Load() != 1 {
		t.Errorf("creates=%d actives=%d, want 1/1", creates.Load(), actives.Load())
	}
}

// The connect page says what the commands really do. It used to say
// connect "Replaces the current connection" (it adds one and makes it
// active) and left gitea out.
func TestConnectDocs_SayWhatTheCommandsDo(t *testing.T) {
	raw, err := os.ReadFile("../../docs/site/cli/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, want := range []string{
		"Adds a connection and makes it the active one. A connection with the same name is replaced.",
		"If Git turns them down, the command shows the server's reason and saves nothing.",
		"| `--git-provider <provider>` | `github`, `azuredevops` or `gitea` (required) |",
		"The command exits with code 1 when Git or ArgoCD failed.",
		"Error: " + fmt.Sprintf(connectTestFailedSentence, "ArgoCD"),
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("commands.md is missing %q", want)
		}
	}
	for _, old := range []string{
		"Replaces the current connection.",
		"| `--git-provider <provider>` | `github` or `azuredevops` (required) |",
		"Test the current active connection (validates credentials and repo access).",
	} {
		if strings.Contains(doc, old) {
			t.Errorf("commands.md has the old wrong line %q", old)
		}
	}
}
