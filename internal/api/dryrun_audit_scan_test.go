package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
)

// SERVER-8: every handler that answers a preview (`if <something>.DryRun {`
// ... return) must stamp its audit line first, with a name of its own and
// "no change". Without it the audit middleware names the line after the
// route, and a preview reads as a real change.
func TestEveryDryRunAnswerStampsItsAuditLine_SERVER8(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	stampers := map[string]bool{"enrichDryRun": true, "enrichClusterDryRun": true}
	fset := token.NewFileSet()
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			ifs, ok := n.(*ast.IfStmt)
			if !ok {
				return true
			}
			sel, ok := ifs.Cond.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "DryRun" {
				return true
			}
			// Only blocks that answer the caller (a writeJSON / writeError).
			answers, stamps := false, false
			ast.Inspect(ifs.Body, func(m ast.Node) bool {
				call, ok := m.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch fn := call.Fun.(type) {
				case *ast.Ident:
					if fn.Name == "writeJSON" {
						answers = true
					}
					if stampers[fn.Name] {
						stamps = true
					}
				case *ast.SelectorExpr:
					if fn.Sel.Name == "Enrich" {
						stamps = true
					}
				}
				return true
			})
			if answers {
				seen++
				if !stamps {
					t.Errorf("%s: a dry-run answer leaves its audit line to be named after the route", fset.Position(ifs.Pos()))
				}
			}
			return true
		})
	}
	if seen < 8 {
		t.Fatalf("only %d dry-run answers found; the scan lost its way", seen)
	}
}

// SERVER-8: the same thing seen from outside. Each preview below goes through
// the real router and must leave one line with its own name, "no change", and
// no line named after the route.
func TestAddonPreviewsAreLoggedAsPreviews_SERVER8(t *testing.T) {
	cases := []struct {
		name, method, path, body, event, resource string
	}{
		{"turn off on a cluster", http.MethodDelete, "/api/v1/v4/clusters/spoke-1/addons/podinfo", `{"yes":true,"dry_run":true}`, addonDisableCheckedEvent, "cluster:spoke-1 addon:podinfo"},
		{"turn on for a cluster", http.MethodPost, "/api/v1/v4/clusters/spoke-2/addons/podinfo", `{"dry_run":true}`, addonEnableCheckedEvent, "cluster:spoke-2 addon:podinfo"},
		{"upgrade", http.MethodPost, "/api/v1/addons/podinfo/upgrade", `{"version":"6.8.0","dry_run":true}`, addonUpgradeCheckedEvent, "addon:podinfo"},
		{"upgrade chosen clusters", http.MethodPost, "/api/v1/addons/podinfo/upgrade-clusters", `{"version":"6.8.0","clusters":["spoke-1"],"dry_run":true}`, addonUpgradeCheckedEvent, "addon:podinfo"},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			srv, git := newUpgradeWalkServer(t)
			w := httptest.NewRecorder()
			NewRouter(srv, nil).ServeHTTP(w, dryRunRequest(c.method, c.path, c.body))
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if len(git.prs) != 0 {
				t.Fatalf("the preview opened a pull request: %v", git.prs)
			}
			e := findEntry(srv, c.event)
			if e == nil {
				t.Fatalf("no %q line in the audit log", c.event)
			}
			if e.Changes != audit.ChangesNone || !strings.Contains(e.Detail, "without changing anything") {
				t.Errorf("changes=%q detail=%q, want none and a sentence that says nothing changed", e.Changes, e.Detail)
			}
			if e.Resource != c.resource {
				t.Errorf("resource = %q, want %q", e.Resource, c.resource)
			}
			for _, l := range srv.AuditLog().List(0) {
				if strings.HasSuffix(l.Event, "_created") || strings.HasSuffix(l.Event, "_deleted") || strings.HasSuffix(l.Event, "_patched") {
					t.Errorf("a preview was logged as the real thing: %q", l.Event)
				}
			}
		})
	}
}
