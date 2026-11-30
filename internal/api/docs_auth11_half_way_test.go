package api

// AUTH-11: the docs say a reset or a delete that stops half way keeps the
// keys revoked and names them.

import (
	"strings"
	"testing"
)

func TestDocsAUTH11HalfWayPin(t *testing.T) {
	const (
		security  = "docs/site/operator/security.md"
		endpoints = "docs/site/api/endpoints.md"
	)
	pins := []struct{ doc, want, old string }{
		{
			security,
			"The keys are revoked first: if they cannot be revoked, the user is not deleted and nothing is changed. If the keys are revoked and the delete then stops, the keys stay revoked and the answer names them. An open audit live",
			"the user is not deleted and nothing is changed. An open audit live",
		},
		{
			security,
			"The keys are revoked first: if they cannot be revoked, the password is not reset and nothing is changed. If the keys are revoked and the new password then cannot be saved, the password is not reset, the keys stay revoked, and the answer names them. After",
			"the password is not reset and nothing is changed. After",
		},
		{
			endpoints,
			"unless the body is `{\"revoke_api_keys\": false}`. A reset or a delete that stops half way answers `500` with a sentence that says what was done; `revoked_api_keys` still lists the keys already revoked, and they stay revoked. A user name that does not exist",
			"unless the body is `{\"revoke_api_keys\": false}`. A user name that does not exist",
		},
	}
	for _, p := range pins {
		doc := flatDoc(readDocForKindPins(t, p.doc))
		if !strings.Contains(doc, flatDoc(p.want)) {
			t.Errorf("%s must say:\n%s", p.doc, p.want)
		}
		// The old text stopped at "nothing is changed" and left out a
		// reset or delete that stops after the keys are gone.
		if strings.Contains(doc, flatDoc(p.old)) {
			t.Errorf("%s still says:\n%s", p.doc, p.old)
		}
	}
}
