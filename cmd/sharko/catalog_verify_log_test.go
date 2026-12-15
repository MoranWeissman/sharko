package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/internal/catalog/signing"
	"github.com/MoranWeissman/sharko/internal/logging"
)

// TestTrustRootFailureLogSaysWhyThroughTheSink: the log sink never prints
// an error's own words, so the "read-only file system" the runbook used to
// tell operators to look for in `err` is gone from the log. The warning
// carries `stage` and `reason` in Sharko's fixed words instead, and they
// must survive the real sink.
//
// Break-test: drop the "reason" attribute from the warning in
// startCatalogVerification and this test fails.
func TestTrustRootFailureLogSaysWhyThroughTheSink(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(logging.NewRedactHandler(slog.NewJSONHandler(&buf, nil))))
	t.Cleanup(func() { slog.SetDefault(prev) })

	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only folder, and the download would then reach the real Sigstore")
	}
	// The real production loader, with its cache pointed at a folder it
	// cannot write. It fails at its first step, on disk, before any request.
	ro := t.TempDir()
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	cachePath := filepath.Join(ro, "sigstore-tuf")
	t.Setenv("SHARKO_SIGSTORE_TUF_CACHE", cachePath)

	startCatalogVerification(context.Background(), signedTestCatalog(t, 2), signing.NewPendingTrust(),
		signing.LoadProductionTrustedRoot, nil, catalogSignatureWorkers, time.Minute)()

	var warn map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["msg"] == "sigstore trust root unavailable; signed entries will surface as unverified" {
			warn = m
		}
	}
	if warn == nil {
		t.Fatalf("no trust-root warning in the log:\n%s", buf.String())
	}
	if warn["stage"] != signing.TrustRootStageSetup {
		t.Errorf("stage = %v, want %q", warn["stage"], signing.TrustRootStageSetup)
	}
	if warn["reason"] != "cache folder cannot be written" {
		t.Errorf("reason = %v, want %q", warn["reason"], "cache folder cannot be written")
	}
	if strings.Contains(buf.String(), cachePath) {
		t.Error("the error's own words reached the log; the sink must reduce them to their kind")
	}
}
