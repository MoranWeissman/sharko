package api

// docs_reset_admin_handmade_test.go — `sharko reset-admin` leaves a
// sharko-initial-admin-secret that Sharko did not make as it is, and the
// docs say so where they describe the command.

import (
	"strings"
	"testing"
)

func TestDocsSayResetAdminLeavesAHandMadeSecretAlone(t *testing.T) {
	const (
		install  = "docs/site/operator/installation.md"
		commands = "docs/site/cli/commands.md"
	)
	must := []struct{ doc, text string }{
		{install, "This makes a new random password for `admin` and prints it. It also writes it into `sharko-initial-admin-secret`, unless you set `bootstrapAdmin.writeInitialSecret: false` or you made that Secret yourself: a Secret with this name that Sharko did not make is left as it is. When you log in with it, Sharko asks you to pick a new password before it does anything else."},
		{commands, "The command also writes the new password into the `sharko-initial-admin-secret` Secret, so you can read it with `kubectl`. If you made a Secret with that name yourself, the command leaves it as it is, and the new password is not in it."},
	}
	for _, m := range must {
		if !strings.Contains(flatDoc(readDocForKindPins(t, m.doc)), flatDoc(m.text)) {
			t.Errorf("%s must say:\n%s", m.doc, m.text)
		}
	}
	old := "unless you set `bootstrapAdmin.writeInitialSecret: false`. When you log in with it"
	if strings.Contains(flatDoc(readDocForKindPins(t, install)), flatDoc(old)) {
		t.Errorf("%s still says:\n%s", install, old)
	}
}
