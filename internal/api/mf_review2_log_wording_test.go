package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// mf_review2_log_wording_test.go — MF review 2, findings 2 and 20.
//
// Sharko's log handler writes only the type chain of an error, never its
// text (see internal/logging/redact.go). So no answer and no release-notes
// line may say the raw error, or Kubernetes' error, is in the server log.
// The pins below hold the new sentences; this test bans the old claims in
// every string a shipping Go file holds, and in the v4.1.0 release notes.

var falseLogClaims = []string{
	"the error Kubernetes gave",
	"raw error is in the server log",
	"text is now in the server log",
	"has the reason",
	"The reason is in the server log",
	"The error is in the server log",
}

func TestNoAnswerSaysTheRawErrorIsInTheLog(t *testing.T) {
	// The sentences the answers now use.
	if got, want := orchestrator.ServerLogHasMoreReason, "The server log has more detail."; got != want {
		t.Errorf("ServerLogHasMoreReason = %q, want %q", got, want)
	}
	if got, want := orchestrator.ConnectionReadFailedError, "Sharko could not read the cluster's ArgoCD connection. The server log has more detail."; got != want {
		t.Errorf("ConnectionReadFailedError = %q, want %q", got, want)
	}
	if got, want := orchestrator.ConnectionWriteFailedError, "Sharko could not change the cluster's ArgoCD connection. The server log has more detail."; got != want {
		t.Errorf("ConnectionWriteFailedError = %q, want %q", got, want)
	}
	if got, want := orchestrator.ApplicationSetsFailedClause, "the server log has more detail"; got != want {
		t.Errorf("ApplicationSetsFailedClause = %q, want %q", got, want)
	}

	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				return perr
			}
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				text, uerr := strconv.Unquote(lit.Value)
				if uerr != nil {
					return true
				}
				for _, bad := range falseLogClaims {
					if strings.Contains(text, bad) {
						t.Errorf("%s: a string says %q, but the server log holds only the error's type", fset.Position(lit.Pos()), bad)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", dir, err)
		}
	}

	section := v410ReleaseNotesSection(t)
	for _, bad := range falseLogClaims {
		if strings.Contains(section, flatDoc(bad)) {
			t.Errorf("the v4.1.0 release notes still say %q, but the server log holds only the error's type", bad)
		}
	}
}
