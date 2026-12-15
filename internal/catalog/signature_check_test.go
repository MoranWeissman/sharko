package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// signedCatalogYAML builds a catalog with `signed` entries that carry a
// signature bundle address and `unsigned` entries that do not.
func signedCatalogYAML(signed, unsigned int) []byte {
	var b strings.Builder
	b.WriteString("addons:\n")
	entry := func(name, sig string) {
		fmt.Fprintf(&b, `  - name: %s
    description: x
    chart: %s
    repo: https://charts.example.com
    default_namespace: %s
    maintainers: [m]
    license: Apache-2.0
    category: security
    curated_by: [cncf-graduated]
    source_url: https://github.com/example/%s
%s`, name, name, name, name, sig)
	}
	for i := 0; i < signed; i++ {
		name := fmt.Sprintf("signed-%02d", i)
		entry(name, fmt.Sprintf("    signature:\n      bundle: \"https://bundles.example.com/%s.bundle\"\n", name))
	}
	for i := 0; i < unsigned; i++ {
		entry(fmt.Sprintf("plain-%02d", i), "")
	}
	return []byte(b.String())
}

func loadSigned(t *testing.T, signed, unsigned int) *Catalog {
	t.Helper()
	cat, err := LoadBytes(signedCatalogYAML(signed, unsigned))
	if err != nil {
		t.Fatalf("LoadBytes: %v", err)
	}
	return cat
}

// TestCatalogLockGuardsBackgroundWrites is the race test for the catalog's
// lock. Two background jobs write entry fields while handlers read the list:
// the Scorecard job (UpdateScore — this race existed before v4.2.1) and the
// signature check that now runs after startup (SetVerification).
//
// Run under -race. Break-test: drop the lock from UpdateScore or
// SetVerification (or from Entries/List/Get) and -race reports a data race.
func TestCatalogLockGuardsBackgroundWrites(t *testing.T) {
	cat := loadSigned(t, 8, 4)
	names := make([]string, 0, cat.Len())
	for _, e := range cat.Entries() {
		names = append(names, e.Name)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	// Readers — what request handlers do.
	for r := 0; r < 3; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				for _, e := range cat.Entries() {
					_ = e.Verified
					_ = e.SecurityScore.Value
				}
				_ = cat.List(Query{})
				if e, ok := cat.Get(names[0]); ok {
					_ = e.SignatureIdentity
				}
			}
		}()
	}
	// Writers — the Scorecard job and the signature check.
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			cat.UpdateScore(names[i%len(names)], float64(i%10), "2026-12-15")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			cat.SetVerification(names[i%len(names)], i%2 == 0, "who")
		}
	}()
	time.Sleep(50 * time.Millisecond)
	close(stop)
	wg.Wait()
}

func TestSetVerification(t *testing.T) {
	cat := loadSigned(t, 1, 0)
	if !cat.SetVerification("signed-00", true, "https://github.com/example/x") {
		t.Fatal("SetVerification on a known entry returned false")
	}
	e, _ := cat.Get("signed-00")
	if !e.Verified || e.SignatureIdentity != "https://github.com/example/x" {
		t.Fatalf("entry not updated: verified=%v identity=%q", e.Verified, e.SignatureIdentity)
	}
	if cat.SetVerification("no-such-entry", true, "x") {
		t.Fatal("SetVerification on an unknown entry returned true")
	}
	var nilCat *Catalog
	if nilCat.SetVerification("x", true, "y") || nilCat.SignaturesChecking() {
		t.Fatal("nil catalog must be a no-op")
	}
}

// TestVerifySignaturesFillsInEveryAnswer: every signed entry is checked,
// unsigned entries are never handed to the verifier, the answers land in
// the catalog, and no more than `workers` checks run at the same time.
func TestVerifySignaturesFillsInEveryAnswer(t *testing.T) {
	cat := loadSigned(t, 12, 3)
	if got := cat.SignedEntryCount(); got != 12 {
		t.Fatalf("SignedEntryCount = %d, want 12", got)
	}

	var inFlight, maxInFlight, calls atomic.Int32
	verify := func(ctx context.Context, payload []byte, bundleURL string) (bool, string, error) {
		calls.Add(1)
		n := inFlight.Add(1)
		for {
			m := maxInFlight.Load()
			if n <= m || maxInFlight.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		inFlight.Add(-1)
		if !strings.HasPrefix(bundleURL, "https://bundles.example.com/signed-") {
			return false, "", fmt.Errorf("unexpected bundle %q", bundleURL)
		}
		if len(payload) == 0 {
			return false, "", errors.New("empty payload")
		}
		// Odd-numbered entries fail to verify; even ones verify.
		if strings.Contains(bundleURL, "1.bundle") || strings.Contains(bundleURL, "3.bundle") ||
			strings.Contains(bundleURL, "5.bundle") || strings.Contains(bundleURL, "7.bundle") ||
			strings.Contains(bundleURL, "9.bundle") {
			return false, "", nil
		}
		return true, "signer", nil
	}

	summary := cat.VerifySignatures(context.Background(), verify, 4)
	if summary.Signed != 12 || summary.Checked != 12 || summary.Verified != 6 || summary.Stopped {
		t.Fatalf("summary = %+v, want signed=12 checked=12 verified=6 stopped=false", summary)
	}
	if got := calls.Load(); got != 12 {
		t.Fatalf("verifier called %d times, want 12 (unsigned entries must not be checked)", got)
	}
	if got := maxInFlight.Load(); got > 4 {
		t.Fatalf("%d checks ran at once, want at most 4", got)
	}
	if got := maxInFlight.Load(); got < 2 {
		t.Fatalf("checks never overlapped (max %d at once) — the check is not running in parallel", got)
	}
	verified := 0
	for _, e := range cat.Entries() {
		if e.Verified {
			verified++
			if e.SignatureIdentity != "signer" {
				t.Errorf("%s verified with identity %q", e.Name, e.SignatureIdentity)
			}
		}
		if strings.HasPrefix(e.Name, "plain-") && e.Verified {
			t.Errorf("unsigned entry %s shows verified", e.Name)
		}
	}
	if verified != 6 {
		t.Fatalf("%d entries verified in the catalog, want 6", verified)
	}
}

// TestVerifySignaturesStopsWhenCtxEnds: a verifier that never answers is cut
// off by the time limit, the call returns, nothing shows as verified, and the
// summary says it stopped.
func TestVerifySignaturesStopsWhenCtxEnds(t *testing.T) {
	cat := loadSigned(t, 10, 0)
	verify := func(ctx context.Context, _ []byte, _ string) (bool, string, error) {
		<-ctx.Done()
		return true, "too-late", ctx.Err()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	done := make(chan SignatureCheckSummary, 1)
	go func() { done <- cat.VerifySignatures(ctx, verify, 4) }()
	var summary SignatureCheckSummary
	select {
	case summary = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("VerifySignatures did not return after its ctx ended")
	}
	if !summary.Stopped || summary.Checked != 0 || summary.Verified != 0 {
		t.Fatalf("summary = %+v, want stopped with nothing checked", summary)
	}
	for _, e := range cat.Entries() {
		if e.Verified {
			t.Fatalf("%s shows verified after a check that was cut off", e.Name)
		}
	}
}
