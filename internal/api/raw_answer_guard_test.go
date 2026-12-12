package api

// raw_answer_guard_test.go — no 5xx answer hands an error's own words to the
// person who asked (LO raw API answers).
//
// # What this guards
//
// A failed call to the Git host, Kubernetes, ArgoCD, a chart repository, the
// AI provider or the secrets store comes back as a Go error, and that error's
// text is the other side's words: an address with a token in it, a Secret's
// name and namespace, a line of a file, the service account Sharko runs as.
// Many handlers in this package put that text straight into the
// `error` field of a 5xx answer, with writeError(w, 502, err.Error()) or
// "...: "+err.Error(). The answers now say, in Sharko's own words, which step
// failed; the error goes to the server log on a line with the request id.
//
// This test walks every shipping file of internal/api with types, and fails
// when an answer that can be a 5xx flattens an error into its text:
//
//   - a zero-argument .Error() on a value whose type is an error,
//   - an error value handed to fmt.Sprint, Sprintf, Sprintln or Errorf, or
//   - credsafe.Sentence(err), which hands back the error's own text for any
//     error that did not come out of a credentials backend (MF review 2,
//     finding 5; credsafeOr is the safe form),
//
// anywhere inside the text arguments of writeError, writeCodedError,
// writeErrorWithCause (the headline only: its error argument is shaped by
// shapeError's safe rules), writeJSON, writeUnavailable, writeStepFailure,
// writeStructuredError, writeUserHalfFailure or http.Error, and of the two
// operation-store writes a person reads back (operations.Store's UpdateStep
// detail and Fail message: the init wizard shows them). A status that is not
// a constant counts as one that can be a 5xx; an operation-store write
// counts as one always.
//
// # The allow-list
//
// rawAnswerAllowed holds the few places where a 5xx answer does flatten an
// error and the text is Sharko's own: an error built from Sharko's own
// sentence with no other error inside it. Each entry says why. The list fails
// both ways: a new place nobody looked at, and a listed place that has gone.
//
// # What it cannot see, said plainly
//
// It looks only at the expression written inside the writer call. So it
// does not see:
//
//   - an error flattened into a string variable first (msg := err.Error(),
//     then writeError(w, 500, msg)): a plain string by the time it reaches
//     the writer;
//   - a result struct or map whose field was filled with err.Error() in
//     another function, then sent with writeJSON;
//   - a helper of this package that takes an error and returns a string
//     (credsafeOr, kubernetesFailedSentence, ...): the guard trusts that the
//     helper builds Sharko's own sentence, and each helper has its own test;
//   - an error whose Error() text is already the other side's words, handed
//     on as a value to a writer that reads it (writeErrorWithCause's error
//     argument is shaped by shapeError, which has its own tests);
//   - answers written by packages other than internal/api.
//
// Those were sorted by hand when this guard was written; this guard keeps
// the straight-from-a-call shapes from coming back.
//
// # It refuses to pass vacuously
//
// It checks that it read exactly as many files as the directory holds, and
// exactly wantRawAnswerGuardFiles, and that it found calls to every writer of
// this package (no shipping file calls http.Error today; it stays on the list
// so that a new call is checked too).

import (
	"go/ast"
	"go/constant"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// wantRawAnswerGuardFiles is the EXACT number of shipping .go files in
// internal/api. A new file changes it; change it here once you have looked
// at whether the new file answers with an error's words.
//
// 125 since walk C4 added ai_fleet.go: an adapter that hands the assistant's
// tools the cluster, catalog and dashboard services. It writes no answer.
const wantRawAnswerGuardFiles = 125

// rawAnswerWriter says where the status and the text are in a call.
type rawAnswerWriter struct {
	pkg    string // the package the function belongs to
	status int    // index of the status argument, or -1 when fixed
	fixed  int    // the fixed status when status is -1
	texts  []int  // indexes of the arguments a person reads
	// mayBeUnused: no shipping file calls it today, so the walk does not
	// insist on seeing one.
	mayBeUnused bool
	// recv, when set, makes this a method on that named type (package path
	// and type name), as with the operation store. Unset: a plain function.
	recv string
}

const operationsStoreType = "github.com/MoranWeissman/sharko/internal/operations.Store"

var rawAnswerWriters = map[string]rawAnswerWriter{
	"writeError":          {pkg: "github.com/MoranWeissman/sharko/internal/api", status: 1, texts: []int{2}},
	"writeCodedError":     {pkg: "github.com/MoranWeissman/sharko/internal/api", status: 1, texts: []int{3, 4}},
	"writeErrorWithCause": {pkg: "github.com/MoranWeissman/sharko/internal/api", status: 1, texts: []int{2}},
	"writeJSON":           {pkg: "github.com/MoranWeissman/sharko/internal/api", status: 1, texts: []int{2}},
	"writeUnavailable":    {pkg: "github.com/MoranWeissman/sharko/internal/api", status: -1, fixed: 503, texts: []int{1}},
	// writeStepFailure(w, r, status, step, sentence, err): the sentence is
	// what a person reads; err goes to the log only.
	"writeStepFailure": {pkg: "github.com/MoranWeissman/sharko/internal/api", status: 2, texts: []int{4}},
	// writeStructuredError(w, status, code, message) and
	// writeUserHalfFailure(w, status, sentence, revoked): MF review 2,
	// finding 5. The guard did not know them, so a raw text sent through
	// them was not seen.
	"writeStructuredError": {pkg: "github.com/MoranWeissman/sharko/internal/api", status: 1, texts: []int{3}},
	"writeUserHalfFailure": {pkg: "github.com/MoranWeissman/sharko/internal/api", status: 1, texts: []int{2}},
	"Error":                {pkg: "net/http", status: 2, texts: []int{1}, mayBeUnused: true},
	// The operation store: the init wizard polls the operation and shows
	// the step detail and the failure message as they are.
	"UpdateStep": {pkg: "github.com/MoranWeissman/sharko/internal/operations", status: -1, fixed: 500, texts: []int{2}, recv: operationsStoreType},
	"Fail":       {pkg: "github.com/MoranWeissman/sharko/internal/operations", status: -1, fixed: 500, texts: []int{1}, recv: operationsStoreType},
}

// rawAnswerSite is one place an answer flattens an error.
type rawAnswerSite struct {
	file   string // base name
	fn     string // enclosing function
	what   string // the flattening expression, as written
	call   string // the whole writer call, as written
	status string // the status as written
	line   int
	may5xx bool
}

// key names one place: the file, the function, and the whole writer call as
// written, so two answers in one function are two keys.
func (s rawAnswerSite) key() string { return s.file + " " + s.fn + " " + s.call }

// rawAnswerAllowed: the answers that can be a 5xx (as far as the walk can
// tell) whose flattened error is Sharko's own sentence. Key: file, function,
// the whole writer call. Value: why the text is Sharko's own.
var rawAnswerAllowed = map[string]string{
	"catalog_org.go writeAddToCatalogError writeCodedError(w, http.StatusBadGateway, CodeChartRepoUnreadable, err.Error(), nil)": "" +
		"ErrChartVersionLookupFailed is only ever made by orchestrator.checkChartVersion, with newUserFacingError " +
		"and one of Sharko's sentences (ChartVersionLookupFailedMessage, ChartRepoNeedsLoginMessage, " +
		"ChartIndexTooLargeMessage); the chart repository's own error goes to the log as a value.",
	"catalog_org.go writeEditCatalogEntryError writeCodedError(w, http.StatusBadGateway, CodeChartRepoUnreadable, err.Error(), nil)": "" +
		"same error as writeAddToCatalogError: checkChartVersion's newUserFacingError, Sharko's sentence only.",
	"chart_version_seams.go writeUpgradeError writeCodedError(w, http.StatusBadGateway, CodeChartRepoUnreadable, err.Error(), nil)": "" +
		"same error as writeAddToCatalogError: checkChartVersion's newUserFacingError, Sharko's sentence only.",
	"chart_version_seams.go writeUpgradeError writeCodedError(w, http.StatusBadGateway, CodeCatalogUnreadable, err.Error(), nil)": "" +
		"ErrUpgradeCatalogUnreadable is only ever made with newUserFacingError and UpgradeCatalogUnreadableMessage or " +
		"UpgradeAllCatalogUnreadableMessage (upgrade_v4.go, upgrade_all_v4.go); the Git error is not in its text.",
	"clusters_takeover.go handleClusterTakeoverPreflight writeError(w, http.StatusServiceUnavailable, err.Error())": "" +
		"gatherPreflightInputs returns only Sharko's sentences: ConnectionReadErrorSentence for a failed read of " +
		"Kubernetes or ArgoCD, and the fixed sentence for a Sharko that is not running in a cluster.",
	"clusters_takeover.go handleClusterTakeover writeError(w, http.StatusServiceUnavailable, err.Error())": "" +
		"same gatherPreflightInputs as the preflight: Sharko's sentences only.",
	"clusters_takeover.go handleClusterDropLegacyLabels writeError(w, http.StatusBadGateway, refused.Error())": "" +
		"argosecrets.DropRefusedError is Sharko's own refusal, which says what to do; any other DropLabels " +
		"failure takes the writeStepFailure line below it.",
	"init.go runInitOperation s.opsStore.UpdateStep(sessionID, operations.StatusFailed, filesErr.Error())": "" +
		"CollectBootstrapFiles returns only Sharko's sentences: the fixed no-repository sentence, or the chart " +
		"probe's refusal, whose reason in brackets is one of the probe's own (MF review 2 finding 4 took out the " +
		"URL parser's and the JSON reader's words; doManifestRequest uses credsafe.PlainFailureReason).",
	"init.go runInitOperation s.opsStore.Fail(sessionID, \"failed to collect bootstrap files: \" + filesErr.Error())": "" +
		"the same CollectBootstrapFiles error as the step detail above: Sharko's sentences only.",
	"users.go writeUserStoreError writeError(w, status, err.Error())": "" +
		"the line above returns unless status is below 500, so this is always a 4xx: the user store's own " +
		"sentence about what the caller asked for (no such user, a password that is too short).",
}

func loadAPIPackageForGuard(t *testing.T) *packages.Package {
	t.Helper()
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
			packages.NeedImports | packages.NeedDeps | packages.NeedTypes |
			packages.NeedSyntax | packages.NeedTypesInfo,
		Dir: ".",
	}
	pkgs, err := packages.Load(cfg, ".")
	if err != nil {
		t.Fatalf("type-checking internal/api: %v", err)
	}
	if len(pkgs) != 1 {
		t.Fatalf("loaded %d packages, want 1", len(pkgs))
	}
	p := pkgs[0]
	if len(p.Errors) > 0 {
		t.Fatalf("internal/api does not type-check: %v", p.Errors)
	}
	return p
}

// scanRawAnswers walks every shipping file and returns each place an answer
// writer's text flattens an error, and how many writer calls it saw by name.
func scanRawAnswers(t *testing.T, p *packages.Package) ([]rawAnswerSite, map[string]int) {
	t.Helper()
	errorIface := types.Universe.Lookup("error").Type().Underlying().(*types.Interface)
	isErr := func(e ast.Expr) bool {
		tv, ok := p.TypesInfo.Types[e]
		if !ok || tv.Type == nil {
			return false
		}
		return types.Implements(tv.Type, errorIface)
	}
	var sites []rawAnswerSite
	seen := map[string]int{}
	for _, f := range p.Syntax {
		file := filepath.Base(p.Fset.Position(f.Pos()).Filename)
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name, wr, ok := rawAnswerWriterOf(p, call)
				if !ok {
					return true
				}
				seen[name]++
				statusText, may5xx := rawAnswerStatus(p, call, wr)
				for _, i := range wr.texts {
					if i >= len(call.Args) {
						continue
					}
					for _, what := range rawFlattenings(p, call.Args[i], isErr) {
						sites = append(sites, rawAnswerSite{
							file: file, fn: fd.Name.Name, what: what, call: types.ExprString(call), status: statusText,
							line: p.Fset.Position(call.Pos()).Line, may5xx: may5xx,
						})
					}
				}
				return true
			})
		}
	}
	return sites, seen
}

func rawAnswerWriterOf(p *packages.Package, call *ast.CallExpr) (string, rawAnswerWriter, bool) {
	var id *ast.Ident
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		id = fn
	case *ast.SelectorExpr:
		id = fn.Sel
	default:
		return "", rawAnswerWriter{}, false
	}
	wr, ok := rawAnswerWriters[id.Name]
	if !ok {
		return "", rawAnswerWriter{}, false
	}
	obj, ok := p.TypesInfo.Uses[id].(*types.Func)
	if !ok || obj.Pkg() == nil || obj.Pkg().Path() != wr.pkg {
		return "", rawAnswerWriter{}, false
	}
	sig, _ := obj.Type().(*types.Signature)
	if sig == nil {
		return "", rawAnswerWriter{}, false
	}
	if wr.recv == "" {
		if sig.Recv() != nil {
			return "", rawAnswerWriter{}, false
		}
		return id.Name, wr, true
	}
	if sig.Recv() == nil {
		return "", rawAnswerWriter{}, false
	}
	rt := sig.Recv().Type()
	if ptr, ok := rt.(*types.Pointer); ok {
		rt = ptr.Elem()
	}
	named, ok := rt.(*types.Named)
	if !ok || named.Obj().Pkg() == nil || named.Obj().Pkg().Path()+"."+named.Obj().Name() != wr.recv {
		return "", rawAnswerWriter{}, false
	}
	return id.Name, wr, true
}

// rawAnswerStatus says the status as written and whether it can be a 5xx.
func rawAnswerStatus(p *packages.Package, call *ast.CallExpr, wr rawAnswerWriter) (string, bool) {
	if wr.status < 0 {
		return "fixed", wr.fixed >= 500
	}
	if wr.status >= len(call.Args) {
		return "?", true
	}
	arg := call.Args[wr.status]
	text := types.ExprString(arg)
	tv, ok := p.TypesInfo.Types[arg]
	if !ok || tv.Value == nil || tv.Value.Kind() != constant.Int {
		return text, true
	}
	v, exact := constant.Int64Val(tv.Value)
	if !exact {
		return text, true
	}
	return text, v >= 500
}

// rawFlattenings lists every place inside e that turns an error into text.
func rawFlattenings(p *packages.Package, e ast.Expr, isErr func(ast.Expr) bool) []string {
	var out []string
	ast.Inspect(e, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if sel.Sel.Name == "Error" && len(call.Args) == 0 && isErr(sel.X) {
				out = append(out, types.ExprString(call))
				return true
			}
			if pkgID, ok := sel.X.(*ast.Ident); ok {
				if pn, ok := p.TypesInfo.Uses[pkgID].(*types.PkgName); ok &&
					pn.Imported().Path() == "github.com/MoranWeissman/sharko/internal/credsafe" && sel.Sel.Name == "Sentence" {
					// credsafe.Sentence(err) is err.Error() for every error
					// that did not come out of a credentials backend.
					for _, a := range call.Args {
						if isErr(a) {
							out = append(out, "credsafe.Sentence("+types.ExprString(a)+")")
						}
					}
				}
				if pn, ok := p.TypesInfo.Uses[pkgID].(*types.PkgName); ok && pn.Imported().Path() == "fmt" {
					switch sel.Sel.Name {
					case "Sprint", "Sprintf", "Sprintln", "Errorf":
						for _, a := range call.Args {
							if isErr(a) {
								out = append(out, "fmt."+sel.Sel.Name+"(.., "+types.ExprString(a)+")")
							}
						}
					}
				}
			}
		}
		return true
	})
	return out
}

func TestNoRawErrorTextIn5xxAnswers(t *testing.T) {
	p := loadAPIPackageForGuard(t)

	// It must read every shipping file, and exactly the pinned number.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	onDisk := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
			onDisk++
		}
	}
	if len(p.Syntax) != onDisk || onDisk != wantRawAnswerGuardFiles {
		t.Fatalf("the walk read %d shipping files; the directory holds %d; want exactly %d — nothing below can be trusted",
			len(p.Syntax), onDisk, wantRawAnswerGuardFiles)
	}

	sites, seen := scanRawAnswers(t, p)
	for name, wr := range rawAnswerWriters {
		if seen[name] == 0 && !wr.mayBeUnused {
			t.Errorf("the walk found no call to %s; it is not seeing the answers", name)
		}
	}
	if seen["writeError"] < 300 {
		t.Fatalf("the walk found only %d writeError calls; it is not seeing the answers", seen["writeError"])
	}

	if os.Getenv("RAW_ANSWER_GUARD_LIST") != "" {
		sort.Slice(sites, func(i, j int) bool {
			if sites[i].file != sites[j].file {
				return sites[i].file < sites[j].file
			}
			return sites[i].line < sites[j].line
		})
		for _, s := range sites {
			t.Logf("%s:%d %s status=%s may5xx=%v %s", s.file, s.line, s.fn, s.status, s.may5xx, s.what)
		}
	}

	found := map[string]int{}
	for _, s := range sites {
		if !s.may5xx {
			continue
		}
		found[s.key()]++
		if found[s.key()] > 1 {
			t.Errorf("%s:%d (%s): a second answer written exactly like an earlier one in the same function; "+
				"the list cannot tell them apart, so neither may lean on it: %s", s.file, s.line, s.fn, s.call)
		}
		if _, ok := rawAnswerAllowed[s.key()]; !ok {
			t.Errorf("%s:%d (%s) answers status %s with an error's own words: %s\n"+
				"Say which step failed in Sharko's words, log the error with orchestrator.LogAnswerFailure, "+
				"and answer with writeErrorWithCause. If the error is Sharko's own sentence, add it to rawAnswerAllowed with why.",
				s.file, s.line, s.fn, s.status, s.what)
		}
	}
	for k := range rawAnswerAllowed {
		if found[k] == 0 {
			t.Errorf("rawAnswerAllowed lists %q, which is no longer in the tree; take it off the list", k)
		}
	}
}
