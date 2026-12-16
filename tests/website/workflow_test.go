package website

import (
	"regexp"
	"strings"
	"testing"
)

// stepOf returns the text of one step of pages.yml: from its "- name:" line to the next step.
func stepOf(t testing.TB, yml, namePrefix string) string {
	t.Helper()
	i := strings.Index(yml, "- name: "+namePrefix)
	if i < 0 {
		t.Fatalf("pages.yml has no step named %q", namePrefix)
	}
	rest := yml[i+3:]
	if j := strings.Index(rest, "\n      - name:"); j >= 0 {
		return rest[:j]
	}
	return rest
}

var pipesIntoTee = regexp.MustCompile(`\|\s*tee\b`)
var hasBashShell = regexp.MustCompile(`(?m)^\s+shell:\s*bash\s*$`)

// hiddenFailure says why a step would hide a failing exit code ("" when it would not).
func hiddenFailure(step string) string {
	if !pipesIntoTee.MatchString(step) {
		return ""
	}
	if hasBashShell.MatchString(step) || strings.Contains(step, "pipefail") {
		return ""
	}
	return "the browser checks step pipes into tee without 'shell: bash' or 'set -o pipefail', so a failing check is hidden"
}

// The browser checks are piped into tee. With the default shell (bash -e) the pipe hides a failing exit
// code, so the checks could never stop a publish. shell: bash adds -o pipefail.
func TestBrowserChecksStepCannotHideAFailure(t *testing.T) {
	yml := readFile(t, ".github/workflows/pages.yml")
	if msg := hiddenFailure(stepOf(t, yml, "Browser checks")); msg != "" {
		t.Error(msg)
	}
}

func TestBrowserChecksCheckSeesAHiddenFailure(t *testing.T) {
	bad := "- name: Browser checks\n        run: node run.mjs | tee out.txt\n"
	if hiddenFailure(bad) == "" {
		t.Fatal("the check did not notice a tee pipe with no pipefail")
	}
}
