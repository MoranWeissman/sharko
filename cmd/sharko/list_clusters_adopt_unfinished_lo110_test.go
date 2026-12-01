package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// LO-110: an adopt cut off after its pull request merged leaves the cluster in
// the list while its ArgoCD connection is not Sharko's yet. list-clusters now
// says so, and the command that finishes it.

const lo110HalfLine = "The adopt of half did not finish. To finish it, run: sharko adopt half"

func TestAdoptUnfinishedLine_Words_LO110(t *testing.T) {
	if got := adoptUnfinishedLine("half"); got != lo110HalfLine {
		t.Errorf("got %q, want %q", got, lo110HalfLine)
	}
}

func TestListClusters_SaysAnAdoptDidNotFinish_LO110(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/clusters" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"clusters": []map[string]any{
			{"name": "half", "connection_status": "Successful", "adopt_unfinished": true},
			{"name": "done", "connection_status": "Successful"},
		}})
	})
	out, err := captureStdoutT(t, func() error { return listClustersCmd.RunE(listClustersCmd, nil) })
	if err != nil {
		t.Fatalf("unexpected error: %v\n%s", err, out)
	}
	if !strings.Contains(out, "\n\n"+lo110HalfLine+"\n") {
		t.Errorf("output lacks %q after a blank line:\n%s", lo110HalfLine, out)
	}
	if strings.Contains(out, "The adopt of done") {
		t.Errorf("a finished adopt got the line:\n%s", out)
	}
}

func TestListClusters_NoUnfinishedAdopt_NoExtraLines_LO110(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"clusters": []map[string]any{
			{"name": "done", "connection_status": "Successful"},
		}})
	})
	out, err := captureStdoutT(t, func() error { return listClustersCmd.RunE(listClustersCmd, nil) })
	if err != nil {
		t.Fatalf("unexpected error: %v\n%s", err, out)
	}
	if strings.Contains(out, "did not finish") || strings.Count(out, "\n") != 2 {
		t.Errorf("want only the header and one row:\n%s", out)
	}
}
