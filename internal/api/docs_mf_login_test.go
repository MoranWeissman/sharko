package api

// Docs sentences changed by the login and limits group of the must-fix round
// (NO-LEFTOVERS-2026-11-29). Each entry pins a sentence that must be in a
// page, word for word, or bans the one it replaced.

import (
	"strings"
	"testing"
)

func TestDocsMustFixLoginPins(t *testing.T) {
	const (
		overview = "docs/site/api/overview.md"
		security = "docs/site/operator/security.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{overview, security} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	must := []struct{ doc, text string }{
		// AUTH-4: the diagnose and doctor checks do make something on the
		// cluster, and only a POST gets the check allowance (AUTH-3).
		{security, "| Checks that use `POST`: the connection, secrets provider and AI tests, the secret check, the upgrade check, and a cluster's diagnose and doctor checks. A cluster's diagnose and doctor checks make a short-lived test namespace or Secret on that cluster and remove it again; the others change nothing. Only a `POST` to one of these counts here | 60 requests per minute for each client address, counted apart from the 30 above |"},
		{overview, "Calls that change something are limited to 30 per minute per address, and the checks that use POST (the connection, secrets provider and AI tests, the secret check, the upgrade check, and a cluster's diagnose and doctor checks) are limited to 60 per minute;"},
	}
	banned := []struct{ doc, text string }{
		{security, "(they only look and change nothing)"},
		{overview, "read-only checks (the POST calls that only look)"},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], flatDoc(m.text)) {
			t.Errorf("%s is missing: %s", m.doc, m.text)
		}
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says: %s", b.doc, b.text)
		}
	}
}
