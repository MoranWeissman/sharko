package signing

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

// TestTrustRootReasonFixedWords pins the reason words by exact text: the
// runbook (docs/site/operator/catalog-trust-root-unavailable.md) lists them.
func TestTrustRootReasonFixedWords(t *testing.T) {
	want := map[string]string{
		TrustRootReasonTimeLimit:      "time limit reached",
		TrustRootReasonCacheNotWrite:  "cache folder cannot be written",
		TrustRootReasonCertificate:    "certificate not trusted",
		TrustRootReasonNetworkTimeout: "network timeout",
		TrustRootReasonDNS:            "host name not found",
		TrustRootReasonConnection:     "connection failed",
		TrustRootReasonHTTPStatus:     "server answered with an error",
		TrustRootReasonOther:          "other",
	}
	for got, w := range want {
		if got != w {
			t.Errorf("reason constant = %q, want %q", got, w)
		}
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

// TestTrustRootReasonFromErrorTypes: each reason comes from the error's type
// or a wrapped sentinel, the way the TUF client wraps them, never its words.
func TestTrustRootReasonFromErrorTypes(t *testing.T) {
	wrapDownload := func(err error) error {
		return &trustRootError{stage: TrustRootStageDownload,
			err: fmt.Errorf("tuf refresh failed: %w", &url.Error{Op: "Get", URL: "https://tuf.example/x", Err: err})}
	}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"read-only cache", &trustRootError{stage: TrustRootStageSetup, err: fmt.Errorf("failed to load metadata: %w", &os.PathError{Op: "mkdir", Path: "/tmp/sigstore-tuf", Err: syscall.EROFS})}, TrustRootReasonCacheNotWrite},
		{"cache permission denied", &trustRootError{stage: TrustRootStageSetup, err: &os.PathError{Op: "mkdir", Path: "/x", Err: syscall.EACCES}}, TrustRootReasonCacheNotWrite},
		{"company proxy certificate", wrapDownload(x509.UnknownAuthorityError{}), TrustRootReasonCertificate},
		{"dns", wrapDownload(&net.DNSError{Err: "no such host", Name: "tuf.example", IsNotFound: true}), TrustRootReasonDNS},
		{"network timeout", wrapDownload(timeoutErr{}), TrustRootReasonNetworkTimeout},
		{"connection refused", wrapDownload(&net.OpError{Op: "dial", Net: "tcp", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}), TrustRootReasonConnection},
		{"http status", &trustRootError{stage: TrustRootStageDownload, err: fmt.Errorf("x: %w", &metadata.ErrDownloadHTTP{StatusCode: 403, URL: "u"})}, TrustRootReasonHTTPStatus},
		{"time limit", &trustRootError{stage: TrustRootStageTimeLimit, err: context.DeadlineExceeded}, TrustRootReasonTimeLimit},
		{"anything else", &trustRootError{stage: TrustRootStageParse, err: errors.New("bad json")}, TrustRootReasonOther},
	}
	for _, tc := range cases {
		if got := TrustRootReason(tc.err); got != tc.want {
			t.Errorf("%s: TrustRootReason = %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := TrustRootReason(nil); got != "" {
		t.Errorf("TrustRootReason(nil) = %q, want empty", got)
	}
}

// TestTrustRootReasonRealDownloads runs the real TUF client against local
// servers, so the reasons hold for the errors the client really returns,
// not only for errors this test made up.
//
// Break-test: drop the EROFS/EACCES/ErrPermission line from TrustRootReason
// and the read-only cache case answers "other".
func TestTrustRootReasonRealDownloads(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only folder; the cache case needs a normal user")
	}
	t.Run("cache folder cannot be written", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		t.Cleanup(srv.Close)
		ro := t.TempDir()
		if err := os.Chmod(ro, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
		opts := tuf.DefaultOptions()
		opts.CachePath = filepath.Join(ro, "sigstore-tuf")
		opts.RepositoryBaseURL = srv.URL
		_, err := loadTrustedRoot(context.Background(), opts, 2*time.Second)
		if err == nil {
			t.Fatal("download into a read-only folder worked")
		}
		if got := TrustRootReason(err); got != TrustRootReasonCacheNotWrite {
			t.Fatalf("reason = %q (stage %q, err %v), want %q", got, TrustRootStage(err), err, TrustRootReasonCacheNotWrite)
		}
	})
	t.Run("server answers with an error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "nope", http.StatusForbidden)
		}))
		t.Cleanup(srv.Close)
		opts := tuf.DefaultOptions()
		opts.CachePath = t.TempDir()
		opts.RepositoryBaseURL = srv.URL
		_, err := loadTrustedRoot(context.Background(), opts, 2*time.Second)
		if err == nil {
			t.Fatal("download from a server that answers 403 worked")
		}
		if got := TrustRootReason(err); got != TrustRootReasonHTTPStatus {
			t.Fatalf("reason = %q (stage %q, err %v), want %q", got, TrustRootStage(err), err, TrustRootReasonHTTPStatus)
		}
	})
	t.Run("server never answers", func(t *testing.T) {
		srv := hangingServer(t)
		_, err := loadTrustedRoot(context.Background(), hangingTUFOptions(t, srv), 200*time.Millisecond)
		if err == nil {
			t.Fatal("download from a server that never answers worked")
		}
		if got := TrustRootReason(err); got != TrustRootReasonNetworkTimeout {
			t.Fatalf("reason = %q (stage %q, err %v), want %q", got, TrustRootStage(err), err, TrustRootReasonNetworkTimeout)
		}
	})
}
