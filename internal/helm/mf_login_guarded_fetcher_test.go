package helm

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// mf_login_guarded_fetcher_test.go — must-fix round (NO-LEFTOVERS-2026-11-29),
// AUTH-6 and PRE-AUTH-4.
//
// Before, only an address someone typed went through the address check. Every
// later fetch (an upgrade, the changelog, the values editor, the version list,
// the freshness check) used a plain client: a catalog entry in Git, or a host
// name that changed its answer, could make Sharko fetch from inside the
// network. Now NewFetcher uses the guarded client.

// newPlainFetcherForTest is a fetcher with a plain client, so a test can
// serve a chart repository from this machine. Shipping code never uses one.
func newPlainFetcherForTest() *Fetcher {
	return NewFetcherWithClient(&http.Client{})
}

func countingRepo(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("apiVersion: v1\nentries:\n  podinfo:\n  - version: 6.8.0\n"))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// TestNewFetcher_NeverFetchesFromThisMachine: a chart repository on this
// machine is never reached by the fetcher shipping code uses, with or without
// the setting that lets private networks through.
func TestNewFetcher_NeverFetchesFromThisMachine(t *testing.T) {
	for _, setting := range []string{"", "true"} {
		t.Run("allowPrivate="+setting, func(t *testing.T) {
			t.Setenv(ChartReposAllowPrivateEnv, setting)
			srv, hits := countingRepo(t)
			ctx := context.Background()
			for name, f := range map[string]*Fetcher{
				"NewFetcher":                NewFetcher(),
				"NewFetcherWithClient(nil)": NewFetcherWithClient(nil),
			} {
				if _, err := f.ListVersions(ctx, srv.URL, "podinfo"); err == nil {
					t.Errorf("%s: listed the versions of a chart repository on this machine", name)
				}
				if _, err := f.FetchValues(ctx, srv.URL, "podinfo", "6.8.0"); err == nil {
					t.Errorf("%s: fetched values from a chart repository on this machine", name)
				}
			}
			if n := hits.Load(); n != 0 {
				t.Errorf("the chart repository on this machine was reached %d times, want 0", n)
			}
		})
	}
	// The plain test fetcher does reach it, so the check above is not a
	// server that never answers.
	srv, hits := countingRepo(t)
	if _, err := newPlainFetcherForTest().ListVersions(context.Background(), srv.URL, "podinfo"); err != nil {
		t.Fatalf("the plain test fetcher could not read the test repository: %v", err)
	}
	if hits.Load() == 0 {
		t.Fatal("the plain test fetcher never reached the test repository")
	}
}

// TestNewFetcher_PrivateNetworksFollowTheSetting: a redirect to a private
// network is refused by default and followed only with
// chartRepos.allowPrivateNetworks set. A redirect to the cloud machine
// settings is refused either way.
func TestNewFetcher_PrivateNetworksFollowTheSetting(t *testing.T) {
	mk := func(raw string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, c := range []struct {
		setting       string
		privateFollow bool
	}{{"", false}, {"false", false}, {"yes", false}, {"true", true}, {" TRUE ", true}} {
		t.Setenv(ChartReposAllowPrivateEnv, c.setting)
		f := NewFetcher()
		if f.client.CheckRedirect == nil {
			t.Fatalf("setting %q: the fetcher's client checks no redirect", c.setting)
		}
		err := f.client.CheckRedirect(mk("http://10.0.0.5/index.yaml"), nil)
		if c.privateFollow && err != nil {
			t.Errorf("setting %q: a redirect to a private network was refused: %v", c.setting, err)
		}
		if !c.privateFollow && err == nil {
			t.Errorf("setting %q: a redirect to a private network was followed", c.setting)
		}
		if f.client.CheckRedirect(mk("http://169.254.169.254/latest/meta-data/"), nil) == nil {
			t.Errorf("setting %q: a redirect to the cloud machine settings was followed", c.setting)
		}
	}
}

// guardedClientCalls are the calls shipping code may hand to
// NewFetcherWithClient.
var guardedClientCalls = map[string]bool{
	"security.GuardedClient":                        true,
	"security.GuardedClientAllowingPrivateNetworks": true,
	"security.UntypedAddressClient":                 true,
	"helm.ChartRepoHTTPClient":                      true,
	"ChartRepoHTTPClient":                           true,
}

// plainFetcherAllowed names the one shipping function that may build a
// fetcher with any other client, and why.
var plainFetcherAllowed = map[string]string{
	"internal/api/chart_repo_guard.go:thisMachineChartFetcherForTest": "the test seam: only reached when a test set thisMachineChartReposForTest",
}

// TestFetcherClients_ShippingCodeUsesGuardedClients reads every shipping Go
// file and checks each NewFetcherWithClient call gets a guarded client, and
// that nothing in this package builds a plain one.
func TestFetcherClients_ShippingCodeUsesGuardedClients(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("not the module root: %s", root)
	}
	calls := 0
	seenAllowed := map[string]bool{}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", "ui", "docs", ".worktrees", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, "tests/") {
			return nil
		}
		fset := token.NewFileSet()
		file, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			return perr
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				// Package-level vars are checked below.
				continue
			}
			checkFetcherCalls(t, fset, rel, fn.Name.Name, fn.Body, &calls, seenAllowed)
		}
		for _, decl := range file.Decls {
			if gd, ok := decl.(*ast.GenDecl); ok {
				checkFetcherCalls(t, fset, rel, "", gd, &calls, seenAllowed)
			}
		}
		if rel == "internal/helm/fetcher.go" || rel == "internal/helm/chart_repo_client.go" {
			ast.Inspect(file, func(n ast.Node) bool {
				if cl, ok := n.(*ast.CompositeLit); ok {
					if sel, ok := cl.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Client" {
						if x, ok := sel.X.(*ast.Ident); ok && x.Name == "http" {
							t.Errorf("%s: builds a plain http.Client; the fetcher must use the guarded one", fset.Position(cl.Pos()))
						}
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls < 3 {
		t.Fatalf("found only %d NewFetcherWithClient calls in shipping code; the scan is not reading the right files", calls)
	}
	for k := range plainFetcherAllowed {
		if !seenAllowed[k] {
			t.Errorf("the allowed exception %s no longer exists; take it out of plainFetcherAllowed", k)
		}
	}
}

func checkFetcherCalls(t *testing.T, fset *token.FileSet, rel, funcName string, node ast.Node, calls *int, seenAllowed map[string]bool) {
	t.Helper()
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := ""
		switch fn := call.Fun.(type) {
		case *ast.SelectorExpr:
			if x, ok := fn.X.(*ast.Ident); ok {
				name = x.Name + "." + fn.Sel.Name
			}
		case *ast.Ident:
			name = fn.Name
		}
		if name != "helm.NewFetcherWithClient" && !(rel == "internal/helm/fetcher.go" && name == "NewFetcherWithClient") {
			return true
		}
		*calls++
		key := rel + ":" + funcName
		if _, ok := plainFetcherAllowed[key]; ok {
			seenAllowed[key] = true
			return true
		}
		if len(call.Args) != 1 {
			t.Errorf("%s: NewFetcherWithClient with %d arguments", fset.Position(call.Pos()), len(call.Args))
			return true
		}
		arg, ok := call.Args[0].(*ast.CallExpr)
		argName := ""
		if ok {
			switch fn := arg.Fun.(type) {
			case *ast.SelectorExpr:
				if x, ok := fn.X.(*ast.Ident); ok {
					argName = x.Name + "." + fn.Sel.Name
				}
			case *ast.Ident:
				argName = fn.Name
			}
		}
		if !guardedClientCalls[argName] {
			t.Errorf("%s: NewFetcherWithClient gets a client that is not one of the guarded ones; every chart fetch must go through the address check", fset.Position(call.Pos()))
		}
		return true
	})
}
