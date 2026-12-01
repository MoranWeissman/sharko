package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/providers"
)

// SERVER-1 (LO-73): a sentence that sends a person to "the server log for this
// request id" is only true when (a) the answer carries the id and (b) the log
// line that holds the detail carries the same id. These tests pin both halves.

const testRequestID = "req-server1-0123456789ab"

func recorderWithID() *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	w.Header().Set("X-Request-ID", testRequestID)
	return w
}

func bodyRequestID(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("not JSON: %v (%q)", err, w.Body.String())
	}
	id, _ := m["request_id"].(string)
	return id
}

// logLinesWith returns the captured log lines that contain every needle.
func logLinesWith(buf *bytes.Buffer, needles ...string) []string {
	var out []string
	for _, line := range strings.Split(buf.String(), "\n") {
		ok := line != ""
		for _, n := range needles {
			if !strings.Contains(line, n) {
				ok = false
			}
		}
		if ok {
			out = append(out, line)
		}
	}
	return out
}

func TestWriteServerError_LogLineCarriesTheRequestID_SERVER1(t *testing.T) {
	buf, restore := captureLogs(t)
	defer restore()
	h := requestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeServerError(w, http.StatusBadGateway, "review_op", errors.New("boom"))
	}))
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("X-Request-ID", testRequestID)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if got := bodyRequestID(t, w); got != testRequestID {
		t.Fatalf("answer request_id = %q, want %q", got, testRequestID)
	}
	if lines := logLinesWith(buf, `"server error"`, `"op":"review_op"`, `"request_id":"`+testRequestID+`"`); len(lines) != 1 {
		t.Fatalf("want exactly one 'server error' log line carrying the request_id, got %d in:\n%s", len(lines), buf.String())
	}
}

func TestEvery5xxAnswerCarriesTheRequestID_SERVER1(t *testing.T) {
	cases := map[string]func(w http.ResponseWriter){
		"writeError 500":       func(w http.ResponseWriter) { writeError(w, 500, "x") },
		"writeServerError 502": func(w http.ResponseWriter) { writeServerError(w, 502, "op", errors.New("e")) },
		"writeCodedError 502":  func(w http.ResponseWriter) { writeCodedError(w, 502, CodeChartRepoUnreadable, "x", nil) },
		"writeStructuredError": func(w http.ResponseWriter) { writeStructuredError(w, 503, "c", "m") },
		"missing provider 503": func(w http.ResponseWriter) { writeMissingProviderError(w) },
		"writeUnavailable 503": func(w http.ResponseWriter) { writeUnavailable(w, map[string]string{"error": "x"}) },
		"failed un-adopt 502": func(w http.ResponseWriter) {
			writeUnadoptFailed(w, &orchestrator.UnadoptClusterResult{Name: "c", Status: "failed", Error: "git down"})
		},
	}
	for name, fn := range cases {
		w := recorderWithID()
		fn(w)
		if w.Code < 500 {
			t.Errorf("%s: status %d is not a 5xx", name, w.Code)
		}
		if got := bodyRequestID(t, w); got != testRequestID {
			t.Errorf("%s: request_id = %q, want %q (body %s)", name, got, testRequestID, w.Body.String())
		}
	}
	// A 4xx never carries one: the log has nothing the person needs.
	w := recorderWithID()
	writeCodedError(w, 409, CodeRepoLayout, "x", nil)
	if got := bodyRequestID(t, w); got != "" {
		t.Errorf("409 answer carries request_id %q, want none", got)
	}
}

// No handler may answer a 5xx with a bare writeJSON: that is how eleven answers
// ended up without the id. Every 5xx goes through writeError, writeServerError,
// writeCodedError, writeStructuredError or writeUnavailable.
func TestNo5xxIsWrittenWithABareWriteJSON_SERVER1(t *testing.T) {
	named := map[string]int{
		"StatusInternalServerError": 500, "StatusNotImplemented": 501, "StatusBadGateway": 502,
		"StatusServiceUnavailable": 503, "StatusGatewayTimeout": 504,
	}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files read: %v", err)
	}
	fset := token.NewFileSet()
	scanned, calls := 0, 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		scanned++
		ast.Inspect(file, func(n ast.Node) bool {
			// writeUnavailable is the one place that adds the id and then writes.
			if fd, ok := n.(*ast.FuncDecl); ok && fd.Name.Name == "writeUnavailable" {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != "writeJSON" {
				return true
			}
			calls++
			code := 0
			switch a := call.Args[1].(type) {
			case *ast.SelectorExpr:
				code = named[a.Sel.Name]
			case *ast.BasicLit:
				code, _ = strconv.Atoi(a.Value)
			}
			if code >= 500 {
				t.Errorf("%s: writeJSON answers a %d without the request id; use writeError, writeServerError, writeCodedError, writeStructuredError or writeUnavailable", fset.Position(call.Pos()), code)
			}
			return true
		})
	}
	if scanned < 50 || calls < 50 {
		t.Fatalf("the scan saw %d files and %d writeJSON calls; it is not looking at the handlers", scanned, calls)
	}
}

func TestFailedClusterTest_AnswerAndLogCarryTheSameRequestID_SERVER1(t *testing.T) {
	buf, restore := captureLogs(t)
	defer restore()
	srv := newIsolatedTestServer(t)
	installFakeCredProvider(t, srv, func(string) (*providers.Kubeconfig, error) {
		return nil, errors.New("something unrecognised")
	})
	router := NewRouter(srv, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/some-cluster/test", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", testRequestID)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", w.Code, w.Body.String())
	}
	if got := bodyRequestID(t, w); got != testRequestID {
		t.Fatalf("failed test body request_id = %q, want %q (%s)", got, testRequestID, w.Body.String())
	}
	if lines := logLinesWith(buf, `[cluster-test] failed`, `"request_id":"`+testRequestID+`"`); len(lines) == 0 {
		t.Fatalf("the failure log line has no request_id:\n%s", buf.String())
	}
}

func TestArgoCDProviderUnavailable_LogLineCarriesTheRequestID_SERVER1(t *testing.T) {
	buf, restore := captureLogs(t)
	defer restore()
	srv := newIsolatedTestServer(t)
	installFakeCredProvider(t, srv, func(string) (*providers.Kubeconfig, error) {
		return nil, &providers.ArgoCDProviderError{Code: providers.ArgoCDProviderCodeIAMRequired, ClusterName: "c"}
	})
	router := NewRouter(srv, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/c/test", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", testRequestID)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", w.Code)
	}
	if got := bodyRequestID(t, w); got != testRequestID {
		t.Fatalf("503 body request_id = %q, want %q", got, testRequestID)
	}
	if lines := logLinesWith(buf, `argocd provider unavailable shape`, `"step":"fetch-credentials"`, `"request_id":"`+testRequestID+`"`); len(lines) == 0 {
		t.Fatalf("no log line with step and request_id:\n%s", buf.String())
	}
}

func TestFailedConnectionTest_BodyCarriesTheRequestID_SERVER1(t *testing.T) {
	w := recorderWithID()
	body := connectionErrorFieldsFor(w, connectionKindGit, errors.New("boom"))
	if body["request_id"] != testRequestID {
		t.Errorf("failed connection test body request_id = %v, want %q", body["request_id"], testRequestID)
	}
	ok := connectionErrorFieldsFor(w, connectionKindGit, nil)
	if _, has := ok["request_id"]; has {
		t.Errorf("a passing test carries a request_id: %v", ok)
	}
}

var _ = slog.Default
