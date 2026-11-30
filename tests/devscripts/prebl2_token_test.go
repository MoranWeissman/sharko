package devscripts

// prebl2_token_test.go — leftover PRE-BL-2. The scripts put the login token
// on curl's command line (-H "Authorization: Bearer ${TOKEN}"), where `ps`
// shows it to every user on the machine. They now hand it to curl through a
// pipe with sharko_curl (lib/sharko-login.sh).

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// tokenOnArgv matches a bearer header built from a shell variable.
var tokenOnArgv = regexp.MustCompile(`(?i)authorization:\s*bearer\s*\$`)

func TestNoScriptPutsATokenOnCurlsCommandLine(t *testing.T) {
	root := repoRoot(t)
	scanned := 0
	err := filepath.WalkDir(filepath.Join(root, "scripts"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".sh") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		for i, line := range strings.Split(string(b), "\n") {
			if tokenOnArgv.MatchString(line) {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s:%d puts a token on curl's command line, where ps shows it; use sharko_curl: %s", rel, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 10 {
		t.Fatalf("only %d scripts were scanned; the walk is not reaching scripts/", scanned)
	}
}

func TestSharkoCurlSendsTheTokenAndKeepsItOffTheCommandLine(t *testing.T) {
	s := newSandbox(t)
	_, srv := newFakeSharko(t, firstPW, false)
	driver := `. scripts/lib/sharko-login.sh
sharko_curl "$TOKEN" -sS -w '\n%{http_code}' "$BASE/api/v1/users/me"
`
	res := runBash(t, s.env("TOKEN=synthetic-token-lo24", "BASE="+srv.URL), "-c", driver)
	if !strings.HasSuffix(res.stdout, "\n200") || !strings.Contains(res.stdout, `"username":"admin"`) {
		t.Fatalf("sharko_curl did not send the token Sharko takes:\n%s", res.both())
	}
	assertNoTokenOnCurlArgv(t, s)

	// With no token, curl runs without the header.
	res = runBash(t, s.env("TOKEN=", "BASE="+srv.URL), "-c", driver)
	if !strings.HasSuffix(res.stdout, "\n401") {
		t.Errorf("with no token the call was not refused:\n%s", res.both())
	}
}
