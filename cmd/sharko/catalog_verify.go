package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/sigstore/sigstore-go/pkg/root"

	"github.com/MoranWeissman/sharko/internal/catalog"
	"github.com/MoranWeissman/sharko/internal/catalog/signing"
)

// catalogSignatureWorkers is how many signature checks run at the same time.
// Each check is one small download; four at once is enough to finish 45 in a
// few seconds on a slow network without opening a burst of connections.
const catalogSignatureWorkers = 4

// catalogSignatureCheckLimit is the time limit on the whole signature check,
// trust-root download included. Entries not checked by then stay unverified.
const catalogSignatureCheckLimit = 2 * time.Minute

// trustRootLoader downloads the Sigstore trust root.
// signing.LoadProductionTrustedRoot in production; a stub in tests.
type trustRootLoader func(ctx context.Context) (root.TrustedMaterial, error)

// startCatalogVerification checks the embedded catalog's signatures in the
// background and returns at once, so the server can open its port first.
//
// Why: Sharko used to download and check every signature, one after another,
// BEFORE it opened its port. On a corporate proxy that took about 2 minutes,
// the liveness probe killed the pod after about 30 seconds, and the pod never
// started. With outside traffic blocked it would have taken about 23 minutes.
// The signature only feeds the "verified" field, so there is no reason to
// hold the whole server for it (RC-420, finding 1).
//
// What it does, in the background, under ONE time limit (limit) for all of it:
//
//  1. Downloads the trust root with loadTrust and hands the result to trust,
//     which every verifier built with signing.WithPendingTrust waits on (the
//     third-party catalog fetcher uses the same verifier).
//  2. If the trust root did not load, stops there: no signature file is
//     downloaded, because without a trust root the answer can only be "not
//     verified".
//  3. Otherwise checks the signed entries with `workers` goroutines.
//
// While it runs, cat.SignaturesChecking() is true, so the API can tell the UI
// that an unverified entry may simply not have been checked yet. Entries start
// as Verified=false, which is the safe answer if the check never finishes.
//
// The returned wait func blocks until the background work is done. Tests use
// it; serve.go does not need to.
func startCatalogVerification(
	parent context.Context,
	cat *catalog.Catalog,
	trust *signing.PendingTrust,
	loadTrust trustRootLoader,
	verifyFn catalog.VerifyEntryFunc,
	workers int,
	limit time.Duration,
) (wait func()) {
	signed := cat.SignedEntryCount()
	if signed > 0 {
		cat.SetSignaturesChecking(true)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cat.SetSignaturesChecking(false)

		ctx, cancel := context.WithTimeout(parent, limit)
		defer cancel()

		tm, err := loadTrust(ctx)
		trust.Set(tm, err)
		if err != nil {
			// stage and reason are signing's fixed words for which step
			// failed and why; err is handed to slog as a value, so the log
			// sink reduces it to its kind.
			slog.Warn("sigstore trust root unavailable; signed entries will surface as unverified",
				"stage", signing.TrustRootStage(err),
				"reason", signing.TrustRootReason(err),
				"err", err)
			if signed > 0 {
				slog.Warn("catalog signature check skipped: no trust root, so no signature was downloaded",
					"signed", signed)
			}
			return
		}
		slog.Info("sigstore trust root loaded")
		if signed == 0 {
			return
		}

		start := time.Now()
		summary := cat.VerifySignatures(ctx, verifyFn, workers)
		if summary.Stopped {
			slog.Warn("catalog signature check stopped at its time limit; entries not checked show as unverified",
				"limit", limit.String(),
				"signed", summary.Signed,
				"checked", summary.Checked,
				"verified", summary.Verified)
			return
		}
		slog.Info("catalog signature check finished",
			"signed", summary.Signed,
			"checked", summary.Checked,
			"verified", summary.Verified,
			"took", time.Since(start).Round(time.Millisecond).String())
	}()
	return func() { <-done }
}
