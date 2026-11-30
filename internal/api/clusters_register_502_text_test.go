package api

// PRE-SV-2: the 502 answers in clusters_write.go (register, remove, refresh)
// wrote err.Error(). When a Git or ArgoCD error WRAPS an error that came out
// of a credentials backend, the outer words come through with it. Every such
// answer now says one of Sharko's own sentences: writeStepFailure with a
// sentence picked by the error's type (orchestratorFailureSentence,
// credsafeOr, gitReadFailedSentence), the error itself going to the log
// (LO raw API answers). A scan, because the register handler cannot be
// driven to this exit without a live Git host.

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/MoranWeissman/sharko/internal/credsafe"
)

// answerWriters502 says, for each answer writer, where its status and its
// text (what a person reads) are.
var answerWriters502 = map[string]struct{ status, text int }{
	"writeError":          {status: 1, text: 2},
	"writeErrorWithCause": {status: 1, text: 2},
	"writeCodedError":     {status: 1, text: 3},
	"writeStepFailure":    {status: 2, text: 4},
}

func TestNo502InClustersWriteRepeatsErrError_PRESV2(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "clusters_write.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen502 := 0
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		fn, ok := call.Fun.(*ast.Ident)
		if !ok {
			return true
		}
		at, ok := answerWriters502[fn.Name]
		if !ok || len(call.Args) <= at.text {
			return true
		}
		sel, ok := call.Args[at.status].(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "StatusBadGateway" {
			return true
		}
		seen502++
		ast.Inspect(call.Args[at.text], func(m ast.Node) bool {
			if c, ok := m.(*ast.CallExpr); ok {
				if s, ok := c.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "Error" && len(c.Args) == 0 {
					t.Errorf("%s: a 502 answer repeats %s.Error(); say which step failed in Sharko's words", fset.Position(c.Pos()), errExprName502(s.X))
				}
				if s, ok := c.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "Sentence" && errExprName502(s.X) == "credsafe" {
					t.Errorf("%s: a 502 answer uses credsafe.Sentence alone, which hands any other error's words back; use credsafeOr", fset.Position(c.Pos()))
				}
			}
			return true
		})
		return true
	})
	// Eight today: register, remove, the two ArgoCD lists, the layout
	// refusal, the secret-path read and pull request, and refresh.
	if seen502 < 8 {
		t.Errorf("found only %d 502 answers in clusters_write.go; the scan is not looking at the right thing", seen502)
	}
}

func errExprName502(e ast.Expr) string {
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return "an error"
}

// What credsafe.Sentence does with the case that matters: a wrapper around a
// credentials error. The outer words are dropped.
func TestCredsafeSentenceDropsOuterWords_PRESV2(t *testing.T) {
	wrapped := fmt.Errorf("zz9-outer-words: %w", credsafe.Mark(errors.New("zz9-backend-words")))
	if got := credsafe.Sentence(wrapped); strings.Contains(got, "zz9") || got != credsafe.Message {
		t.Errorf("Sentence = %q, want the fixed sentence", got)
	}
}

// PRE-SV-3 and PRE-SV-4: a body Sharko cannot read is a 400 with the shared
// friendly sentence. Before, init quietly started a bootstrap, the cluster
// test ran with default options and the add-on removal ran without reading
// its options. An empty init body still means "use the defaults".
func TestUnreadableBodies_Answer400_PRESV3_PRESV4(t *testing.T) {
	const wantBad = `{"error":"request body is not valid JSON"}`
	type tc struct {
		name, method, path, body string
	}
	cases := []tc{
		{"init", http.MethodPost, "/api/v1/init", `{"bootstrap_argocd": "yes please"`},
		{"test cluster", http.MethodPost, "/api/v1/clusters/spoke-1/test", `{"deep": tru`},
		{"remove addon", http.MethodDelete, "/api/v1/addons/podinfo", `{"yes": tru`},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			srv, git := newUpgradeWalkServer(t)
			srv.templateFS = fstest.MapFS{"x": &fstest.MapFile{Data: []byte("x")}}
			r := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			NewRouter(srv, nil).ServeHTTP(w, withRole(r, "admin"))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want 400: %s", w.Code, w.Body.String())
			}
			if strings.TrimSpace(w.Body.String()) != wantBad {
				t.Errorf("answer does not use the shared body sentence: %s", w.Body.String())
			}
			if len(git.prs) != 0 {
				t.Errorf("a pull request was opened for a body nobody could read: %v", git.prs)
			}
			if c.name == "test cluster" {
				if e := findEntry(srv, "clusters_created"); e != nil {
					t.Errorf("the refused test was logged as clusters_created: %+v", *e)
				}
			}
		})
	}
}
