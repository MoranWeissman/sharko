package main

import (
	"net/http"
	"strings"
	"testing"
)

// SERVER-4: the list API sends both last_status (what Git said) and status
// (what the list shows, "finishing" while Sharko still owes the work after a
// merge). The CLI used to print only last_status, so a "finishing" row said
// "merged" while the help promised "finishing".
func TestPRList_PrintsFinishingNotMerged_SERVER4(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"prs":[{"pr_id":7,"pr_title":"register cluster c1","cluster":"c1","operation":"register-cluster","user":"dana","last_status":"merged","status":"finishing"}]}`))
	})
	resetFlags(prListCmd)
	out, err := captureStdoutT(t, func() error { return prListCmd.RunE(prListCmd, nil) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(strings.Fields(out), " "), "#7 finishing c1") {
		t.Errorf("the finishing row must print the status finishing, got:\n%s", out)
	}
	if strings.Contains(out, "merged") {
		t.Errorf("a finishing row must not print merged:\n%s", out)
	}
}

func TestPRStatusAndRefresh_PrintFinishing_SERVER4(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pr_id":7,"pr_title":"t","last_status":"merged","status":"finishing"}`))
	})
	out, err := captureStdoutT(t, func() error { return prStatusCmd.RunE(prStatusCmd, []string{"7"}) })
	if err != nil || !strings.Contains(out, "  Status:    finishing\n") {
		t.Errorf("pr status must say finishing, err=%v out:\n%s", err, out)
	}
	out, err = captureStdoutT(t, func() error { return prRefreshCmd.RunE(prRefreshCmd, []string{"7"}) })
	if err != nil || !strings.Contains(out, "  Status: finishing\n") {
		t.Errorf("pr refresh must say finishing, err=%v out:\n%s", err, out)
	}
}

func TestPRShownStatus_FallsBackToLastStatus_SERVER4(t *testing.T) {
	if got := prShownStatus("", "merged"); got != "merged" {
		t.Errorf("an old server sends no status: want merged, got %q", got)
	}
	if got := prShownStatus("finishing", "merged"); got != "finishing" {
		t.Errorf("got %q", got)
	}
}

func TestPRWait_SaysFinishingAndStillExitsOnLastStatus_SERVER4(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pr_id":7,"last_status":"merged","status":"finishing"}`))
	})
	resetFlags(prWaitCmd)
	out, err := captureStdoutT(t, func() error { return prWaitCmd.RunE(prWaitCmd, []string{"7"}) })
	if err != nil {
		t.Fatalf("a merged pull request still exits 0, got %v", err)
	}
	want := "PR merged. Sharko is still doing the work after it (status: finishing).\n"
	if !strings.Contains(out, want) {
		t.Errorf("want the line %q in:\n%s", want, out)
	}
}

func TestPRWait_SaysWhenSharkoGaveUp_SERVER5(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pr_id":7,"last_status":"merged","status":"merged","finish_gave_up":true}`))
	})
	resetFlags(prWaitCmd)
	out, err := captureStdoutT(t, func() error { return prWaitCmd.RunE(prWaitCmd, []string{"7"}) })
	if err != nil {
		t.Fatal(err)
	}
	want := "PR merged. Sharko did not finish the work after it: but the work Sharko does after it kept failing, so Sharko stopped trying. Finish it by hand: look at the cluster and its ArgoCD connection.\n"
	if !strings.Contains(out, want) {
		t.Errorf("want the line %q in:\n%s", want, out)
	}
}
