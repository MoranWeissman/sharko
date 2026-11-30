package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/api"
)

// LO-36: `pr list` and `pr status` must call a take over a take over. The
// first fix read a "follow_up" field the API never sends, so it never fired.
// These tests answer with the real API structs (api.PRItem), so a field the
// server does not send can not make them pass.

func takeoverPRItem() api.PRItem {
	return api.PRItem{
		PRID:       41,
		PRUrl:      "https://git.example.test/org/repo/pull/41",
		PRBranch:   "sharko/takeover-prod-eu",
		PRTitle:    "Take over cluster prod-eu",
		PRBase:     "main",
		Cluster:    "prod-eu",
		Operation:  "adopt-cluster",
		User:       "admin",
		Source:     "ui",
		CreatedAt:  "2026-11-30T10:00:00Z",
		LastStatus: "open",
		Status:     "open",
		Takeover:   true,
	}
}

func TestPRList_TakeoverFromTheRealAPIShape_LO36(t *testing.T) {
	takeover := takeoverPRItem()
	adopt := takeoverPRItem()
	adopt.PRID = 42
	adopt.Cluster = "prod-us"
	adopt.Takeover = false
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/prs" {
			t.Fatalf("unexpected request: %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(api.PRListResponse{PRs: []api.PRItem{takeover, adopt}})
	})
	resetFlags(prListCmd)
	out, err := captureStdoutT(t, func() error { return prListCmd.RunE(prListCmd, nil) })
	if err != nil {
		t.Fatalf("pr list: %v", err)
	}
	var takeoverLine, adoptLine string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "#41") {
			takeoverLine = line
		}
		if strings.Contains(line, "#42") {
			adoptLine = line
		}
	}
	if !strings.Contains(takeoverLine, "takeover-cluster") || strings.Contains(takeoverLine, "adopt-cluster") {
		t.Errorf("take over row must say takeover-cluster and not adopt-cluster, got %q", takeoverLine)
	}
	if !strings.Contains(adoptLine, "adopt-cluster") {
		t.Errorf("adopt row must still say adopt-cluster, got %q", adoptLine)
	}
}

func TestPRStatus_TakeoverFromTheRealAPIShape_LO36(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/prs/41" {
			t.Fatalf("unexpected request: %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(takeoverPRItem())
	})
	out, err := captureStdoutT(t, func() error { return prStatusCmd.RunE(prStatusCmd, []string{"41"}) })
	if err != nil {
		t.Fatalf("pr status: %v", err)
	}
	if !strings.Contains(out, "  Operation: takeover-cluster\n") {
		t.Errorf("pr status must say Operation: takeover-cluster, got:\n%s", out)
	}
	if strings.Contains(out, "adopt-cluster") {
		t.Errorf("pr status must not call a take over adopt-cluster, got:\n%s", out)
	}
}
