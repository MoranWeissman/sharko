package api

// PRE-BL-4: the security page says two users cannot differ only in capitals.

import (
	"strings"
	"testing"
)

func TestDocsPREBL4UserCapitalsPin(t *testing.T) {
	const security = "docs/site/operator/security.md"
	doc := flatDoc(readDocForKindPins(t, security))
	const want = "Capital letters do not make a different name: while a user `admin` exists, a key named `Admin` is refused. Two users cannot differ only in capitals either: while a user `bob` exists, a new user `Bob` is refused."
	if !strings.Contains(doc, flatDoc(want)) {
		t.Errorf("%s must say:\n%s", security, want)
	}
	// The old paragraph went straight on to the audit log, leaving users out.
	const old = "a key named `Admin` is refused. The audit log and"
	if strings.Contains(doc, flatDoc(old)) {
		t.Errorf("%s still says:\n%s", security, old)
	}
}
