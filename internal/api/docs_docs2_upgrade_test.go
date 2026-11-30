package api

// DOCS-2: an admin upgraded from 4.0.x who still uses the password Sharko
// made is now asked for a new one. These pins hold the docs sentences that
// say so, and ban the old wording that left the upgrade out.

import (
	"strings"
	"testing"
)

func TestDocsDOCS2UpgradedAdminPins(t *testing.T) {
	const (
		upgrading = "docs/site/operator/upgrading-and-rollback.md"
		security  = "docs/site/operator/security.md"
		endpoints = "docs/site/api/endpoints.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{upgrading, security, endpoints} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}

	must := []struct{ doc, text string }{
		{upgrading, "**Upgrading from 4.0.x.** If `admin` still logs in with the password Sharko made (the one in the Secret `sharko-initial-admin-secret`), Sharko now asks for a new one at the next admin login. Pick your own there. Sharko then deletes that Secret, because the password in it no longer works. If that Secret is gone (you deleted it, or set `bootstrapAdmin.writeInitialSecret: false`), Sharko cannot tell, so change the password yourself with `sharko user passwd`."},
		{security, "After an upgrade from 4.0.x, `admin` is asked too while it still uses the password in the Secret `sharko-initial-admin-secret`."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], flatDoc(m.text)) {
			t.Errorf("%s must say:\n%s", m.doc, m.text)
		}
	}

	banned := []struct{ doc, text string }{
		// The old lists ended at reset-admin and left the upgrade out.
		{security, "the first `admin` from the install, and `admin` after `sharko reset-admin`. When they log in,"},
		{endpoints, "for the first `admin` from the install and after `sharko reset-admin`. An API key is never refused for this."},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says:\n%s", b.doc, b.text)
		}
	}
}
