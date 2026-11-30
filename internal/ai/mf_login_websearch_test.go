package ai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// mf_login_websearch_test.go — must-fix round (NO-LEFTOVERS-2026-11-29),
// PRE-AUTH-3. The AI assistant's web search used a plain HTTP client, which
// follows a redirect to any address, and read the whole answer with no size
// limit.

const searchPageForTest = `<div class="result__title"><a href="https://example.com/">Example title</a></div>` +
	`<a class="result__snippet" href="https://example.com/">Example snippet</a>`

// useWebSearchForTest points the search at url with the given client maker,
// and puts both back when the test ends. Never use it with t.Parallel.
func useWebSearchForTest(t *testing.T, url string, client func() *http.Client) {
	t.Helper()
	oldURL, oldClient := webSearchURL, newWebSearchClient
	webSearchURL = url
	if client != nil {
		newWebSearchClient = client
	}
	t.Cleanup(func() { webSearchURL, newWebSearchClient = oldURL, oldClient })
}

// TestWebSearch_NeverReachesThisMachine: the search client refuses an
// address on this machine, and a redirect to the cloud machine settings.
// The positive control runs the same search with a plain client and gets the
// results, so the refusal is the check and not a broken server.
func TestWebSearch_NeverReachesThisMachine(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, searchPageForTest)
	}))
	defer srv.Close()

	useWebSearchForTest(t, srv.URL+"/html/", nil)
	if _, err := WebSearch(context.Background(), "podinfo", 5); err == nil {
		t.Error("the web search reached a server on this machine")
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the server on this machine got %d requests; want 0", n)
	}

	c := newWebSearchClient()
	if c.CheckRedirect == nil {
		t.Fatal("the web search client checks no redirect")
	}
	req, _ := http.NewRequest(http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil)
	if c.CheckRedirect(req, nil) == nil {
		t.Error("the web search client follows a redirect to the cloud machine settings")
	}

	// Positive control.
	newWebSearchClient = func() *http.Client { return &http.Client{} }
	out, err := WebSearch(context.Background(), "podinfo", 5)
	if err != nil || !strings.Contains(out, "Example title") {
		t.Fatalf("positive control: got %q, %v", out, err)
	}
}

// countingBody is a response body of size bytes that counts what is read.
type countingBody struct {
	left int
	read *atomic.Int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, io.EOF
	}
	n := len(p)
	if n > b.left {
		n = b.left
	}
	for i := range p[:n] {
		p[i] = 'x'
	}
	b.left -= n
	b.read.Add(int64(n))
	return n, nil
}

func (b *countingBody) Close() error { return nil }

type bigAnswerTransport struct {
	size int
	read *atomic.Int64
}

func (t bigAnswerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/html"}},
		Body:       &countingBody{left: t.size, read: t.read},
		Request:    req,
	}, nil
}

// TestWebSearch_ReadsAtMostOneMegabyte: an answer far bigger than a results
// page is read only up to the limit.
func TestWebSearch_ReadsAtMostOneMegabyte(t *testing.T) {
	var read atomic.Int64
	const answer = 16 << 20
	useWebSearchForTest(t, "https://search.example.invalid/html/", func() *http.Client {
		return &http.Client{Transport: bigAnswerTransport{size: answer, read: &read}}
	})
	if _, err := WebSearch(context.Background(), "podinfo", 5); err != nil {
		t.Fatalf("WebSearch: %v", err)
	}
	if n := read.Load(); n == 0 || n > maxWebSearchBytes {
		t.Fatalf("read %d bytes of a %d byte answer; want at most %d", n, answer, maxWebSearchBytes)
	}
	if maxWebSearchBytes != 1<<20 {
		t.Fatalf("maxWebSearchBytes = %d, want 1 MB", maxWebSearchBytes)
	}
}
