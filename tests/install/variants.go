//go:build e2e && install

package install

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/tests/install/githubscratch"
)

// The suite runs in more than one shape. INSTALL_VARIANT picks one (default:
// "default"). A variant is chosen only by the environment, and nothing about
// the user's path is skipped in a variant, except where this table says so.
//
// The ArgoCD namespace is a per-run setting. The word for the namespace the
// docs install ArgoCD into is spelled out here, and only here. A grep in
// nofakes_test.go fails if it shows up as a namespace anywhere else in this
// package, so a new hard-coded namespace cannot slip back into a step.
const (
	defaultArgoNS = "argocd"
	// argoRelease is the Helm release name the docs give ArgoCD. It stays the
	// same when the namespace changes.
	argoRelease = defaultArgoNS
	// testedRangeFile is the file the weekly ArgoCD matrix job keeps current and
	// the System page shows. The oldest ArgoCD version the docs promise is its
	// first tested version. The suite never writes that version itself.
	testedRangeFile = "ui/src/generated/argocd-tested-range.json"
	// gitopsNS is the namespace the gitops-ns run puts ArgoCD in.
	gitopsNS = "gitops"
)

// variant is one way to run the suite.
type variant struct {
	Name string
	// Code is the short word in the kind cluster names: sharko-inst-<code>-<role>-<runid>.
	Code string
	// ArgoNS is the namespace ArgoCD is installed in.
	ArgoNS string
	// Oldest: install the oldest ArgoCD in the tested range instead of the docs' version.
	Oldest bool
	// GitHub: use a private GitHub scratch repo instead of Gitea. Needs a token.
	GitHub bool
	// GitopsNS: the namespace checks (ArgoCD is not in `argocd`) and the user
	// check of "Check your install" at the end.
	GitopsNS bool
	// GitWaitExtra is added to every step that waits for Git and ArgoCD. ArgoCD
	// polls Git every 3 minutes unless something tells it to refresh, and
	// GitHub has no webhook to our ArgoCD, so the GitHub run may need up to
	// three minutes more for each of those waits.
	GitWaitExtra time.Duration
	// Why says what this variant is for, in plain words.
	Why string
}

var variants = map[string]variant{
	"default": {Name: "default", Code: "def", ArgoNS: defaultArgoNS, Why: "the path of the docs, with Gitea"},
	"gitops-ns": {Name: "gitops-ns", Code: "ns", ArgoNS: gitopsNS, GitopsNS: true,
		Why: "ArgoCD in the namespace gitops, the Sharko install with the one setting the docs name for it, and the check-your-install run at the end"},
	"argocd-oldest": {Name: "argocd-oldest", Code: "old", ArgoNS: defaultArgoNS, Oldest: true,
		Why: "the oldest ArgoCD the docs promise (the first tested version in " + testedRangeFile + ")"},
	"github": {Name: "github", Code: "gh", ArgoNS: defaultArgoNS, GitHub: true, GitWaitExtra: 3 * time.Minute,
		Why: "a private GitHub scratch repo instead of Gitea; skipped without INSTALL_GITHUB_TOKEN"},
}

// variantFromEnv reads INSTALL_VARIANT.
func variantFromEnv(t *testing.T) variant {
	t.Helper()
	name := strings.TrimSpace(os.Getenv("INSTALL_VARIANT"))
	if name == "" {
		name = "default"
	}
	v, ok := variants[name]
	if !ok {
		var names []string
		for n := range variants {
			names = append(names, n)
		}
		t.Fatalf("INSTALL_VARIANT=%q is not a variant. The variants are: default, gitops-ns, argocd-oldest, github (got the table: %v)", name, names)
	}
	return v
}

// isDefault says whether this is the plain run.
func (v variant) isDefault() bool { return v.Name == "default" }

// oldestTestedArgoCD reads the first tested version of the range file, for example v3.3.14.
func oldestTestedArgoCD(root string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(testedRangeFile)))
	if err != nil {
		return "", err
	}
	var r struct {
		Versions []string `json:"tested_versions"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return "", err
	}
	if len(r.Versions) == 0 || r.Versions[0] == "" {
		return "", &rangeFileError{"tested_versions is empty"}
	}
	return r.Versions[0], nil
}

type rangeFileError struct{ msg string }

func (e *rangeFileError) Error() string { return testedRangeFile + ": " + e.msg }

func newGitHubClient(repo, token string) *githubscratch.Client { return githubscratch.New(repo, token) }
