package main

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAnnounceDemoReady_ExactText(t *testing.T) {
	var b bytes.Buffer
	announceDemoReady(&b, true)
	got := b.String()
	for _, want := range []string{
		"Sharko demo is ready. Open the port you published, usually http://localhost:8080",
		"Log in as admin / admin, or qa / sharko for a read-only user.",
		"All data is fake.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("demo message missing %q; got:\n%s", want, got)
		}
	}
}

func TestAnnounceDemoReady_SilentWithoutDemo(t *testing.T) {
	var b bytes.Buffer
	announceDemoReady(&b, false)
	if b.Len() != 0 {
		t.Fatalf("non-demo mode must print nothing, got %q", b.String())
	}
}

func TestListenAnnounceServe_PrintsOnlyInDemo(t *testing.T) {
	for _, demo := range []bool{true, false} {
		var b bytes.Buffer
		srv := &http.Server{Addr: "127.0.0.1:0", Handler: http.NewServeMux()}
		done := make(chan error, 1)
		go func() { done <- listenAnnounceServe(srv, demo, &b) }()
		time.Sleep(200 * time.Millisecond)
		_ = srv.Close()
		if err := <-done; err != http.ErrServerClosed {
			t.Fatalf("demo=%v: unexpected error %v", demo, err)
		}
		if demo && !strings.Contains(b.String(), "Sharko demo is ready") {
			t.Errorf("demo=true: message not printed")
		}
		if !demo && b.Len() != 0 {
			t.Errorf("demo=false: printed %q", b.String())
		}
	}
}
