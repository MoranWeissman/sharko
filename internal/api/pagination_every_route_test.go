package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// SERVER-6: page=abc is a 400 on every list that pages, not only on
// notifications.
//
// pagedHandlers names every handler that reads the page numbers, with its
// route. TestEveryPagedHandlerRejectsBadPagination_SERVER6 walks every
// non-test .go file in this package and finds those handlers itself: a
// handler that reads the page numbers (it calls parsePagination or
// parseQueryParams, or a helper that does) and is not in this list fails
// that test, and so does a name in this list that no longer reads them.
// TestBadPaginationIs400OnEveryPagedRoute_SERVER6 then calls every route
// in the list with bad page numbers.
var pagedHandlers = map[string]string{
	"handleListClusters":      "/api/v1/clusters",
	"handleListAddons":        "/api/v1/addons/list",
	"handleListNotifications": "/api/v1/notifications",
	"handleGetManagedSecrets": "/api/v1/system/managed-secrets",
}

func TestBadPaginationIs400OnEveryPagedRoute_SERVER6(t *testing.T) {
	srv := newTestServer()
	h := NewRouter(srv, nil)
	routes := make([]string, 0, len(pagedHandlers))
	for _, route := range pagedHandlers {
		routes = append(routes, route)
	}
	sort.Strings(routes)
	cases := []struct{ query, want string }{
		{"page=abc", `page must be a whole number of 1 or more, got "abc"`},
		{"page=0", `page must be a whole number of 1 or more, got "0"`},
		{"page=-2", `page must be a whole number of 1 or more, got "-2"`},
		{"per_page=abc", `per_page must be a whole number of 1 or more, got "abc"`},
		{"per_page=0", `per_page must be a whole number of 1 or more, got "0"`},
	}
	for _, route := range routes {
		for _, c := range cases {
			r := httptest.NewRequest(http.MethodGet, route+"?"+c.query, nil)
			withRole(r, "admin")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusBadRequest {
				t.Errorf("%s?%s: status %d, want 400: %s", route, c.query, w.Code, w.Body.String())
				continue
			}
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Errorf("%s?%s: the body is not JSON: %v: %s", route, c.query, err, w.Body.String())
				continue
			}
			if body.Error != c.want {
				t.Errorf("%s?%s: the error says %q, want %q", route, c.query, body.Error, c.want)
			}
		}
	}
}

// pagingFunc is what the scan learns about one function in this package.
type pagingFunc struct {
	file string
	// firstRead is the position of the first call that reads the page
	// numbers: parsePagination, parseQueryParams, or a function that reads
	// them. token.NoPos when there is none.
	firstRead token.Pos
	// firstReject is the position of the first rejectBadPagination call.
	firstReject token.Pos
	// calls holds the names of the functions this one calls, with the
	// position of the first call to each.
	calls map[string]token.Pos
	// readsDirectly is set when it calls parsePagination or
	// parseQueryParams itself.
	readsDirectly bool
}

// The helpers themselves are not handlers: parseQueryParams calls
// parsePagination, and rejectBadPagination is the check.
var pagingHelpers = map[string]bool{
	"parsePagination":     true,
	"parseQueryParams":    true,
	"rejectBadPagination": true,
}

// Every handler that reads the page numbers must refuse bad ones first. A
// handler that reads them without rejectBadPagination, or reads them before
// it, would take page=abc as page 1 again.
//
// The scan is per function, over every non-test .go file here. A function
// that reads the page numbers is fine when it calls rejectBadPagination
// before its first read, or when it is only ever called (never handed to the
// router as a handler) and every function that calls it is fine. Functions
// are matched by name; a method and a function with the same name count as
// one, which can only make the check stricter.
func TestEveryPagedHandlerRejectsBadPagination_SERVER6(t *testing.T) {
	funcs, valueRefs := scanPagingFuncs(t)

	// readers: every function that reads the page numbers, directly or
	// through a helper that does.
	readers := map[string]bool{}
	for name, f := range funcs {
		if f.readsDirectly && !pagingHelpers[name] {
			readers[name] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for name, f := range funcs {
			if readers[name] || pagingHelpers[name] {
				continue
			}
			for callee := range f.calls {
				if readers[callee] {
					readers[name] = true
					changed = true
					break
				}
			}
		}
	}
	// The scan itself must work: these read the page numbers today.
	for _, known := range []string{"handleListClusters", "handleListAddons", "handleListNotifications", "respondManagedSecrets", "handleGetManagedSecrets"} {
		if !readers[known] {
			t.Fatalf("the scan did not find that %s reads the page numbers, so it is broken", known)
		}
	}

	// Where each reader reads first.
	for name := range readers {
		f := funcs[name]
		for callee, pos := range f.calls {
			if (callee == "parsePagination" || callee == "parseQueryParams" || readers[callee]) && (f.firstRead == token.NoPos || pos < f.firstRead) {
				f.firstRead = pos
			}
		}
	}

	callers := map[string][]string{}
	for name, f := range funcs {
		for callee := range f.calls {
			if readers[callee] && callee != name {
				callers[callee] = append(callers[callee], name)
			}
		}
	}

	var guarded func(name string, seen map[string]bool) bool
	guarded = func(name string, seen map[string]bool) bool {
		f := funcs[name]
		if f.firstReject != token.NoPos && f.firstReject < f.firstRead {
			return true
		}
		if valueRefs[name] || len(callers[name]) == 0 || seen[name] {
			return false
		}
		seen[name] = true
		for _, c := range callers[name] {
			if !guarded(c, seen) {
				return false
			}
		}
		return true
	}

	var handlers []string
	for name := range readers {
		f := funcs[name]
		if !guarded(name, map[string]bool{}) {
			t.Errorf("%s (%s) reads the page numbers but does not call rejectBadPagination before it, and is not only called from functions that do", name, f.file)
		}
		if valueRefs[name] {
			handlers = append(handlers, name)
		}
	}
	sort.Strings(handlers)
	for _, name := range handlers {
		if _, ok := pagedHandlers[name]; !ok {
			t.Errorf("%s (%s) reads the page numbers and is handed to the router, but is not in pagedHandlers, so its route is not called with bad page numbers", name, funcs[name].file)
		}
	}
	for name := range pagedHandlers {
		if !readers[name] || !valueRefs[name] {
			t.Errorf("pagedHandlers names %s, but it is not a handler that reads the page numbers", name)
		}
	}
}

// scanPagingFuncs parses every non-test .go file in this package. It returns
// each top-level function by name, and the names of the functions that are
// used as a value somewhere (handed to the router, for example), not only
// called.
func scanPagingFuncs(t *testing.T) (map[string]*pagingFunc, map[string]bool) {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	var names []string
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, p, src, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", p, err)
		}
		files = append(files, f)
		names = append(names, p)
	}
	if len(files) < 100 {
		t.Fatalf("the scan read only %d files in internal/api, so it is broken", len(files))
	}

	funcs := map[string]*pagingFunc{}
	for i, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			pf := funcs[fd.Name.Name]
			if pf == nil {
				pf = &pagingFunc{file: names[i], calls: map[string]token.Pos{}}
				funcs[fd.Name.Name] = pf
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name := calledName(call.Fun)
				if name == "" {
					return true
				}
				if old, seen := pf.calls[name]; !seen || call.Pos() < old {
					pf.calls[name] = call.Pos()
				}
				switch name {
				case "parsePagination", "parseQueryParams":
					pf.readsDirectly = true
				case "rejectBadPagination":
					if pf.firstReject == token.NoPos || call.Pos() < pf.firstReject {
						pf.firstReject = call.Pos()
					}
				}
				return true
			})
		}
	}

	// A function name that shows up anywhere other than in the call
	// position of a call, or as its own declared name, is used as a value.
	valueRefs := map[string]bool{}
	for _, f := range files {
		inCall := map[*ast.Ident]bool{}
		declared := map[*ast.Ident]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if id := calledIdent(x.Fun); id != nil {
					inCall[id] = true
				}
			case *ast.FuncDecl:
				declared[x.Name] = true
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || inCall[id] || declared[id] {
				return true
			}
			if _, isFunc := funcs[id.Name]; isFunc {
				valueRefs[id.Name] = true
			}
			return true
		})
	}
	return funcs, valueRefs
}

// calledIdent is the name part of what a call calls: f in f(), Sel in s.f().
func calledIdent(fun ast.Expr) *ast.Ident {
	switch x := fun.(type) {
	case *ast.Ident:
		return x
	case *ast.SelectorExpr:
		return x.Sel
	case *ast.IndexExpr: // a generic function called with its type: f[T]()
		return calledIdent(x.X)
	case *ast.IndexListExpr:
		return calledIdent(x.X)
	}
	return nil
}

func calledName(fun ast.Expr) string {
	if id := calledIdent(fun); id != nil {
		return id.Name
	}
	return ""
}
