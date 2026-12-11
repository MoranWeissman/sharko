//go:build e2e && install

package install

import (
	"fmt"
	"strings"
	"time"
)

// sharko runs the released-style CLI binary the way a user types it. It saves
// what was typed and what came back in the transcript, with secrets hidden.
// The CLI keeps its own login in SHARKO_CONFIG_DIR (a run folder), never in
// the user's home.
func (s *suite) sharko(timeout time.Duration, stdin string, args ...string) runResult {
	full := args
	if s.sharkoPF != nil {
		full = append([]string{"--server", s.sharkoPF.URL()}, args...)
	}
	r := s.run(timeout, "", []string{"SHARKO_CONFIG_DIR=" + s.cliDir}, stdin, s.cliPath, full...)
	if s.transcript != nil {
		fmt.Fprintf(s.transcript, "$ sharko %s\n", s.redact(strings.Join(args, " ")))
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

// sharkoSays runs the CLI, requires success, and requires that the output
// contains every wanted sentence word for word. On a miss the failure shows
// what was expected and what came back.
func (s *suite) sharkoSays(timeout time.Duration, stdin string, args []string, want ...string) string {
	s.t.Helper()
	r := s.sharko(timeout, stdin, args...)
	if r.Err != nil {
		s.t.Fatalf("`sharko %s` failed: %v\noutput:\n%s", s.redact(strings.Join(args, " ")), s.redact(r.Err.Error()), s.redact(tail(r.Out, 3000)))
	}
	for _, w := range want {
		if !strings.Contains(r.Out, w) {
			s.t.Fatalf("`sharko %s` did not print the expected sentence.\nexpected: %q\ngot:\n%s",
				s.redact(strings.Join(args, " ")), w, s.redact(tail(r.Out, 3000)))
		}
	}
	return r.Out
}
