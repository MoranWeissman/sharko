//go:build verify

package verifyinstall

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"testing"
)

// TestVerifyInstall is `make verify-install`. It reads its settings from the
// environment (see docs/site/getting-started/check-your-install.md) and runs
// the check against the Sharko you name. It is only built with -tags=verify,
// so a plain `go test ./...` never aims at anybody's Sharko.
func TestVerifyInstall(t *testing.T) {
	cfg := ConfigFromEnv(os.Getenv)
	cfg.DocsRoot = filepath.Join("..", "..", "docs", "site")
	cfg.WorkDir = filepath.Join("..", "..", "_dist", "verify")
	// Ctrl-C stops the waiting, and the clean-up still runs.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := Run(ctx, cfg, os.Stdout); err != nil {
		t.Fatal(err)
	}
}
