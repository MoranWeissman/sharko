package install

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The wizard test (wizard/wizard.spec.ts) types and reads what a person sees.
// If the UI changes a word, the browser test would fail at night, after 20
// minutes. These tests fail in seconds, on every pull request, with no
// browser and no cluster.

var (
	fromCommentRe = regexp.MustCompile(`//\s*from:\s*(\S+)\s+(.+)$`)
	literalRe     = regexp.MustCompile(`'([^'\\]{6,})'`)
	locatorRe     = regexp.MustCompile("getBy(?:Role\\([^)]*?name:\\s*|Label\\(|Placeholder\\(|Text\\()'([^']+)'")
)

// notOnThisBranchYet are `// from:` sources that exist on main but not on the
// stack this suite was built on. Each entry must be removed the moment the
// constant lands: TestWizardSentenceAllowlistIsNotStale fails when it is
// already there.
var notOnThisBranchYet = map[string]bool{
	"internal/api/init.go SetupPRClosedSentence": true,
}

func norm1(s string) string {
	s = strings.ReplaceAll(s, "&amp;", "&")
	return strings.Join(strings.Fields(s), " ")
}

var (
	blockCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)
	lineCommentRe  = regexp.MustCompile(`(?m)^\s*//.*$`)
)

// stripComments removes comments from UI source, so a word that only a comment
// still says does not count as something a person sees.
func stripComments(s string) string {
	return lineCommentRe.ReplaceAllString(blockCommentRe.ReplaceAllString(s, ""), "")
}

func readRepo(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("%v", err)
	}
	return norm1(string(b))
}

func readSpec(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("wizard", "wizard.spec.ts"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(string(b), "\n")
}

// Every `// from: <file> <name>` comment: the file must hold <name> word for
// word, and every plain string on that line must be in the file too.
func TestWizardSentencesAreInTheirSourceFile(t *testing.T) {
	seen := 0
	for i, line := range readSpec(t) {
		m := fromCommentRe.FindStringSubmatch(line)
		if m == nil || strings.HasPrefix(strings.TrimSpace(line), "//") {
			continue // no comment, or a comment on its own line (the header of the spec)
		}
		seen++
		file, name := m[1], strings.TrimSpace(m[2])
		if notOnThisBranchYet[file+" "+name] {
			continue
		}
		src := readRepo(t, file)
		if !strings.Contains(src, norm1(name)) {
			t.Errorf("wizard.spec.ts line %d: %s no longer has %q. The UI changed a word the wizard test expects. Change the spec and the UI together.", i+1, file, name)
			continue
		}
		if strings.Contains(name, "{") {
			continue // a template: only its pattern can be checked
		}
		code := line[:strings.Index(line, "// from:")]
		for _, lit := range literalRe.FindAllStringSubmatch(code, -1) {
			if !strings.Contains(src, norm1(lit[1])) {
				t.Errorf("wizard.spec.ts line %d: the sentence %q is not in %s word for word", i+1, lit[1], file)
			}
		}
	}
	if seen < 8 {
		t.Fatalf("only %d `// from:` comments found in wizard.spec.ts. The spec must say where each expected sentence comes from", seen)
	}
}

func TestWizardSentenceAllowlistIsNotStale(t *testing.T) {
	for k := range notOnThisBranchYet {
		parts := strings.SplitN(k, " ", 2)
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(parts[0])))
		if err == nil && strings.Contains(string(b), parts[1]) {
			t.Errorf("%q is in the tree now. Remove it from notOnThisBranchYet so the check is real", k)
		}
	}
}

// Every label, placeholder, button name and text the spec looks for must be
// somewhere in the UI sources (the test files of the UI do not count).
func TestWizardLocatorsAreInTheUI(t *testing.T) {
	var all strings.Builder
	err := filepath.Walk(filepath.Join("..", "..", "ui", "src"), func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		if (strings.HasSuffix(p, ".tsx") || strings.HasSuffix(p, ".ts")) && !strings.Contains(p, "__tests__") && !strings.Contains(p, ".test.") {
			b, _ := os.ReadFile(p)
			all.WriteString(norm1(stripComments(string(b))) + "\n")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ui := all.String()
	n := 0
	for i, line := range readSpec(t) {
		if strings.Contains(line, "SetupPRClosedSentence") {
			continue
		}
		if fm := fromCommentRe.FindStringSubmatch(line); fm != nil && strings.Contains(fm[2], "{") {
			continue // a template sentence: TestWizardSentencesAreInTheirSourceFile checks its pattern
		}
		for _, m := range locatorRe.FindAllStringSubmatch(line, -1) {
			n++
			if !strings.Contains(ui, norm1(m[1])) {
				t.Errorf("wizard.spec.ts line %d looks for %q, which is nowhere in ui/src", i+1, m[1])
			}
		}
	}
	if n < 15 {
		t.Fatalf("only %d locators were read from wizard.spec.ts; the reader is broken", n)
	}
}
