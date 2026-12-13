package install

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The S3 tests (TestInstallChangeAddons and TestInstallClustersAndPeople) check
// sentences that the CLI and the server print. Most come from a Go constant
// that a test package cannot import (cmd/sharko is package main), so the suite
// holds a copy. This fast test, with no build tag, runs in every `go test
// ./...`. It fails when the sentence in the code, the sentence in the docs, or
// the copy in the suite changes without the others, so a change is looked at on
// purpose. It reads files only: no cluster, no network.

var spaces = regexp.MustCompile(`\s+`)

// readNorm reads a file from the repo with every run of white space made one
// space, so a sentence that a docs page wraps over two lines still matches.
func readNorm(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("cannot read %s: %v", rel, err)
	}
	return spaces.ReplaceAllString(string(b), " ")
}

// readAll reads every .go file (not _test.go) of a folder, normalised.
func readAll(t *testing.T, rel string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", filepath.FromSlash(rel), "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Go files in %s (err=%v)", rel, err)
	}
	var sb strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		sb.WriteString(spaces.ReplaceAllString(string(b), " "))
		sb.WriteString("\n")
	}
	return sb.String()
}

type pin struct {
	what     string
	sentence string
	code     string // a folder or a file in the repo where the sentence is made ("" = none)
	docs     string // a docs page (under docs/site) that promises it ("" = none)
	suite    string // the suite file that holds a copy ("" = none)
	// onlyWhen: skip until the code holds this text (a fix that another change brings).
	onlyWhen string
	codeText string // what stands where the user name is in the sentence the code holds
}

func TestS3SentencesAgreeWithCodeAndDocs(t *testing.T) {
	pins := []pin{
		{what: "the line under every new temporary password",
			sentence: "Share the temporary password with the user. They must pick a new password when they log in.",
			code:     "cmd/sharko/user.go", suite: "steps_people.go"},
		{what: "the 403 before a password is changed",
			sentence: "You must pick a new password before Sharko does anything else for you. Log in to the Sharko web page to change it, or run: sharko user passwd",
			code:     "internal/api/router.go", docs: "operator/security.md", suite: "steps_people.go"},
		{what: "the refusal of an expiry outside 1 to 365",
			sentence: "expires_in_days must be between 1 and 365 — leave it out to get the default of 90 days",
			docs:     "cli/commands.md", suite: "steps_people.go"},
		{what: "the refusal of a key above the caller's own role",
			sentence: "you cannot create a %s token — a token can carry at most your own role, and yours is %s",
			code:     "internal/api/tokens.go", suite: "steps_people.go"},
		{what: "the last admin cannot be demoted",
			sentence: `Sharko did not change the role of "admin": it is the only admin who can log in. Make another user an admin first, then try again.`,
			code:     "internal/auth", suite: "steps_people.go", onlyWhen: "only admin who can log in", codeText: "%q"},
		{what: "the last admin cannot be deleted",
			sentence: `Sharko did not delete "admin": it is the only admin who can log in. Make another user an admin first, then try again.`,
			code:     "internal/auth", suite: "steps_people.go", onlyWhen: "only admin who can log in", codeText: "%q"},
		{what: "the unregister list's closing sentence",
			sentence: "Sharko only sees what ArgoCD deploys. Anything that runs on the cluster in some other way is not on this list, and taking the cluster out of Sharko does not touch it.",
			code:     "internal/api/clusters_takeover.go", docs: "cli/commands.md"},
		{what: "an upgrade to a version that does not exist (tail)",
			sentence: "was not found in its chart repository (",
			code:     "internal/orchestrator/chart_version_check.go", docs: "cli/commands.md"},
		{what: "an upgrade to a version that does not exist (end)",
			sentence: "Nothing was changed. Pick a version that the repository lists.",
			code:     "internal/orchestrator/chart_version_check.go", docs: "cli/commands.md"},
		{what: "the upgrade warning for a cluster that is already newer",
			sentence: "These clusters already run a newer version of",
			code:     "internal/orchestrator/upgrade_all_v4.go", docs: "user-guide/upgrades.md"},
		{what: "the title of a pull request for chosen clusters",
			sentence: "addon %s to %s on clusters %s",
			code:     "internal/orchestrator/upgrade_v4.go"},
		{what: "the title of a pull request for chosen clusters (docs table)",
			sentence: "`upgrade addon podinfo to 6.8.0 on clusters spoke-1`",
			docs:     "user-guide/upgrades.md"},
		{what: "the title of a pull request that goes down (docs table)",
			sentence: "starts with `downgrade addon ...`",
			docs:     "user-guide/upgrades.md"},
		{what: "the title of a pull request for all clusters",
			sentence: "addon %s to %s on all clusters",
			code:     "internal/orchestrator/upgrade_all_v4.go"},
		{what: "a values file wrapped under the add-on's name",
			sentence: "none of the settings in this file take effect: they are all inside a block named",
			code:     "cmd/sharko/validate_config.go", docs: "user-guide/values-editing.md", suite: "steps_values.go"},
		{what: "the advice for a wrapped values file",
			sentence: "so they start at the left edge of the file.",
			code:     "cmd/sharko/validate_config.go", docs: "user-guide/values-editing.md", suite: "steps_values.go"},
		{what: "a pull request that waits",
			sentence: "PR opened, waiting for merge:",
			code:     "cmd/sharko/waiting.go", docs: "cli/commands.md", suite: "steps_clusters.go"},
		{what: "a cluster that is removed",
			sentence: "Cluster %s removed.",
			code:     "cmd/sharko/cluster.go"},
		{what: "a cluster that is removed (docs)",
			sentence: "Cluster <name> removed.",
			docs:     "cli/commands.md"},
		{what: "a cluster that is already adopted",
			sentence: ": already adopted, nothing to do",
			code:     "cmd/sharko/adopt.go", docs: "cli/commands.md", suite: "steps_clusters.go"},
		{what: "an adopt that stops at its warnings",
			sentence: "Sharko did not adopt anything. There are warnings to read first.",
			code:     "cmd/sharko/adopt.go", suite: "steps_clusters.go"},
		{what: "an adopt that would not be done",
			sentence: "would NOT adopt",
			code:     "cmd/sharko/adopt.go", suite: "steps_clusters.go"},
		{what: "the line `sharko token revoke` prints",
			sentence: `Token %q revoked.`,
			code:     "cmd/sharko/token.go"},
		{what: "the line under a new key",
			sentence: "WARNING: This token will not be shown again. Store it securely.",
			code:     "cmd/sharko/token.go", suite: "steps_people.go"},
	}
	for _, p := range pins {
		p := p
		t.Run(p.what, func(t *testing.T) {
			norm := spaces.ReplaceAllString(p.sentence, " ")
			if p.code != "" {
				var src string
				if strings.HasSuffix(p.code, ".go") {
					src = readNorm(t, p.code)
				} else {
					src = readAll(t, p.code)
				}
				if p.onlyWhen != "" && !strings.Contains(src, p.onlyWhen) {
					t.Skipf("%s does not hold %q yet: this base does not have the change that adds it. The suite still checks it on a base that has it", p.code, p.onlyWhen)
				}
				want := norm
				if p.codeText != "" {
					// The code holds the sentence with a %q where the user name goes.
					want = strings.Replace(norm, `"admin"`, p.codeText, 1)
				}
				if !strings.Contains(src, want) {
					t.Errorf("%s no longer holds the sentence the S3 tests check:\n  %q\nThe suite copy (tests/install/%s) and the docs must change with it.", p.code, p.sentence, p.suite)
				}
			}
			if p.docs != "" {
				if doc := readNorm(t, "docs/site/"+p.docs); !strings.Contains(doc, norm) {
					t.Errorf("docs/site/%s no longer holds the sentence the S3 tests check:\n  %q", p.docs, p.sentence)
				}
			}
			if p.suite != "" {
				if own := readNorm(t, "tests/install/"+p.suite); !strings.Contains(own, norm) {
					t.Errorf("tests/install/%s does not hold the sentence it should check:\n  %q", p.suite, p.sentence)
				}
			}
		})
	}
}

// TestS3NoHandBuiltSharkoCommands makes sure no S3 file builds a Sharko
// argument list by hand. The commands the S3 tests run come from marked docs
// blocks (tests/install/docsteps), so a docs change that breaks the user's path
// breaks the suite.
func TestS3NoHandBuiltSharkoCommands(t *testing.T) {
	re := regexp.MustCompile(`\.run\([^\n]*s\.cliPath`)
	for _, f := range []string{"steps_c.go", "steps_values.go", "steps_upgrade.go", "steps_people.go", "steps_restart.go", "steps_clusters.go", "gitwrite.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if re.Match(b) {
			t.Errorf("%s runs the CLI binary directly. Use a docs block (s.docCmd) with s.sharkoAs, so the command comes from the docs.", f)
		}
	}
}
