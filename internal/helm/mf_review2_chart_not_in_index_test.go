package helm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// MF review 2, item B. A chart that the repository's index.yaml does not list
// is ErrChartNotInIndex, so callers pick their answer by the error's type and
// never by its words. An index.yaml that is not valid can quote the same
// words (a duplicate key), and that error must not be ErrChartNotInIndex.

func mfr2IndexServer(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// mfr2IndexQuotingTheWords is an index.yaml that is not valid (a duplicate
// key) and whose YAML error quotes the words "not found in repo".
const mfr2IndexQuotingTheWords = "apiVersion: v1\nentries:\n  not found in repo: []\n  not found in repo: []\n"

func TestListVersions_ChartNotInIndex_IsTyped(t *testing.T) {
	addr := mfr2IndexServer(t, "apiVersion: v1\nentries:\n  other: []\n")
	_, err := NewFetcherWithClient(&http.Client{}).ListVersions(context.Background(), addr, "demo")
	if !errors.Is(err, ErrChartNotInIndex) {
		t.Fatalf("a chart the index does not list is not ErrChartNotInIndex: %v", err)
	}
	// The text stays the one it always was, so logs read the same.
	if got, want := err.Error(), `chart "demo" not found in repo`; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
}

func TestListVersions_IndexNotValid_IsNotChartNotInIndex(t *testing.T) {
	addr := mfr2IndexServer(t, mfr2IndexQuotingTheWords)
	_, err := NewFetcherWithClient(&http.Client{}).ListVersions(context.Background(), addr, "demo")
	if err == nil {
		t.Fatal("an index.yaml with a duplicate key was read")
	}
	if !strings.Contains(err.Error(), "not found in repo") {
		t.Fatalf("the YAML error does not quote the words, so this test proves nothing: %v", err)
	}
	if errors.Is(err, ErrChartNotInIndex) {
		t.Errorf("an index.yaml that is not valid is ErrChartNotInIndex: %v", err)
	}
	var parse *IndexParseError
	if !errors.As(err, &parse) {
		t.Errorf("an index.yaml that is not valid is not an IndexParseError: %T %v", err, err)
	}
}
