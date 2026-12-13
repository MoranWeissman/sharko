//go:build e2e && install

package install

import (
	"fmt"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/tests/install/docsteps"
)

// sharko runs the released-style CLI binary with the words of a docs command.
// It saves what was typed and what came back in the transcript, with secrets
// hidden. The CLI keeps its own login in SHARKO_CONFIG_DIR (a run folder),
// never in the user's home.
func (s *suite) sharko(timeout time.Duration, stdin string, b docsteps.Bound) runResult {
	if b.Words[0] != "sharko" {
		s.t.Fatalf("%s: this is not a sharko command: %s", b.Source(), s.redact(b.Text()))
	}
	s.sayDocs(b)
	r := s.run(timeout, "", []string{"SHARKO_CONFIG_DIR=" + s.cliDir}, stdin, s.cliPath, b.Args()...)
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

// sharkoSays runs a docs command, requires success, and requires that the
// output contains every wanted sentence word for word. On a miss the failure
// shows where in the docs the command came from, what was expected and what
// came back.
func (s *suite) sharkoSays(timeout time.Duration, stdin string, b docsteps.Bound, want ...string) string {
	s.t.Helper()
	r := s.sharko(timeout, stdin, b)
	if r.Err != nil {
		s.t.Fatalf("%s\n`%s` failed: %v\noutput:\n%s", b.Source(), s.redact(b.Text()), s.redact(r.Err.Error()), s.redact(tail(r.Out, 3000)))
	}
	for _, w := range want {
		if !strings.Contains(r.Out, w) {
			s.t.Fatalf("%s\n`%s` did not print the expected sentence.\nexpected: %q\ngot:\n%s",
				b.Source(), s.redact(b.Text()), w, s.redact(tail(r.Out, 3000)))
		}
	}
	return r.Out
}
