package main

import "testing"

// LO-36: a take over must not read "adopt-cluster" in `pr list` / `pr status`.
func TestPROperationName(t *testing.T) {
	cases := []struct {
		op       string
		takeover bool
		want     string
	}{
		{"adopt-cluster", true, "takeover-cluster"},
		{"adopt-cluster", false, "adopt-cluster"},
		{"register-cluster", true, "register-cluster"},
		{"remove-cluster", false, "remove-cluster"},
	}
	for _, c := range cases {
		if got := prOperationName(c.op, c.takeover); got != c.want {
			t.Errorf("prOperationName(%q, %v) = %q, want %q", c.op, c.takeover, got, c.want)
		}
	}
}
