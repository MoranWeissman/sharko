package api

// The docs sentences written for story C of the no-leftovers round (login,
// roles, keys and AI). Each "must" entry has to be in the page, word for word.
// Each "banned" entry was true before these fixes and is false now.

import (
	"strings"
	"testing"
)

func TestDocsLoginRolesKeysPins(t *testing.T) {
	const (
		security = "docs/site/operator/security.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{security} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}

	must := []struct{ doc, text string }{
		// LO-22: the keys go before the user.
		{security, "Deleting a user logs them out and revokes the API keys they created. The keys are revoked first: if they cannot be revoked, the user is not deleted and nothing is changed."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], flatDoc(m.text)) {
			t.Errorf("%s must say:\n%s", m.doc, m.text)
		}
	}

	banned := []struct{ doc, text string }{}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says:\n%s", b.doc, b.text)
		}
	}
}
