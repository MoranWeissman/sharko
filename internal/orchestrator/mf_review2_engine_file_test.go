package orchestrator

// mf_review2_engine_file_test.go — MF review 2, findings 9/19 and 14/22.
//
// 9/19: when sharko-engine.yaml in Git is not valid, or holds a resource
// Sharko does not apply, finishing the migration said "Sharko could not get
// an answer from ArgoCD". ArgoCD was never asked. The answer now says what
// is wrong with the file.
//
// 14/22: the wrong-kind sentence named root-app.yaml, a file a v4 repo does
// not have. It now names sharko-engine.yaml.

import (
	"context"
	"strings"
	"testing"
)

// countingArgocd counts every ArgoCD write the bootstrap makes.
type countingArgocd struct {
	mockArgocd
	calls int
}

func (a *countingArgocd) CreateProject(context.Context, []byte) error     { a.calls++; return nil }
func (a *countingArgocd) CreateApplication(context.Context, []byte) error { a.calls++; return nil }

// The old words that must not come back in these answers.
var engineFileBanned = []string{
	"root-app.yaml",
	"unexpected resource kind",
	"could not get an answer from ArgoCD",
	"Check the ArgoCD server address and token",
	"zz-not-a-real-token-77",
	"yaml:",
	"[unclosed",
}

func assertEngineFileWords(t *testing.T, got string) {
	t.Helper()
	for _, bad := range engineFileBanned {
		if strings.Contains(got, bad) {
			t.Errorf("the answer says %q: %q", bad, got)
		}
	}
}

func TestBootstrapArgoCD_WrongKind_NamesTheRealFile(t *testing.T) {
	cases := []struct {
		name, file, want string
	}{
		{
			name: "a ConfigMap",
			file: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n",
			want: "Sharko can only apply an Application or an AppProject from sharko-engine.yaml in Git, " +
				"but the file holds a resource of kind \"ConfigMap\". Fix the file in Git, then try again.",
		},
		{
			name: "a part with only a comment",
			file: "apiVersion: argoproj.io/v1alpha1\nkind: AppProject\nmetadata:\n  name: p\n---\n# nothing here\n",
			want: "Sharko can only apply an Application or an AppProject from sharko-engine.yaml in Git, " +
				"but a part of the file holds no resource kind. Fix the file in Git, then try again.",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			argo := &countingArgocd{}
			orch := New(nil, nil, argo, nil, GitOpsConfig{}, RepoPathsConfig{}, nil)
			err := orch.BootstrapArgoCD(context.Background(), []byte(c.file))
			if err == nil {
				t.Fatal("BootstrapArgoCD took a file with a resource it does not apply")
			}
			got := BootstrapArgoCDErrorSentence(err)
			if got != c.want {
				t.Errorf("sentence:\n got %q\nwant %q", got, c.want)
			}
			assertEngineFileWords(t, got)
		})
	}
	if BootstrapFileWrongKindError("ConfigMap") != cases[0].want || BootstrapFileWrongKindError("") != cases[1].want {
		t.Errorf("BootstrapFileWrongKindError changed: %q / %q",
			BootstrapFileWrongKindError("ConfigMap"), BootstrapFileWrongKindError(""))
	}
}

func TestCompleteRuntimeHandoff_EngineFileAtFault_SaysWhatIsWrongWithTheFile(t *testing.T) {
	cases := []struct {
		name, pin, want string
	}{
		{
			name: "not valid YAML",
			pin:  "apiVersion: argoproj.io/v1alpha1\nkind: [unclosed\ntoken: zz-not-a-real-token-77\n",
			want: "Sharko could not start the new engine from sharko-engine.yaml. " + BootstrapFileNotValidError,
		},
		{
			name: "a ConfigMap",
			pin:  "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: zz-not-a-real-token-77\n",
			want: "Sharko could not start the new engine from sharko-engine.yaml. " +
				"Sharko can only apply an Application or an AppProject from sharko-engine.yaml in Git, " +
				"but the file holds a resource of kind \"ConfigMap\". Fix the file in Git, then try again.",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := newV3FixtureRepo()
			files[EnginePinPath] = []byte(c.pin)
			files[v4CatalogDeltaFixturePath] = []byte(v4CatalogDeltaFixture)
			prepared := v3ScaffoldAppSet("cert-manager")
			prepared.PreserveResourcesOnDeletion = true
			mgr := newFakeAppSetManager(prepared)
			argo := &countingArgocd{}
			orch := New(nil, nil, argo, newMigrationFakeGit(files), GitOpsConfig{
				BranchPrefix: "sharko/", CommitPrefix: "sharko:", BaseBranch: "main",
				RepoURL: "https://example.com/org/addons.git",
			}, migrationTestPaths(), nil)
			orch.SetCuratedCatalog(migrationCuratedCatalog(t))
			orch.SetApplicationSetManager(mgr)

			report, err := orch.CompleteRuntimeHandoff(context.Background())
			if err == nil {
				t.Fatalf("CompleteRuntimeHandoff took a bad engine file: %+v", report)
			}
			got, ok := OwnWords(err)
			if !ok {
				t.Fatalf("the error carries no sentence of Sharko's own: %T", err)
			}
			if got != c.want {
				t.Errorf("sentence:\n got %q\nwant %q", got, c.want)
			}
			assertEngineFileWords(t, got)
			if argo.calls != 0 {
				t.Errorf("ArgoCD got %d calls; a bad file must stop before any", argo.calls)
			}
		})
	}
}
