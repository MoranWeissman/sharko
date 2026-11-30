package main

// PRE-AUTH-1: `sharko serve` must start the watch that logs a user out
// everywhere when their password was changed outside the server (for example
// by `sharko reset-admin`). The watch lives in internal/api and is tested
// there; this pins that serve.go starts it, on the non-demo path, after the
// users and keys are loaded.

import (
	"os"
	"strings"
	"testing"
)

func TestPREAUTH1_ServeStartsTheOutsidePasswordWatch(t *testing.T) {
	src, err := os.ReadFile("serve.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	nonDemo := strings.Index(body, "// Non-demo path from here on.")
	loaded := strings.Index(body, "srv.LoadPersistedAPITokens(cmd.Context())")
	watch := strings.Index(body, "srv.WatchOutsidePasswordChanges(cmd.Context())")
	if nonDemo < 0 || loaded < 0 {
		t.Fatal("serve.go no longer has the non-demo start this test looks for; move the test with it")
	}
	if watch < 0 {
		t.Fatal("serve.go does not start the watch: sharko reset-admin would not log the admin out")
	}
	if watch < nonDemo || watch < loaded {
		t.Error("serve.go starts the watch before the non-demo users and keys are loaded")
	}
	if strings.Count(body, "WatchOutsidePasswordChanges(") != 1 {
		t.Error("serve.go starts the watch more than once")
	}
}
