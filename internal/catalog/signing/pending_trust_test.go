package signing

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sigstore/sigstore-go/pkg/tuf"

	"github.com/MoranWeissman/sharko/internal/catalog/sources"
)

// countingBundleServer answers every request with a body that is not a valid
// bundle and counts the requests.
func countingBundleServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

var testPolicy = sources.TrustPolicy{Identities: []string{"^https://github.com/example/.*$"}}

// TestNoDownloadsWithoutTrustRoot: when the trust root did not load, the
// verifier must not download any signature file — the answer can only be
// "not verified". It used to download every bundle anyway (45 on every start).
//
// Break-test: move the trust check in VerifyEntry back below fetchBundle and
// the server counts one request per call.
func TestNoDownloadsWithoutTrustRoot(t *testing.T) {
	srv, hits := countingBundleServer(t)

	cases := map[string]*Verifier{
		"no trust root configured": NewVerifier(srv.Client()),
		"trust root download failed": func() *Verifier {
			p := NewPendingTrust()
			p.Set(nil, errors.New("tuf.New: dial tcp: i/o timeout"))
			return NewVerifier(srv.Client(), WithPendingTrust(p))
		}(),
	}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			before := hits.Load()
			for i := 0; i < 5; i++ {
				ok, issuer, err := v.VerifyEntry(context.Background(), []byte("payload"), srv.URL+"/x.bundle", testPolicy)
				if ok || issuer != "" {
					t.Fatalf("verified without a trust root: ok=%v issuer=%q", ok, issuer)
				}
				if err == nil {
					t.Fatal("expected a trust-root error, got nil")
				}
			}
			// The whole-file path follows the same rule.
			if ok, _, err := v.Verify(context.Background(), []byte("catalog"), srv.URL+"/c.bundle", testPolicy); ok || err == nil {
				t.Fatalf("Verify without a trust root: ok=%v err=%v", ok, err)
			}
			if got := hits.Load() - before; got != 0 {
				t.Fatalf("%d signature files were downloaded with no trust root, want 0", got)
			}
		})
	}
}

// TestPendingTrustWaitsForSet: a check that starts before the trust root is
// known waits for it, and does not download anything until then.
func TestPendingTrustWaitsForSet(t *testing.T) {
	srv, hits := countingBundleServer(t)
	p := NewPendingTrust()
	v := NewVerifier(srv.Client(), WithPendingTrust(p))

	done := make(chan error, 1)
	go func() {
		_, _, err := v.VerifyEntry(context.Background(), []byte("payload"), srv.URL+"/x.bundle", testPolicy)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("check returned before the trust root was known: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if hits.Load() != 0 {
		t.Fatal("a signature file was downloaded before the trust root was known")
	}
	p.Set(nil, errors.New("offline"))
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected the trust-root error once Set was called")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("check still waiting after Set")
	}
	if hits.Load() != 0 {
		t.Fatal("a signature file was downloaded although the trust root failed")
	}
}

// TestPendingTrustHonorsCtx: a check waiting for the trust root gives up when
// its own ctx ends.
func TestPendingTrustHonorsCtx(t *testing.T) {
	p := NewPendingTrust()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := p.TrustedMaterial(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("TrustedMaterial = %v, want a deadline error", err)
	}
	// Only the first Set counts.
	p.Set(nil, errors.New("first"))
	p.Set(nil, errors.New("second"))
	if _, err := p.TrustedMaterial(context.Background()); err == nil || err.Error() != "first" {
		t.Fatalf("TrustedMaterial = %v, want the first Set's error", err)
	}
}

// hangingServer accepts every request and never answers until the test ends.
func hangingServer(t *testing.T) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})
	return srv
}

func hangingTUFOptions(t *testing.T, srv *httptest.Server) *tuf.Options {
	t.Helper()
	opts := tuf.DefaultOptions()
	opts.CachePath = t.TempDir()
	opts.RepositoryBaseURL = srv.URL
	return opts
}

// TestTrustRootDownloadHasARequestTimeLimit: a TUF server that accepts the
// connection and never answers must not hold the download forever. It used
// Go's default HTTP client, which has no time limit.
//
// Break-test: remove the SetHTTPClient line in loadTrustedRoot and this test
// hits its 10 s guard (ctx is Background, so only the request limit can end it).
func TestTrustRootDownloadHasARequestTimeLimit(t *testing.T) {
	srv := hangingServer(t)
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := loadTrustedRoot(context.Background(), hangingTUFOptions(t, srv), 300*time.Millisecond)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a server that never answers produced a trust root")
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Fatalf("took %s with a 300ms request limit", took)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("trust-root download still waiting on a server that never answers — no request time limit")
	}
}

// TestTrustRootDownloadStopsWhenCtxEnds: the whole download returns when the
// caller's ctx ends, even if the request limit is long.
func TestTrustRootDownloadStopsWhenCtxEnds(t *testing.T) {
	srv := hangingServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := loadTrustedRoot(ctx, hangingTUFOptions(t, srv), time.Minute)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want a deadline error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trust-root download ignored its ctx")
	}
}

func TestTrustRootRequestTimeoutIsTenSeconds(t *testing.T) {
	if TrustRootRequestTimeout != 10*time.Second {
		t.Fatalf("TrustRootRequestTimeout = %s, want 10s", TrustRootRequestTimeout)
	}
	if defaultBundleFetchTimeout != 10*time.Second {
		t.Fatalf("defaultBundleFetchTimeout = %s, want 10s", defaultBundleFetchTimeout)
	}
}

// TestTrustRootStageNamesTheStep: the log line for a failed download names
// the step with Sharko's own words, because the log sink reduces the error
// value itself to its kind.
func TestTrustRootStageNamesTheStep(t *testing.T) {
	srv := hangingServer(t)
	_, err := loadTrustedRoot(context.Background(), hangingTUFOptions(t, srv), 200*time.Millisecond)
	if got := TrustRootStage(err); got != TrustRootStageSetup {
		t.Fatalf("TrustRootStage = %q for a server that never answers, want %q (err: %v)", got, TrustRootStageSetup, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = loadTrustedRoot(ctx, hangingTUFOptions(t, srv), time.Minute)
	if got := TrustRootStage(err); got != TrustRootStageTimeLimit {
		t.Fatalf("TrustRootStage = %q when ctx ended, want %q", got, TrustRootStageTimeLimit)
	}
	if got := TrustRootStage(errors.New("something else")); got != TrustRootStageUnknown {
		t.Fatalf("TrustRootStage = %q for a foreign error, want %q", got, TrustRootStageUnknown)
	}
}
