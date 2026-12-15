package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sigstore/sigstore-go/pkg/root"

	"github.com/MoranWeissman/sharko/internal/catalog"
	"github.com/MoranWeissman/sharko/internal/catalog/signing"
)

func signedTestCatalog(t *testing.T, n int) *catalog.Catalog {
	t.Helper()
	var b strings.Builder
	b.WriteString("addons:\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `  - name: addon-%02d
    description: x
    chart: addon-%02d
    repo: https://charts.example.com
    default_namespace: addon-%02d
    maintainers: [m]
    license: Apache-2.0
    category: security
    curated_by: [cncf-graduated]
    signature:
      bundle: "https://bundles.example.com/addon-%02d.bundle"
`, i, i, i, i)
	}
	cat, err := catalog.LoadBytes([]byte(b.String()))
	if err != nil {
		t.Fatalf("LoadBytes: %v", err)
	}
	return cat
}

// fakeTrust stands in for the downloaded trust root. The verifyFn in these
// tests never looks at it; it only has to be non-nil.
type fakeTrust struct{ root.TrustedMaterial }

func trustLoads(context.Context) (root.TrustedMaterial, error) { return fakeTrust{}, nil }

func countVerified(cat *catalog.Catalog) int {
	n := 0
	for _, e := range cat.Entries() {
		if e.Verified {
			n++
		}
	}
	return n
}

// startWithin runs startCatalogVerification and fails the test if it does
// not return quickly. That is the whole point of it: the server opens its
// port right after this call.
func startWithin(t *testing.T, d time.Duration, start func() func()) func() {
	t.Helper()
	got := make(chan func(), 1)
	begin := time.Now()
	go func() { got <- start() }()
	select {
	case wait := <-got:
		if took := time.Since(begin); took > d {
			t.Fatalf("startCatalogVerification took %s, want under %s", took, d)
		}
		return wait
	case <-time.After(5 * time.Second):
		t.Fatal("startCatalogVerification did not return — the signature check is holding up the start")
		return nil
	}
}

// TestCatalogVerificationDoesNotBlock: the check runs in the background. The
// call returns at once with every entry still unverified and the catalog
// saying it is still checking; once the checks are let go, every answer lands
// and the catalog stops saying it is checking.
//
// Break-test: run the goroutine's body inline (what serve.go did before
// v4.2.1) and startWithin fails, because the verifier blocks until released.
func TestCatalogVerificationDoesNotBlock(t *testing.T) {
	cat := signedTestCatalog(t, 9)
	release := make(chan struct{})
	verify := func(ctx context.Context, _ []byte, _ string) (bool, string, error) {
		select {
		case <-release:
			return true, "signer", nil
		case <-ctx.Done():
			return false, "", ctx.Err()
		}
	}

	wait := startWithin(t, 100*time.Millisecond, func() func() {
		return startCatalogVerification(context.Background(), cat, signing.NewPendingTrust(),
			trustLoads, verify, catalogSignatureWorkers, time.Minute)
	})
	if !cat.SignaturesChecking() {
		t.Fatal("SignaturesChecking() = false while the check is still running")
	}
	if n := countVerified(cat); n != 0 {
		t.Fatalf("%d entries verified before any check finished", n)
	}

	close(release)
	wait()
	if n := countVerified(cat); n != 9 {
		t.Fatalf("%d of 9 entries verified after the check, want 9", n)
	}
	if cat.SignaturesChecking() {
		t.Fatal("SignaturesChecking() = true after the check finished")
	}
}

// TestCatalogVerificationStopsAtDeadline: checks that never answer are cut
// off by the one overall time limit; entries stay unverified and the catalog
// stops saying it is checking.
func TestCatalogVerificationStopsAtDeadline(t *testing.T) {
	cat := signedTestCatalog(t, 6)
	verify := func(ctx context.Context, _ []byte, _ string) (bool, string, error) {
		<-ctx.Done()
		return true, "too-late", ctx.Err()
	}
	wait := startCatalogVerification(context.Background(), cat, signing.NewPendingTrust(),
		trustLoads, verify, catalogSignatureWorkers, 200*time.Millisecond)

	finished := make(chan struct{})
	go func() { wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the signature check did not stop at its time limit")
	}
	if n := countVerified(cat); n != 0 {
		t.Fatalf("%d entries verified by checks that were cut off", n)
	}
	if cat.SignaturesChecking() {
		t.Fatal("SignaturesChecking() = true after the check stopped")
	}
}

// TestCatalogVerificationTrustRootDownloadIsUnderTheLimit: a trust-root
// download that never ends is cut off by the same overall time limit, and the
// pending trust root is filled in with the failure so nothing waits forever.
func TestCatalogVerificationTrustRootDownloadIsUnderTheLimit(t *testing.T) {
	cat := signedTestCatalog(t, 3)
	trust := signing.NewPendingTrust()
	hangs := func(ctx context.Context) (root.TrustedMaterial, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	var calls atomic.Int32
	verify := func(context.Context, []byte, string) (bool, string, error) {
		calls.Add(1)
		return true, "x", nil
	}
	wait := startCatalogVerification(context.Background(), cat, trust, hangs, verify,
		catalogSignatureWorkers, 200*time.Millisecond)

	finished := make(chan struct{})
	go func() { wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("a trust-root download that never ends held the check past its time limit")
	}
	if _, err := trust.TrustedMaterial(context.Background()); err == nil {
		t.Fatal("pending trust root was not filled in with the failure")
	}
	if calls.Load() != 0 {
		t.Fatalf("%d signatures checked with no trust root, want 0", calls.Load())
	}
}

// TestNoSignatureChecksWithoutTrustRoot: when the trust root fails to load,
// no signature is checked (so no signature file is downloaded), every entry
// stays unverified, and the verifier's pending trust root carries the error.
//
// Break-test: remove the early return after a failed trust-root load and the
// verifier is called once per signed entry.
func TestNoSignatureChecksWithoutTrustRoot(t *testing.T) {
	cat := signedTestCatalog(t, 5)
	trust := signing.NewPendingTrust()
	fails := func(context.Context) (root.TrustedMaterial, error) {
		return nil, errors.New("tuf.New: dial tcp: lookup tuf-repo-cdn.sigstore.dev: no such host")
	}
	var calls atomic.Int32
	verify := func(context.Context, []byte, string) (bool, string, error) {
		calls.Add(1)
		return false, "", errors.New("would have downloaded")
	}
	startCatalogVerification(context.Background(), cat, trust, fails, verify,
		catalogSignatureWorkers, time.Minute)()

	if calls.Load() != 0 {
		t.Fatalf("%d signatures checked with no trust root, want 0", calls.Load())
	}
	if n := countVerified(cat); n != 0 {
		t.Fatalf("%d entries verified with no trust root", n)
	}
	if _, err := trust.TrustedMaterial(context.Background()); err == nil {
		t.Fatal("pending trust root was not filled in with the failure")
	}
	if cat.SignaturesChecking() {
		t.Fatal("SignaturesChecking() = true after the check gave up")
	}
}

// TestCatalogVerificationUnsignedCatalogNeverSaysChecking: a catalog with no
// signatures (every CI image) never shows the "checking signatures" note.
func TestCatalogVerificationUnsignedCatalogNeverSaysChecking(t *testing.T) {
	cat, err := catalog.LoadBytes([]byte(`addons:
  - name: plain
    description: x
    chart: plain
    repo: https://charts.example.com
    default_namespace: plain
    maintainers: [m]
    license: Apache-2.0
    category: security
    curated_by: [cncf-graduated]
`))
	if err != nil {
		t.Fatal(err)
	}
	wait := startCatalogVerification(context.Background(), cat, signing.NewPendingTrust(),
		trustLoads, nil, catalogSignatureWorkers, time.Minute)
	if cat.SignaturesChecking() {
		t.Fatal("an unsigned catalog says it is checking signatures")
	}
	wait()
}

func TestCatalogVerificationSettings(t *testing.T) {
	if catalogSignatureWorkers != 4 {
		t.Errorf("catalogSignatureWorkers = %d, want 4", catalogSignatureWorkers)
	}
	if catalogSignatureCheckLimit != 2*time.Minute {
		t.Errorf("catalogSignatureCheckLimit = %s, want 2m", catalogSignatureCheckLimit)
	}
}
