package helm

// Story A of epic NO-LEFTOVERS-2026-11-29, item LO-02: a chart repository
// that asks for a sign-in, or whose index.yaml is bigger than Sharko reads,
// was answered "try again in a moment". These tests pin the two causes the
// callers now tell apart, and that the old error text stays the same (other
// code matches it: catalog_validate.go and catalog_repo_charts.go).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetIndex_SignInAnswers_AreToldApart(t *testing.T) {
	for _, tc := range []struct {
		status         int
		wantNeedsLogin bool
	}{
		{http.StatusUnauthorized, true},
		{http.StatusForbidden, true},
		{http.StatusNotFound, false},
		{http.StatusInternalServerError, false},
		{http.StatusBadGateway, false},
	} {
		srv := newIndexServer(t, tc.status)
		_, found, err := newPlainFetcherForTest().HasVersion(context.Background(), srv.URL, "podinfo", "6.8.0")
		if err == nil || found {
			t.Fatalf("status %d: want an error, got found=%v err=%v", tc.status, found, err)
		}
		if got := errors.Is(err, ErrIndexNeedsLogin); got != tc.wantNeedsLogin {
			t.Errorf("status %d: errors.Is(err, ErrIndexNeedsLogin) = %v, want %v", tc.status, got, tc.wantNeedsLogin)
		}
		// The text other code matches on is unchanged.
		if want := fmt.Sprintf("fetching index returned status %d", tc.status); !strings.Contains(err.Error(), want) {
			t.Errorf("status %d: error %q must still contain %q", tc.status, err.Error(), want)
		}
		var se *IndexStatusError
		if !errors.As(err, &se) || se.StatusCode != tc.status {
			t.Errorf("status %d: want an *IndexStatusError with that status, got %v", tc.status, err)
		}
	}
}

// newestEntry is the last thing in the index indexOfSize serves.
const newestEntry = "  - version: 6.8.0\n    urls: [podinfo-6.8.0.tgz]\n"

// indexOfSize serves an index.yaml of exactly size bytes. The chart named
// last is the newest one, written after the padding, so an index cut off at
// the limit loses it.
func indexOfSize(t *testing.T, size int) *httptest.Server {
	t.Helper()
	head := "apiVersion: v1\nentries:\n  podinfo:\n  - version: 6.7.1\n    urls: [podinfo-6.7.1.tgz]\n"
	tail := newestEntry
	padLen := size - len(head) - len(tail) - len("#\n")
	if padLen < 0 {
		t.Fatalf("size %d is too small", size)
	}
	body := head + "#" + strings.Repeat("x", padLen) + "\n" + tail
	if len(body) != size {
		t.Fatalf("built %d bytes, want %d", len(body), size)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestGetIndex_TooBig_IsSaidAsTooBig_NotAsNotFound(t *testing.T) {
	// The limit falls exactly where the newest entry starts. The old code
	// read up to the limit and parsed what it had: a valid index without
	// 6.8.0, so a published version was called "not found".
	srv := indexOfSize(t, maxIndexBytes+len(newestEntry))
	_, found, err := newPlainFetcherForTest().HasVersion(context.Background(), srv.URL, "podinfo", "6.8.0")
	if found {
		t.Fatal("an index Sharko did not read to the end cannot say the version is there")
	}
	if !errors.Is(err, ErrIndexTooLarge) {
		t.Fatalf("want ErrIndexTooLarge, got %v (an index cut off at the limit used to call a published version \"not found\")", err)
	}
	if strings.Contains(err.Error(), "not found in repo") {
		t.Errorf("a too-big index must never read as \"not found\": %q", err.Error())
	}
	// "reading index" is matched by catalog_validate.go and
	// catalog_repo_charts.go; the prefix stays.
	if !strings.HasPrefix(err.Error(), "reading index: ") {
		t.Errorf("error %q must keep the \"reading index: \" prefix", err.Error())
	}
}

func TestGetIndex_ExactlyAtTheLimit_IsRead(t *testing.T) {
	srv := indexOfSize(t, maxIndexBytes)
	resolved, found, err := newPlainFetcherForTest().HasVersion(context.Background(), srv.URL, "podinfo", "6.8.0")
	if err != nil || !found || resolved != "6.8.0" {
		t.Fatalf("an index of exactly the limit must be read whole: resolved=%q found=%v err=%v", resolved, found, err)
	}
}

// The orchestrator tells people "10 MB" (orchestrator.ChartIndexMaxSizeText,
// pinned in its own test). The limit here must be the same.
func TestMaxIndexBytes_Is10MB(t *testing.T) {
	if maxIndexBytes != 10<<20 {
		t.Errorf("maxIndexBytes = %d, want %d (10 MB): the sentences people read say 10 MB", maxIndexBytes, 10<<20)
	}
	if !strings.Contains(ErrIndexTooLarge.Error(), "10 MB") {
		t.Errorf("ErrIndexTooLarge = %q, want it to say 10 MB", ErrIndexTooLarge.Error())
	}
}
