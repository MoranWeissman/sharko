package install

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The sentences the install suite pins in the docs, by their exact text. A
// reworded sentence fails here, in a plain `go test`, and someone looks at it
// on purpose.
var pinnedDocSentences = []struct{ page, sentence string }{
	{"operator/upgrading-and-rollback.md", "A password you picked on the old version after the rollback stops working then. The password that works is the one you last chose on 4.2.0 or newer."},
	{"operator/upgrading-and-rollback.md", "Users and passwords. From 4.2.0 Sharko keeps them in the `sharko-auth-users` ConfigMap and the `sharko-auth` Secret"},
	{"operator/upgrading-and-rollback.md", "Nobody has to sign up again or pick a new password. The old objects are left in place."},
	{"operator/upgrading-and-rollback.md", "Change the admin password again after such a rollback."},
	{"operator/upgrading-and-rollback.md", "Your addons are not touched."},
	{"operator/upgrading-and-rollback.md", "The UI and API stay reachable, but everyone who was signed in has to sign in again."},
	{"operator/upgrading-and-rollback.md", "rolling back Sharko does not move it back."},
}

func TestPinnedDocSentences(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	for _, p := range pinnedDocSentences {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "docs", "site", filepath.FromSlash(p.page)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(strings.Fields(string(b)), " "), strings.Join(strings.Fields(p.sentence), " ")) {
			t.Errorf("docs/site/%s no longer says: %q\nThe upgrade test checks this promise word for word. Change the test and the page together.", p.page, p.sentence)
		}
	}
}
