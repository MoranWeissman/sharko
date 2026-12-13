package docsteps

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// Some CLI commands refuse to run without --yes: add-to-catalog with
// --enable-on and remove-cluster stop in the CLI (catalog_add.go, cluster.go);
// enable-addon, disable-addon and upgrade-clusters are refused by the server
// with "confirmation required" (addon_v4.go). Commands that only ASK on a
// terminal (adopt, unadopt-cluster, add-clusters, repair-connection, takeover,
// drop-legacy-labels, user delete) are left out on purpose: a person typing
// them answers the question. A docs command that leaves it out fails for
// everyone who copies it. This reads every shell block in docs/site and checks
// each such command has --yes (or -y), unless it is a dry run (--dry-run
// never changes anything and never needs the confirmation).
//
// It needs no cluster and runs in a plain `go test ./...`.

type yesRule struct {
	cmd string
	// when, if set, says the rule only applies when this flag is on the line.
	when string
}

var yesRules = []yesRule{
	{cmd: "add-to-catalog", when: "--enable-on"}, // catalog_add.go: the command itself refuses
	{cmd: "remove-cluster"},                      // cluster.go: the command itself refuses
	{cmd: "enable-addon"},                        // addon_v4.go: the server answers "confirmation required"
	{cmd: "disable-addon"},                       // addon_v4.go: same
	{cmd: "upgrade-clusters"},                    // addon_v4.go: same
}

var yesFenceRe = regexp.MustCompile("(?s)```(?:bash|sh|shell|console)?[ \t]*\n(.*?)```")

// docCommands returns every `sharko ...` command in the shell blocks of one
// markdown file, with backslash line breaks joined.
func docCommands(md string) []string {
	var out []string
	for _, m := range yesFenceRe.FindAllStringSubmatch(md, -1) {
		body := strings.ReplaceAll(m[1], "\\\n", " ")
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "$ "))
			if strings.HasPrefix(line, "sharko ") {
				out = append(out, line)
			}
		}
	}
	return out
}

// missingYes returns the rule that a command line breaks, or "".
func missingYes(line string) string {
	words := strings.Fields(line)
	if len(words) < 2 {
		return ""
	}
	has := func(flag string) bool {
		for _, w := range words[2:] {
			if w == flag || strings.HasPrefix(w, flag+"=") {
				return true
			}
		}
		return false
	}
	for _, r := range yesRules {
		if words[1] != r.cmd {
			continue
		}
		if r.when != "" && !has(r.when) {
			return ""
		}
		if has("--dry-run") || has("--yes") || has("-y") {
			return ""
		}
		return r.cmd
	}
	return ""
}

func TestDocsCommandsThatNeedYesHaveIt(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "..", "docs", "site")
	seen := 0
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, line := range docCommands(string(b)) {
			seen++
			if c := missingYes(line); c != "" {
				rel, _ := filepath.Rel(root, p)
				t.Errorf("docs/site/%s: the command %q needs --yes (the CLI refuses without it), but the docs line is: %s", rel, c, line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 20 {
		t.Fatalf("only %d sharko commands found in docs/site; the scanner is broken", seen)
	}
}

func TestMissingYesScannerItself(t *testing.T) {
	bad := []string{
		"sharko add-to-catalog x --enable-on c1",
		"sharko enable-addon c1 x",
		"sharko remove-cluster c1",
	}
	good := []string{
		"sharko add-to-catalog x --enable-on c1 --yes",
		"sharko add-to-catalog x --chart y",
		"sharko enable-addon c1 x -y",
		"sharko enable-addon c1 x --dry-run",
	}
	for _, l := range bad {
		if missingYes(l) == "" {
			t.Errorf("%q should be flagged", l)
		}
	}
	for _, l := range good {
		if missingYes(l) != "" {
			t.Errorf("%q should pass", l)
		}
	}
	if got := docCommands("x\n```bash\nsharko a b \\\n  --c\n```\n"); len(got) != 1 || strings.Join(strings.Fields(got[0]), " ") != "sharko a b --c" {
		t.Errorf("continuation join: %q", got)
	}
}
