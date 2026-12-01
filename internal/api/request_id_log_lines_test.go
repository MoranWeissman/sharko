package api

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/providers"
)

// SERVER-1, the log half. A 5xx answer hands the person a request_id, and
// several of those answers say "the server log for this request id says which
// step failed". That is only true when the log line that names the step
// carries the same id. The body half is pinned in request_id_everywhere_test.go;
// this file pins the log half for every handler in the package.
//
// The rule the scan holds: in any function that answers a 5xx (directly, or by
// calling a helper here that does), and in any function that has the request
// in hand (a *http.Request parameter), every log line carries the request_id.
// A log line carries it when it goes through logging.LoggerFromContext, or
// when it names the request_id itself ("request_id", logging.Attr,
// logging.RequestIDField). A plain slog.Warn / slog.Error there does not, and
// the test names it.

// fiveXXStatusNames are the http.Status constants of 500 and up a handler uses.
var fiveXXStatusNames = map[string]bool{
	"StatusInternalServerError": true, "StatusNotImplemented": true, "StatusBadGateway": true,
	"StatusServiceUnavailable": true, "StatusGatewayTimeout": true,
}

// statusIs5xxOrUnknown says whether the status argument of an answer call can
// be a 5xx. A status held in a variable can be anything, so it counts.
func statusIs5xxOrUnknown(e ast.Expr) bool {
	switch a := e.(type) {
	case *ast.SelectorExpr:
		if strings.HasPrefix(a.Sel.Name, "Status") {
			if x, ok := a.X.(*ast.Ident); ok && x.Name == "http" {
				return fiveXXStatusNames[a.Sel.Name]
			}
		}
		return true
	case *ast.BasicLit:
		code, err := strconv.Atoi(a.Value)
		return err != nil || code >= 500
	}
	return true
}

// answers5xxDirectly reports whether call writes an answer that can be a 5xx.
func answers5xxDirectly(call *ast.CallExpr) bool {
	id, ok := call.Fun.(*ast.Ident)
	if !ok {
		return false
	}
	switch id.Name {
	case "writeError", "writeErrorWithCause", "writeCodedError", "writeStructuredError", "writeServerError":
		return len(call.Args) >= 2 && statusIs5xxOrUnknown(call.Args[1])
	case "writeUnavailable", "writeMissingProviderError":
		return true
	}
	return false
}

// inPackageCallee is the name a call resolves to inside this package: f(...) or
// s.f(...). Calls into other packages are left out.
func inPackageCallee(call *ast.CallExpr) string {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		if x, ok := f.X.(*ast.Ident); ok && (x.Name == "s" || x.Name == "srv" || x.Name == "server") {
			return f.Sel.Name
		}
	}
	return ""
}

var slogLevelNames = map[string]bool{
	"Debug": true, "Info": true, "Warn": true, "Error": true,
	"DebugContext": true, "InfoContext": true, "WarnContext": true, "ErrorContext": true,
	"Log": true, "LogAttrs": true,
}

// isLoggerFromContextCall reports whether e is logging.LoggerFromContext(...),
// with any .With(...) chained after it.
func isLoggerFromContextCall(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if x, ok := sel.X.(*ast.Ident); ok && x.Name == "logging" && sel.Sel.Name == "LoggerFromContext" {
		return true
	}
	if sel.Sel.Name == "With" {
		return isLoggerFromContextCall(sel.X)
	}
	return false
}

// namesTheRequestID reports whether one of the log call's arguments is the
// request_id key, logging.Attr(...) or logging.RequestIDField().
func namesTheRequestID(call *ast.CallExpr) bool {
	for _, a := range call.Args {
		switch v := a.(type) {
		case *ast.BasicLit:
			if v.Value == `"request_id"` {
				return true
			}
		case *ast.CallExpr:
			if sel, ok := v.Fun.(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "logging" && (sel.Sel.Name == "Attr" || sel.Sel.Name == "RequestIDField") {
					return true
				}
			}
		}
	}
	return false
}

type plainLogLine struct {
	pos string
	fn  string
	msg string
	why string
}

// hasRequestParam reports whether fd takes the request (*http.Request).
func hasRequestParam(fd *ast.FuncDecl) bool {
	for _, p := range fd.Type.Params.List {
		if star, ok := p.Type.(*ast.StarExpr); ok {
			if sel, ok := star.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "Request" {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "http" {
					return true
				}
			}
		}
	}
	return false
}

// findPlainLogLinesOnRequestPaths parses every shipping file in this package
// and returns the log lines with no request_id in functions that answer a 5xx
// or have the request in hand, plus how many functions it looked at and how
// many of them answer a 5xx.
func findPlainLogLinesOnRequestPaths(t *testing.T) (found []plainLogLine, funcs, fiveXX int) {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files read: %v", err)
	}
	fset := token.NewFileSet()
	decls := map[string][]*ast.FuncDecl{}
	var all []*ast.FuncDecl
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, d := range file.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				decls[fd.Name.Name] = append(decls[fd.Name.Name], fd)
				all = append(all, fd)
			}
		}
	}

	// Which functions answer a 5xx: directly, then anything that calls one,
	// until nothing changes.
	answers := map[*ast.FuncDecl]bool{}
	for _, fd := range all {
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && answers5xxDirectly(call) {
				answers[fd] = true
				return false
			}
			return true
		})
	}
	for changed := true; changed; {
		changed = false
		for _, fd := range all {
			if answers[fd] {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				for _, callee := range decls[inPackageCallee(call)] {
					if answers[callee] && callee != fd {
						answers[fd] = true
						changed = true
						return false
					}
				}
				return true
			})
		}
	}

	for _, fd := range all {
		funcs++
		why := ""
		switch {
		case answers[fd]:
			fiveXX++
			why = "this function answers a 5xx that hands the person a request_id"
		case hasRequestParam(fd):
			why = "this function has the request in hand"
		default:
			continue
		}
		// Names in this function that hold a logger from LoggerFromContext.
		ctxLoggers := map[string]bool{}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != len(as.Rhs) {
				return true
			}
			for i, rhs := range as.Rhs {
				if id, ok := as.Lhs[i].(*ast.Ident); ok && isLoggerFromContextCall(rhs) {
					ctxLoggers[id.Name] = true
				}
			}
			return true
		})
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !slogLevelNames[sel.Sel.Name] {
				return true
			}
			carries := false
			switch x := sel.X.(type) {
			case *ast.Ident:
				switch {
				case x.Name == "slog":
					carries = namesTheRequestID(call)
				case ctxLoggers[x.Name]:
					carries = true
				default:
					// Not a logger at all (e.g. err.Error()) unless it is a
					// slog level call on something we cannot place.
					if sel.Sel.Name == "Error" && len(call.Args) == 0 {
						return true
					}
					carries = namesTheRequestID(call)
				}
			default:
				if isLoggerFromContextCall(sel.X) {
					carries = true
				} else {
					if sel.Sel.Name == "Error" && len(call.Args) == 0 {
						return true
					}
					carries = namesTheRequestID(call)
				}
			}
			if carries {
				return true
			}
			msg := ""
			if len(call.Args) > 0 {
				if lit, ok := call.Args[0].(*ast.BasicLit); ok {
					msg, _ = strconv.Unquote(lit.Value)
				}
			}
			found = append(found, plainLogLine{pos: fset.Position(call.Pos()).String(), fn: fd.Name.Name, msg: msg, why: why})
			return true
		})
	}
	sort.Slice(found, func(i, j int) bool { return found[i].pos < found[j].pos })
	return found, funcs, fiveXX
}

func TestEveryLogLineOnARequestPathCarriesTheRequestID_SERVER1(t *testing.T) {
	found, funcs, fiveXX := findPlainLogLinesOnRequestPaths(t)
	// Refuse to pass on a scan that is not looking at the handlers.
	if funcs < 500 || fiveXX < 100 {
		t.Fatalf("the scan saw %d functions, %d of them answer a 5xx; it is not looking at the handlers", funcs, fiveXX)
	}
	for _, l := range found {
		t.Errorf("%s (%s): log line %q has no request_id, but %s; log through logging.LoggerFromContext(r.Context())", l.pos, l.fn, l.msg, l.why)
	}
}

// The scan above reads the code; this one runs it. The cluster secrets answer
// is a 502 with a request_id, and it says nothing about which step failed: the
// log line does, and it has to carry the same id.
func TestTheClusterSecretsStepLogLineCarriesTheRequestID_SERVER1(t *testing.T) {
	buf, restore := captureLogs(t)
	defer restore()
	srv := newIsolatedTestServer(t)
	installFakeCredProvider(t, srv, func(string) (*providers.Kubeconfig, error) {
		return nil, credsafe.Mark(errors.New("AccessDenied: role/x step=assume-role"))
	})
	router := NewRouter(srv, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/clusters/some-cluster/secrets", nil)
	req.Header.Set("X-Request-ID", testRequestID)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body %s", w.Code, w.Body.String())
	}
	if got := bodyRequestID(t, w); got != testRequestID {
		t.Fatalf("the 502 body hands out request_id %q, want %q", got, testRequestID)
	}
	if len(logLinesWith(buf, `fetch-credentials`)) == 0 {
		t.Fatalf("no log line names the failed step; log:\n%s", buf.String())
	}
	if len(logLinesWith(buf, `fetch-credentials`, `"request_id":"`+testRequestID+`"`)) == 0 {
		t.Errorf("the log line that names the failed step has no request_id %s; log:\n%s", testRequestID, buf.String())
	}
}
