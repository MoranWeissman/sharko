package main

// Leftovers LO-24 and LO-25. A user whose password someone else knows must
// pick a new one at the next login, and the command line can now change a
// password: `sharko user passwd`.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/auth"
)

func TestLO24_CLIShareLineSaysTheUserMustPickANewPassword(t *testing.T) {
	const want = "Share the temporary password with the user. They must pick a new password when they log in."
	if userTempPasswordShareLine != want {
		t.Errorf("userTempPasswordShareLine = %q, want %q", userTempPasswordShareLine, want)
	}
	// The old line named a "first login" step and used a dash.
	for _, old := range []string{"they must change it on first login", "Share the temporary password with the user —"} {
		if strings.Contains(userTempPasswordShareLine, old) {
			t.Errorf("the share line still says %q", old)
		}
	}
}

func TestLO24_CLICreatePrintsTheNewShareLine(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"username":"carol","role":"viewer","temp_password":"TempPass1234"}`))
	})
	resetFlags(userCreateCmd)
	t.Cleanup(func() { resetFlags(userCreateCmd) })
	out, err := captureStdoutT(t, func() error { return userCreateCmd.RunE(userCreateCmd, []string{"carol"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Share the temporary password with the user. They must pick a new password when they log in.") {
		t.Errorf("output:\n%s", out)
	}
}

func TestLO24_ResetAdminSetsTheMark(t *testing.T) {
	t.Setenv(envWriteInitialAdminSecret, "false")
	clientset := fake.NewSimpleClientset(newSharkoSecret())
	if _, err := runResetAdmin(context.Background(), clientset, testNS, testSecretName); err != nil {
		t.Fatalf("runResetAdmin: %v", err)
	}
	got, err := clientset.CoreV1().Secrets(testNS).Get(context.Background(), testSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	// The same key the server reads at login.
	if string(got.Data[auth.MustChangePasswordKey("admin")]) != "true" {
		t.Errorf("reset-admin did not mark the admin: keys %v", keysOfSecret(got.Data))
	}
	if string(got.Data["admin.mustChangePassword"]) != "true" {
		t.Errorf("the mark is not under admin.mustChangePassword: keys %v", keysOfSecret(got.Data))
	}
	const wantLine = "Sharko asks for a new password the next time you log in as admin."
	if resetAdminPickNewLine != wantLine {
		t.Errorf("resetAdminPickNewLine = %q, want %q", resetAdminPickNewLine, wantLine)
	}
}

func keysOfSecret(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func runLoginCLI(t *testing.T, answer string) (string, error) {
	t.Helper()
	srv := startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(answer))
	})
	serverFlag = srv.URL
	resetFlags(loginCmd)
	t.Cleanup(func() { resetFlags(loginCmd) })
	setFlags(t, loginCmd, map[string]string{"username": "carol", "password": "TempPass1234"})
	return captureStdoutT(t, func() error { return loginCmd.RunE(loginCmd, nil) })
}

func TestLO24_CLILoginSaysWhenANewPasswordIsNeeded(t *testing.T) {
	out, err := runLoginCLI(t, `{"token":"abc","username":"carol","role":"viewer","must_change_password":true}`)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	const want = "You must pick a new password before Sharko does anything else for you. Run: sharko user passwd"
	if !strings.Contains(out, want) {
		t.Errorf("output does not hold %q:\n%s", want, out)
	}
	if !strings.Contains(out, "Logged in as carol.") {
		t.Errorf("output:\n%s", out)
	}
}

func TestLO24_CLILoginWithNoMarkSaysNothingMore(t *testing.T) {
	out, err := runLoginCLI(t, `{"token":"abc","username":"carol","role":"viewer","must_change_password":false}`)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if strings.Contains(out, "sharko user passwd") {
		t.Errorf("no mark, but the output asks for a new password:\n%s", out)
	}
}

// withStdin feeds lines to os.Stdin for the length of the test.
func withStdin(t *testing.T, text string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	orig := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = orig; _ = r.Close() })
	go func() {
		_, _ = fmt.Fprint(w, text)
		_ = w.Close()
	}()
}

func runPasswdCLI(t *testing.T, stdin string, status int, answer string) (string, map[string]string, int, error) {
	t.Helper()
	var sent map[string]string
	calls := 0
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/auth/update-password" {
			t.Errorf("called %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&sent)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	})
	withStdin(t, stdin)
	out, err := captureStdoutT(t, func() error { return userPasswdCmd.RunE(userPasswdCmd, nil) })
	return out, sent, calls, err
}

func TestLO25_PasswdChangesThePassword(t *testing.T) {
	out, sent, calls, err := runPasswdCLI(t, "TempPass1234\ncarol-own-password\ncarol-own-password\n",
		http.StatusOK, `{"status":"password updated"}`)
	if err != nil {
		t.Fatalf("passwd: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if sent["current_password"] != "TempPass1234" || sent["new_password"] != "carol-own-password" {
		t.Errorf("sent %v", sent)
	}
	const done = "Password changed. You are still logged in here. Every other place where you were logged in is logged out."
	if !strings.Contains(out, done) {
		t.Errorf("output does not hold %q:\n%s", done, out)
	}
	for _, prompt := range []string{"Current password: ", "New password: ", "New password again: "} {
		if !strings.Contains(out, prompt) {
			t.Errorf("no prompt %q:\n%s", prompt, out)
		}
	}
}

func TestLO25_PasswdRefusesTwoDifferentNewPasswords(t *testing.T) {
	_, _, calls, err := runPasswdCLI(t, "TempPass1234\ncarol-own-password\ncarol-other-password\n", http.StatusOK, `{}`)
	if err == nil || err.Error() != "the two new passwords are not the same. Nothing was changed" {
		t.Errorf("err = %v", err)
	}
	if calls != 0 {
		t.Errorf("the two new passwords differ, but Sharko was called %d times", calls)
	}
}

func TestLO25_PasswdRefusesAnEmptyNewPassword(t *testing.T) {
	_, _, calls, err := runPasswdCLI(t, "TempPass1234\n\n\n", http.StatusOK, `{}`)
	if err == nil || err.Error() != "the new password is empty. Nothing was changed" {
		t.Errorf("err = %v", err)
	}
	if calls != 0 {
		t.Errorf("empty new password, but Sharko was called %d times", calls)
	}
}

func TestLO25_PasswdShowsTheServersRefusal(t *testing.T) {
	_, _, _, err := runPasswdCLI(t, "wrong-password\ncarol-own-password\ncarol-own-password\n",
		http.StatusUnauthorized, `{"error":"current password is incorrect"}`)
	if err == nil || !strings.Contains(err.Error(), "current password is incorrect") {
		t.Errorf("err = %v", err)
	}
}

func TestLO25_PasswdHelpAndPlace(t *testing.T) {
	if userPasswdCmd.Short != "Change your own password" {
		t.Errorf("Short = %q", userPasswdCmd.Short)
	}
	const long = "Change the password of the user you are logged in as. Sharko asks for your current password, " +
		"then for the new one twice. A new password needs at least 12 characters. You stay logged in here, " +
		"and every other place where you are logged in is logged out."
	if userPasswdCmd.Long != long {
		t.Errorf("Long = %q", userPasswdCmd.Long)
	}
	found := false
	for _, c := range userCmd.Commands() {
		if c == userPasswdCmd {
			found = true
		}
	}
	if !found {
		t.Error("passwd is not under `sharko user`")
	}
	if len(userPasswdCmd.Aliases) != 1 || userPasswdCmd.Aliases[0] != "change-password" {
		t.Errorf("aliases = %v, want [change-password]", userPasswdCmd.Aliases)
	}
	// The refusal the server sends names this command; it must exist.
	if c, _, err := rootCmd.Find([]string{"user", "passwd"}); err != nil || c != userPasswdCmd {
		t.Errorf("`sharko user passwd` does not resolve: %v", err)
	}
}
