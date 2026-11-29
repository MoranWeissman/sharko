package main

// LO-21 and LO-25: there was no CLI command to reset a password, and a reset
// left the user's API keys working. `sharko user reset-password` revokes the
// keys unless --keep-api-keys is given.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func runResetPasswordCLI(t *testing.T, keep bool, answer string) (string, map[string]interface{}, error) {
	t.Helper()
	var sent map[string]interface{}
	var path string
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&sent)
		_, _ = w.Write([]byte(answer))
	})
	resetFlags(userResetPasswordCmd)
	t.Cleanup(func() { resetFlags(userResetPasswordCmd) })
	if keep {
		setFlags(t, userResetPasswordCmd, map[string]string{"keep-api-keys": "true"})
	}
	out, err := captureStdoutT(t, func() error {
		return userResetPasswordCmd.RunE(userResetPasswordCmd, []string{"bob"})
	})
	if path != "/api/v1/users/bob/reset-password" {
		t.Errorf("called %q", path)
	}
	return out, sent, err
}

func TestLO21_CLIResetRevokesTheKeysByDefault(t *testing.T) {
	out, sent, err := runResetPasswordCLI(t, false,
		`{"username":"bob","temp_password":"TempPass1234","revoked_api_keys":["ci-key","laptop"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if sent["revoke_api_keys"] != true {
		t.Errorf("sent %v, want revoke_api_keys true", sent)
	}
	for _, want := range []string{
		"Password reset:",
		"  Temp password:  TempPass1234",
		"Revoked API keys: ci-key, laptop",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not hold %q:\n%s", want, out)
		}
	}
}

func TestLO21_CLIResetCanKeepTheKeys(t *testing.T) {
	out, sent, err := runResetPasswordCLI(t, true,
		`{"username":"bob","temp_password":"TempPass1234","revoked_api_keys":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	if sent["revoke_api_keys"] != false {
		t.Errorf("sent %v, want revoke_api_keys false", sent)
	}
	if !strings.Contains(out, "The API keys this user created were kept.") {
		t.Errorf("output:\n%s", out)
	}
	if strings.Contains(out, "Revoked API keys") {
		t.Errorf("keys were kept, but the output says some were revoked:\n%s", out)
	}
}

func TestLO21_CLIResetWithNoKeysSaysSo(t *testing.T) {
	out, _, err := runResetPasswordCLI(t, false,
		`{"username":"bob","temp_password":"TempPass1234","revoked_api_keys":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "This user had no API keys to revoke.") {
		t.Errorf("output:\n%s", out)
	}
}

func TestLO21_CLIResetHelpExactText(t *testing.T) {
	const long = "Reset a user's password. Sharko makes a new temporary password and shows it once. " +
		"The user is logged out everywhere. The API keys the user created are revoked too, unless you add --keep-api-keys."
	if userResetPasswordCmd.Long != long {
		t.Errorf("Long = %q", userResetPasswordCmd.Long)
	}
	f := userResetPasswordCmd.Flags().Lookup("keep-api-keys")
	if f == nil {
		t.Fatal("no --keep-api-keys flag")
	}
	if f.Usage != "Keep the API keys this user created working. Left out, they are revoked." {
		t.Errorf("usage = %q", f.Usage)
	}
	found := false
	for _, c := range userCmd.Commands() {
		if c == userResetPasswordCmd {
			found = true
		}
	}
	if !found {
		t.Error("reset-password is not under `sharko user`")
	}
}
