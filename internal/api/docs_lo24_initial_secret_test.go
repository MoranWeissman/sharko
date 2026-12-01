package api

// docs_lo24_initial_secret_test.go — leftover LO-24, the Secret part. The
// docs used to say the Secret always holds the first password and that you
// may delete it by hand. Now Sharko deletes it once the first password is
// changed, and the docs say so.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocsSayTheFirstPasswordSecretGoesAfterTheChange(t *testing.T) {
	const (
		install  = "docs/site/operator/installation.md"
		security = "docs/site/operator/security.md"
		contract = "docs/api-contract.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{install, security, contract} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	must := []struct{ doc, text string }{
		{install, "When you log in with this password and pick a new one, Sharko deletes this Secret, because the password in it no longer works. A Secret with this name that you made yourself is never deleted. If you reset the password with `sharko reset-admin` (see below), Sharko writes the new temporary password into this Secret again, so the same command works, and the Secret goes again once you pick your own. If you never want this Secret to exist, set `bootstrapAdmin.writeInitialSecret: false` in your values file."},
		{security, "Read it once. When you log in with it, Sharko asks you to pick a new password before it does anything else. Once you have, Sharko deletes the `sharko-initial-admin-secret` Secret, because the password in it no longer works."},
		{contract, "| auth | `login`, `logout`, `login_failed`, `password_changed`, `initial_admin_secret_deleted`, `initial_admin_secret_delete_failed` |"},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], flatDoc(m.text)) {
			t.Errorf("%s must say:\n%s", m.doc, m.text)
		}
	}
	banned := []struct{ doc, text string }{
		{install, "This Secret always holds the current first password."},
		{install, "Once you have stored the password somewhere safe, you can delete the Secret:"},
		{install, "A later `sharko reset-admin` creates it again."},
		{contract, "| auth | `login`, `logout`, `login_failed`, `password_changed` |"},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says:\n%s", b.doc, b.text)
		}
	}
}

// The chart's values file says the same, in its comment on
// bootstrapAdmin.writeInitialSecret.
func TestChartValuesSayTheFirstPasswordSecretGoesAfterTheChange(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "..", "charts", "sharko", "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(string(body), "\n") {
		lines = append(lines, strings.TrimPrefix(strings.TrimSpace(l), "#"))
	}
	text := flatDoc(strings.Join(lines, " "))
	want := "When the admin logs in with this password and picks a new one, Sharko deletes this Secret, because the password in it no longer works. `sharko reset-admin` writes it again with the new temporary password, and it goes again after the next password change. A Secret with this name that you made yourself is never deleted."
	if !strings.Contains(text, flatDoc(want)) {
		t.Errorf("values.yaml must say:\n%s", want)
	}
	for _, old := range []string{
		"The secret persists across `sharko reset-admin` rotations",
		"The next reset-admin will recreate it.",
	} {
		if strings.Contains(text, flatDoc(old)) {
			t.Errorf("values.yaml still says: %s", old)
		}
	}
}

// The audit row names are the ones the UI and the docs list.
func TestLO24_TheSecretAuditEventNames(t *testing.T) {
	if eventInitialAdminSecretDeleted != "initial_admin_secret_deleted" {
		t.Errorf("eventInitialAdminSecretDeleted = %q", eventInitialAdminSecretDeleted)
	}
	if eventInitialAdminSecretDeleteFailed != "initial_admin_secret_delete_failed" {
		t.Errorf("eventInitialAdminSecretDeleteFailed = %q", eventInitialAdminSecretDeleteFailed)
	}
}
