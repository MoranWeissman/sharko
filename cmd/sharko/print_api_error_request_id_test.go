package main

import (
	"strings"
	"testing"
)

// LO-73: the id the server's sentence points at is printed.
func TestPrintAPIErrorShowsTheRequestID(t *testing.T) {
	err := printAPIError([]byte(`{"error":"Internal Server Error","request_id":"req-abc123"}`), 500)
	if err == nil || !strings.Contains(err.Error(), "request id: req-abc123") {
		t.Fatalf("error = %v, want it to show the request id", err)
	}
	err = printAPIError([]byte(`{"error":"bad input"}`), 400)
	if strings.Contains(err.Error(), "request id") {
		t.Errorf("no id was sent, none should print: %v", err)
	}
}
