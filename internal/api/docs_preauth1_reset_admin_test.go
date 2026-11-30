package api

// PRE-AUTH-1: `sharko reset-admin` now ends the admin's open logins. These
// pins hold the docs sentences that say so, and ban the old ones that left
// the old logins working.

import (
	"strings"
	"testing"
)

func TestDocsPREAUTH1ResetAdminLogsOutPins(t *testing.T) {
	const (
		security = "docs/site/operator/security.md"
		leak     = "docs/site/operator/credential-leak-in-logs.md"
		bypass   = "docs/site/operator/auth-bypass.md"
		commands = "docs/site/cli/commands.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{security, leak, bypass, commands} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}

	must := []struct{ doc, text string }{
		{security, "When the password is changed outside Sharko, for example by `sharko reset-admin`, every login of that user ends within 30 seconds."},
		{leak, "It writes a new random password and prints it. Sharko does not need a restart: within 30 seconds it logs `admin` out everywhere, so a login made with the old password stops working."},
		{bypass, "**The admin password.** This works while Sharko is stopped. It writes a new random password and prints it. If Sharko is running, it logs `admin` out everywhere within 30 seconds:"},
		{commands, "The command generates a new random password and prints it. Sharko then logs `admin` out everywhere, so a login made with the old password stops working. The next time you log in as `admin`, Sharko asks you to pick a new password."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], flatDoc(m.text)) {
			t.Errorf("%s must say:\n%s", m.doc, m.text)
		}
	}

	banned := []struct{ doc, text string }{
		{leak, "It writes a new random password and prints it. Sharko does not need a restart. ```sh"},
		{bypass, "It writes a new random password and prints it: ```sh"},
		{commands, "The command generates a new random password and prints it. The next time you log in as `admin`"},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says:\n%s", b.doc, b.text)
		}
	}
}
