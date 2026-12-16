// tufroot.go owns the production trust-root loader. The loader fetches
// the Sigstore public-good `trusted_root.json` via the standard TUF
// client and parses it into a root.TrustedMaterial that the verifier
// accepts via WithTrustedMaterial.
//
// The helper is one function call wide
// (`signing.LoadProductionTrustedRoot(ctx)`) so serve.go does not have
// to learn the TUF API and the TUF coupling stays contained in this
// package.
//
// Failure mode:
//   - TUF fetches reach out to https://tuf-repo-cdn.sigstore.dev. An
//     air-gapped Sharko deployment cannot reach that host. The caller
//     in serve.go is responsible for treating any error as warn-not-fatal
//     so the air-gapped boot path stays alive — the verifier just falls
//     back to its fail-closed staticTrust{} default and operators see
//     Verified=false on every signed entry, which is the correct
//     conservative outcome.
//   - This helper itself returns the error verbatim; it is the caller's
//     job to decide fatal vs. warn. Wrapping that decision into the
//     loader would force the same policy on every future caller.
package signing

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/theupdateframework/go-tuf/v2/metadata"
	"github.com/theupdateframework/go-tuf/v2/metadata/fetcher"
)

// tufCacheEnvVar is the operator-facing override for the on-disk TUF
// cache path. Empty (or unset) keeps the container-safe default.
const tufCacheEnvVar = "SHARKO_SIGSTORE_TUF_CACHE"

// defaultTUFCachePath is the container-safe fallback for the on-disk
// TUF cache. Sigstore-go's stock default (`$HOME/.sigstore/tuf`) is the
// classic shape that fails inside Sharko's Docker image — the runtime
// user has no `$HOME`, so the path resolves to `/.sigstore` and the
// kernel rejects the mkdir. `/tmp` is writable on most container
// images, but NOT on containers with readOnlyRootFilesystem: true unless
// /tmp is explicitly mounted. Sharko's Helm chart mounts a writable
// /tmp emptyDir (as of v4.0.3); earlier charts (v1.23 through v4.0.2)
// did not, which caused "mkdir /tmp/sigstore-tuf: read-only file system"
// and 0 verified signatures. Operators who want persistence can point
// SHARKO_SIGSTORE_TUF_CACHE at a mounted volume.
const defaultTUFCachePath = "/tmp/sigstore-tuf"

// resolveTUFCachePath picks the on-disk TUF cache directory.
//
// Order:
//  1. SHARKO_SIGSTORE_TUF_CACHE if set to a non-whitespace value.
//  2. defaultTUFCachePath (`/tmp/sigstore-tuf`) otherwise.
//
// Whitespace-only env values are treated as "unset" so an operator who
// sets `SHARKO_SIGSTORE_TUF_CACHE=" "` doesn't end up trying to write
// to a literal whitespace directory.
func resolveTUFCachePath() string {
	if v := strings.TrimSpace(os.Getenv(tufCacheEnvVar)); v != "" {
		return v
	}
	return defaultTUFCachePath
}

// TrustRootRequestTimeout is the time limit on each request the trust-root
// download makes. Without it the download used Go's default HTTP client,
// which has no time limit at all: a server (or proxy) that accepted the
// connection and never answered held Sharko's start forever (RC-420).
const TrustRootRequestTimeout = 10 * time.Second

// LoadProductionTrustedRoot fetches the Sigstore public-good
// `trusted_root.json` via TUF and parses it into a root.TrustedMaterial
// suitable for signing.WithTrustedMaterial.
//
// Cache path defaults to `/tmp/sigstore-tuf`, which is writable on most
// container images but NOT on containers with readOnlyRootFilesystem: true
// unless /tmp is explicitly mounted (Sharko's Helm chart does this as of
// v4.0.3). Operators who want persistence across container restarts can point
// `SHARKO_SIGSTORE_TUF_CACHE` at a mounted volume. The repository base
// URL is the public good mirror. The first call from a fresh cache
// reaches out to https://tuf-repo-cdn.sigstore.dev to pull the root
// metadata + the trusted_root.json target; subsequent calls re-use the
// on-disk cache subject to the TUF metadata expiry.
//
// Two time limits apply. Every request the download makes is limited to
// TrustRootRequestTimeout, and the whole call returns as soon as ctx ends.
// The TUF client underneath does not take a ctx, so on ctx's end the
// download is left to finish (or hit its own request limit) in the
// background and its result is dropped.
func LoadProductionTrustedRoot(ctx context.Context) (root.TrustedMaterial, error) {
	opts := tuf.DefaultOptions()
	opts.CachePath = resolveTUFCachePath()
	return loadTrustedRoot(ctx, opts, TrustRootRequestTimeout)
}

// loadTrustedRoot is LoadProductionTrustedRoot with the TUF options and the
// per-request time limit passed in, so tests can point it at a local server
// that never answers.
func loadTrustedRoot(ctx context.Context, opts *tuf.Options, requestTimeout time.Duration) (root.TrustedMaterial, error) {
	// The default fetcher keeps its one-try retry setting; only its HTTP
	// client is swapped for one with a time limit. (NewFetcherWithHTTPClient
	// would drop the retry setting, so it is not used.)
	f := fetcher.NewDefaultFetcher()
	f.SetHTTPUserAgent("sharko-catalog-signing/1.0")
	f.SetHTTPClient(&http.Client{Timeout: requestTimeout})
	opts.Fetcher = f

	type result struct {
		tm  root.TrustedMaterial
		err error
	}
	done := make(chan result, 1)
	go func() {
		tm, err := fetchTrustedRoot(opts)
		done <- result{tm: tm, err: err}
	}()
	select {
	case r := <-done:
		return r.tm, r.err
	case <-ctx.Done():
		return nil, &trustRootError{stage: TrustRootStageTimeLimit, err: ctx.Err()}
	}
}

// The steps of the trust-root download, in Sharko's own fixed words. The
// log line for a failed download names the step with TrustRootStage, because
// the error value itself is reduced to its kind ("timeout", "dns", ...) by the
// log sink, like every error Sharko logs.
const (
	TrustRootStageSetup     = "tuf.New"
	TrustRootStageDownload  = "tuf GetTarget(trusted_root.json)"
	TrustRootStageParse     = "parse trusted_root.json"
	TrustRootStageTimeLimit = "time limit"
	TrustRootStageUnknown   = "unknown"
)

// trustRootError carries which step of the download failed.
type trustRootError struct {
	stage string
	err   error
}

func (e *trustRootError) Error() string { return e.stage + ": " + e.err.Error() }
func (e *trustRootError) Unwrap() error { return e.err }

// TrustRootStage says which step of the trust-root download err came from:
// one of the TrustRootStage* constants, never text taken from err.
func TrustRootStage(err error) string {
	var te *trustRootError
	if errors.As(err, &te) {
		return te.stage
	}
	return TrustRootStageUnknown
}

// The reasons a trust-root download fails, in Sharko's own fixed words. The
// log sink never prints an error's own text (it can carry addresses and
// tokens), so before v4.2.1 the runbook's "look for read-only file system in
// err" stopped working the moment the error was logged as a value.
// TrustRootReason gives the operator the same diagnosis from the error's
// type alone.
const (
	TrustRootReasonTimeLimit      = "time limit reached"
	TrustRootReasonCacheNotWrite  = "cache folder cannot be written"
	TrustRootReasonCertificate    = "certificate not trusted"
	TrustRootReasonNetworkTimeout = "network timeout"
	TrustRootReasonDNS            = "host name not found"
	TrustRootReasonConnection     = "connection failed"
	TrustRootReasonHTTPStatus     = "server answered with an error"
	TrustRootReasonOther          = "other"
)

// TrustRootReason says why the trust-root download failed: one of the
// TrustRootReason* constants, worked out from the error's type and wrapped
// sentinels, never from its text.
func TrustRootReason(err error) string {
	if err == nil {
		return ""
	}
	if TrustRootStage(err) == TrustRootStageTimeLimit {
		return TrustRootReasonTimeLimit
	}
	if errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EACCES) || errors.Is(err, fs.ErrPermission) {
		return TrustRootReasonCacheNotWrite
	}
	var unknownCA x509.UnknownAuthorityError
	var certInvalid x509.CertificateInvalidError
	var hostname x509.HostnameError
	var tlsVerify *tls.CertificateVerificationError
	if errors.As(err, &unknownCA) || errors.As(err, &certInvalid) || errors.As(err, &hostname) || errors.As(err, &tlsVerify) {
		return TrustRootReasonCertificate
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return TrustRootReasonDNS
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return TrustRootReasonNetworkTimeout
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
		return TrustRootReasonConnection
	}
	var httpErr *metadata.ErrDownloadHTTP
	if errors.As(err, &httpErr) {
		return TrustRootReasonHTTPStatus
	}
	return TrustRootReasonOther
}

func fetchTrustedRoot(opts *tuf.Options) (root.TrustedMaterial, error) {
	client, err := tuf.New(opts)
	if err != nil {
		return nil, &trustRootError{stage: TrustRootStageSetup, err: err}
	}

	trustedRootJSON, err := client.GetTarget("trusted_root.json")
	if err != nil {
		return nil, &trustRootError{stage: TrustRootStageDownload, err: err}
	}

	tr, err := root.NewTrustedRootFromJSON(trustedRootJSON)
	if err != nil {
		return nil, &trustRootError{stage: TrustRootStageParse, err: err}
	}
	return tr, nil
}
