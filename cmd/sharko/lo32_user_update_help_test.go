package main

import (
	"strings"
	"testing"
)

// Leftover LO-32: the help said --enabled was "default true", but a left-out
// --enabled is never sent and the saved state stays.
func TestLO32_UserUpdateEnabledHelp(t *testing.T) {
	f := userUpdateCmd.Flags().Lookup("enabled")
	if f == nil {
		t.Fatal("no --enabled flag")
	}
	const want = "Turn the user on (true) or off (false). Left out, the saved state stays."
	if f.Usage != want {
		t.Errorf("usage = %q, want %q", f.Usage, want)
	}
	usage := userUpdateCmd.Flags().FlagUsages()
	line := ""
	for _, l := range strings.Split(usage, "\n") {
		if strings.Contains(l, "--enabled") {
			line = l
		}
	}
	if !strings.Contains(line, want) {
		t.Errorf("help line = %q, want it to hold %q", line, want)
	}
	for _, banned := range []string{"default true", "Enable or disable the user"} {
		if strings.Contains(line, banned) {
			t.Errorf("help line still says %q: %q", banned, line)
		}
	}
	// A bare --enabled still means true.
	if f.NoOptDefVal != "true" {
		t.Errorf("a bare --enabled must mean true, NoOptDefVal = %q", f.NoOptDefVal)
	}
}
