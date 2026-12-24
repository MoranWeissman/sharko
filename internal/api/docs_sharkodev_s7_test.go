package api

// docs_sharkodev_s7_test.go — pins for the three docs sentences fixed in
// story S7 of the sharko.dev epic. Each pin says the new text is there and
// the old, wrong text is gone.

import (
	"strings"
	"testing"
)

func TestDocsSharkoDevS7Pins(t *testing.T) {
	docs := map[string]string{}
	for _, p := range []string{
		"docs/site/technical-preview.md",
		"docs/site/index.md",
		"docs/site/architecture/overview.md",
		"docs/site/user-guide/upgrades.md",
		"docs/site/getting-started/quickstart.md",
		"docs/site/release-notes.md",
	} {
		docs[p] = flatDoc(readDocForKindPins(t, p))
	}

	must := []struct{ doc, text string }{
		{"docs/site/technical-preview.md", "GitHub.com, last walked by hand on 4.1.0. It has not been walked on any 4.2 release yet."},
		{"docs/site/technical-preview.md", "The EKS run used Sharko's REST API with Gitea as the Git host, not the web page"},
		{"docs/site/index.md", "First-run setup also adds your repo connection and the engine app to Argo CD once."},
		{"docs/site/architecture/overview.md", "it writes two things directly, without Git: the ArgoCD cluster Secret for each managed cluster, and the secrets that some addons need. First-run setup also adds your repo connection and the engine app to ArgoCD once."},
		{"docs/site/user-guide/upgrades.md", "Sharko changes an addon only through that pull request. It writes only two things directly, without Git: the ArgoCD cluster connection and the addon secrets."},
		{"docs/site/getting-started/quickstart.md", "Sharko writes only the ArgoCD cluster connection and the addon secrets directly."},
		{"docs/site/release-notes.md", "## v4.2.2"},
		{"docs/site/release-notes.md", "The old Read the Docs address still works and sends you to the same page on the new one"},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], m.text) {
			t.Errorf("%s no longer says %q", m.doc, m.text)
		}
	}

	banned := []struct{ doc, text string }{
		{"docs/site/technical-preview.md", "(the release before this one)"},
		{"docs/site/technical-preview.md", "A person ran it, start to finish, and watched."},
		{"docs/site/architecture/overview.md", "Sharko never changes your cluster or your Git repo directly"},
		{"docs/site/user-guide/upgrades.md", "Sharko never changes a cluster directly"},
		{"docs/site/getting-started/quickstart.md", "never changes your cluster behind your back"},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], b.text) {
			t.Errorf("%s still says %q", b.doc, b.text)
		}
	}
}
