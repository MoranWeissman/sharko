//go:build e2e && install

package install

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/tests/install/docsteps"
)

// cliUser is one person (or one API key) with a CLI config folder of their
// own, the way two people on two laptops each have their own ~/.sharko. The
// admin of the suite keeps using the suite's own folder (s.cliDir).
type cliUser struct {
	name string
	dir  string // SHARKO_CONFIG_DIR of this person
	pass string // the password they chose (empty for a key)
	role string
	key  string // the API key, when this is a key
}

// newCLIUser makes the config folder of one person.
func (s *suite) newCLIUser(name, role string) *cliUser {
	dir := filepath.Join(s.runDir, "cli-"+name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.t.Fatalf("cannot make the CLI folder for %s: %v", name, err)
	}
	u := &cliUser{name: name, dir: dir, role: role}
	s.d().users[name] = u
	return u
}

// hideIssued hides every temporary password and every API key a command
// printed, BEFORE the output is written to the transcript. The CLI prints
// them once, so this is the only moment they can be caught.
func (s *suite) hideIssued(out string) {
	for _, m := range s3keyRe.FindAllStringSubmatch(out, -1) {
		s.hide(m[1])
	}
}

// sharkoAs runs a docs command as a person (u == nil is the admin), in a
// folder (dir "" = the worktree). It writes the transcript the same way
// s.sharko does, with the same hiding.
func (s *suite) sharkoAs(u *cliUser, dir string, timeout time.Duration, stdin string, b docsteps.Bound) runResult {
	s.t.Helper()
	if b.Words[0] != "sharko" {
		s.t.Fatalf("%s: this is not a sharko command: %s", b.Source(), s.redact(b.Text()))
	}
	cfg, who := s.cliDir, "admin"
	if u != nil {
		cfg, who = u.dir, u.name
	}
	s.sayDocs(b)
	if s.transcript != nil {
		fmt.Fprintf(s.transcript, "  (as %s)\n", who)
	}
	r := s.run(timeout, dir, []string{"SHARKO_CONFIG_DIR=" + cfg}, stdin, s.cliPath, b.Args()...)
	s.hideIssued(r.Out)
	if s.transcript != nil {
		if stdin != "" {
			fmt.Fprintf(s.transcript, "  (typed %d line(s) on stdin)\n", strings.Count(stdin, "\n"))
		}
		fmt.Fprintf(s.transcript, "%s", s.redact(r.Out))
		if r.Err != nil {
			fmt.Fprintf(s.transcript, "[exit: %s]\n", s.redact(r.Err.Error()))
		}
		fmt.Fprintln(s.transcript)
	}
	return r
}

// sharkoAsSays requires success and every wanted sentence word for word.
func (s *suite) sharkoAsSays(u *cliUser, dir string, timeout time.Duration, stdin string, b docsteps.Bound, want ...string) string {
	s.t.Helper()
	r := s.sharkoAs(u, dir, timeout, stdin, b)
	if r.Err != nil {
		s.t.Fatalf("%s\n`%s` failed: %v\noutput:\n%s", b.Source(), s.redact(b.Text()), s.redact(r.Err.Error()), s.redact(tail(r.Out, 3000)))
	}
	s.requireSentences(b, r.Out, want...)
	return r.Out
}

// sharkoAsRefused requires that the command FAILS (a non-zero exit) and
// prints every wanted sentence. It is for checks like "a viewer is refused".
func (s *suite) sharkoAsRefused(u *cliUser, dir string, timeout time.Duration, b docsteps.Bound, want ...string) string {
	s.t.Helper()
	r := s.sharkoAs(u, dir, timeout, "", b)
	if r.Err == nil {
		s.t.Fatalf("%s\n`%s` should have been refused, but it worked.\noutput:\n%s", b.Source(), s.redact(b.Text()), s.redact(tail(r.Out, 3000)))
	}
	s.requireSentences(b, r.Out, want...)
	return r.Out
}

func (s *suite) requireSentences(b docsteps.Bound, out string, want ...string) {
	s.t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			s.t.Fatalf("%s\n`%s` did not print the expected sentence.\nexpected: %q\ngot:\n%s",
				b.Source(), s.redact(b.Text()), w, s.redact(tail(out, 3000)))
		}
	}
}

// writeKeyConfig writes the CLI config file of an API key exactly the way
// cli/overview.md shows it: a `server:` line and a `token:` line. The shape
// comes from the docs block (verify: cli-key-config-file); only the two
// values are the run's own.
func (s *suite) writeKeyConfig(u *cliUser, key string) {
	s.t.Helper()
	s.loadDocs()
	body, err := s.docs.Text("cli-key-config-file")
	if err != nil {
		s.t.Fatalf("%v", err)
	}
	var out []string
	inHere, sawServer, sawToken := false, false, false
	for _, l := range strings.Split(body, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case strings.Contains(l, "<<") && strings.Contains(l, "EOF"):
			inHere = true
		case t == "EOF":
			inHere = false
		case inHere && strings.HasPrefix(t, "server:"):
			out = append(out, "server: "+s.sharkoPF.URL())
			sawServer = true
		case inHere && strings.HasPrefix(t, "token:"):
			out = append(out, "token: "+key)
			sawToken = true
		case inHere:
			out = append(out, t)
		}
	}
	if !sawServer || !sawToken {
		s.t.Fatalf("%s: the docs block no longer shows a `server:` line and a `token:` line between <<EOF and EOF, and the suite writes the key's config file from it", s.docs.Source("cli-key-config-file"))
	}
	s.hide(key)
	u.key = key
	must(s.t, os.WriteFile(filepath.Join(u.dir, "config"), []byte(strings.Join(out, "\n")+"\n"), 0o600))
}
