package catalog

import (
	"context"
	"log/slog"
	"sync"
)

// SignatureCheckSummary says how one signature check of the catalog went.
type SignatureCheckSummary struct {
	// Signed is how many entries carry a signature to check.
	Signed int
	// Checked is how many of those got an answer before the check ended.
	Checked int
	// Verified is how many of the checked entries verified.
	Verified int
	// Stopped is true when ctx ended before every signed entry was checked.
	// The entries that were not checked keep Verified=false.
	Stopped bool
}

// SignedEntryCount returns how many entries carry a signature bundle address.
func (c *Catalog) SignedEntryCount() int {
	n := 0
	for _, e := range c.Entries() {
		if e.Signature != nil && e.Signature.Bundle != "" {
			n++
		}
	}
	return n
}

// VerifySignatures checks the signature of every signed entry with verifyFn,
// using `workers` goroutines, and writes each answer into the catalog with
// SetVerification as soon as it has it.
//
// It exists so the server does not have to wait for the check before it opens
// its port. Each check downloads a small signature file over the network, and
// on a slow or proxied network 45 of them one after another took longer than
// the pod is given to start (RC-420, finding 1). The catalog is published with
// every entry Verified=false, which is the safe answer, and this runs in the
// background to fill the real answers in.
//
// The check stops when ctx ends. Entries that were not checked by then keep
// Verified=false and the summary says Stopped. An error from verifyFn (a
// download that failed, for example) leaves that entry Verified=false and is
// logged, the same way the loader has always treated it.
func (c *Catalog) VerifySignatures(ctx context.Context, verifyFn VerifyEntryFunc, workers int) SignatureCheckSummary {
	var summary SignatureCheckSummary
	if c == nil || verifyFn == nil {
		return summary
	}
	if workers < 1 {
		workers = 1
	}
	log := slog.Default().With("component", "catalog-loader")

	var signed []CatalogEntry
	for _, e := range c.Entries() {
		if e.Signature != nil && e.Signature.Bundle != "" {
			signed = append(signed, e)
		}
	}
	summary.Signed = len(signed)
	if len(signed) == 0 {
		return summary
	}

	jobs := make(chan CatalogEntry)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for e := range jobs {
				// A check that was cut off by ctx is not an answer: it
				// stays unchecked rather than being counted as a failure.
				if ctx.Err() != nil {
					continue
				}
				payload, cerr := e.canonicalBytes()
				if cerr != nil {
					log.Warn("catalog entry canonical serialization failed",
						"entry", e.Name, "err", cerr)
					continue
				}
				ok, issuer, verr := verifyFn(ctx, payload, e.Signature.Bundle)
				if ctx.Err() != nil {
					continue
				}
				if verr != nil {
					// Same line the loader writes. The bundle address is
					// never logged (it may carry a token).
					log.Warn("catalog entry signature verification errored",
						"entry", e.Name,
						"err", verr)
				}
				c.SetVerification(e.Name, ok, issuer)
				mu.Lock()
				summary.Checked++
				if ok {
					summary.Verified++
				}
				mu.Unlock()
			}
		}()
	}

feed:
	for _, e := range signed {
		select {
		case jobs <- e:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	summary.Stopped = summary.Checked < summary.Signed && ctx.Err() != nil
	return summary
}
