package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/helm"
)

// MF review 2, item B. "This chart is not in the repository" is picked by
// helm.ErrChartNotInIndex, never by the words "not found in repo". An
// index.yaml that is not valid can quote those words (a duplicate key). Matched
// by words, /catalog/validate said the chart was not in the repository, and
// the upgrade and add checks said the version was not there, when the truth
// is that the repository's index.yaml could not be read.

const mfr2IndexQuotingTheWords = "apiVersion: v1\nentries:\n  not found in repo: []\n  not found in repo: []\n"

func mfr2ChartIndexServer(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestClassifyValidateError_ChartNotInIndex_ByTypeNotWords(t *testing.T) {
	const repo = "https://example.test"

	notListed := realChartIndexError(t, http.StatusOK, "apiVersion: v1\nentries:\n  other: []\n")
	out := classifyValidateError(notListed, repo, "demo")
	if out.ErrorCode != validateErrChartNotFound {
		t.Errorf("a chart the index does not list: code = %q, want %q", out.ErrorCode, validateErrChartNotFound)
	}
	if want := "chart demo is not present in this repository's index.yaml"; out.Message != want {
		t.Errorf("message:\n got %q\nwant %q", out.Message, want)
	}

	quoting := realChartIndexError(t, http.StatusOK, mfr2IndexQuotingTheWords)
	if !strings.Contains(quoting.Error(), "not found in repo") {
		t.Fatalf("the YAML error does not quote the words, so this test proves nothing: %v", quoting)
	}
	out = classifyValidateError(quoting, repo, "demo")
	if out.ErrorCode != validateErrIndexParseError {
		t.Errorf("an index.yaml that is not valid but quotes the words: code = %q, want %q", out.ErrorCode, validateErrIndexParseError)
	}
	if want := "index.yaml at https://example.test is malformed"; out.Message != want {
		t.Errorf("message:\n got %q\nwant %q", out.Message, want)
	}
	if strings.Contains(out.Message, "not present") {
		t.Errorf("an index.yaml that could not be read was answered as a chart that is not there: %q", out.Message)
	}
}

func TestChartVersionExists_ChartNotInIndex_ByTypeNotWords(t *testing.T) {
	ctx := context.Background()
	f := helm.NewFetcherWithClient(&http.Client{})

	addr := mfr2ChartIndexServer(t, "apiVersion: v1\nentries:\n  other: []\n")
	resolved, found, checkable, err := chartVersionExistsWith(ctx, f, addr, "demo", "1.0.0")
	if err != nil || found || !checkable || resolved != "" {
		t.Errorf("a chart the index does not list: got (%q, found=%v, checkable=%v, %v), want (\"\", false, true, nil)", resolved, found, checkable, err)
	}

	addr = mfr2ChartIndexServer(t, mfr2IndexQuotingTheWords)
	_, found, checkable, err = chartVersionExistsWith(ctx, helm.NewFetcherWithClient(&http.Client{}), addr, "demo", "1.0.0")
	if err == nil {
		t.Fatalf("an index.yaml that is not valid was answered as \"the version is not there\" (found=%v, checkable=%v)", found, checkable)
	}
	if !strings.Contains(err.Error(), "not found in repo") {
		t.Fatalf("the YAML error does not quote the words, so this test proves nothing: %v", err)
	}
	var parse *helm.IndexParseError
	if !errors.As(err, &parse) {
		t.Errorf("the error is not the index parse error: %T %v", err, err)
	}
	if found {
		t.Error("found = true for an index that could not be read")
	}
}
