package orchestrator

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"gopkg.in/yaml.v3"
)

// waitForSync polls ArgoCD for an application's sync/health status.
// Returns the final status ("synced", "failed", "timeout") and an optional error message.
func (o *Orchestrator) waitForSync(ctx context.Context, appName string, timeout time.Duration) (string, string) {
	check := func() (string, string, bool) {
		app, err := o.argocd.GetApplication(ctx, appName)
		if err != nil {
			return "", "", false
		}
		if app.SyncStatus == "Synced" && app.HealthStatus == "Healthy" {
			return "synced", "", true
		}
		if app.SyncStatus == "OutOfSync" && app.HealthStatus == "Degraded" {
			return "failed", "application sync failed", true
		}
		return "", "", false
	}

	// Immediate first check before entering the polling loop.
	if status, msg, done := check(); done {
		return status, msg
	}

	deadline := time.After(timeout)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-deadline:
			return "timeout", "sync verification timed out after " + timeout.String()
		case <-ctx.Done():
			return "timeout", "context cancelled"
		case <-ticker.C:
			if status, msg, done := check(); done {
				return status, msg
			}
		}
	}
}

// BootstrapFileNotValidError is the error field when the ArgoCD bootstrap
// resources Sharko read back from Git (the engine pin) do not parse.
// Exported so tests pin it by exact text.
const BootstrapFileNotValidError = "Sharko could not read the ArgoCD bootstrap resources in " + BootstrapRootAppPath +
	" from Git, because the file is not valid YAML. Fix the file in Git, then try again."

// BootstrapFileWrongKindError is the error field when a part of the ArgoCD
// bootstrap resources Sharko read back from Git (the engine pin) is not an
// Application or an AppProject. It names the file Sharko really reads (MF
// review 2, findings 14 and 22: it used to name root-app.yaml, a file a v4
// repo does not have). Exported so tests pin it by exact text.
func BootstrapFileWrongKindError(kind string) string {
	if kind == "" {
		return "Sharko can only apply an Application or an AppProject from " + BootstrapRootAppPath +
			" in Git, but a part of the file holds no resource kind. Fix the file in Git, then try again."
	}
	return fmt.Sprintf("Sharko can only apply an Application or an AppProject from %s in Git, "+
		"but the file holds a resource of kind %q. Fix the file in Git, then try again.", BootstrapRootAppPath, kind)
}

// BootstrapArgoCDErrorSentence is the error field for a failed
// BootstrapArgoCD: Sharko's own sentence when the failure is in the file,
// else the sentence for a failed ArgoCD write. It never reads err.Error()
// of an error that is not Sharko's own. Exported for the API layer.
func BootstrapArgoCDErrorSentence(err error) string {
	if own, ok := OwnWords(err); ok {
		return own
	}
	return argocdWriteError(err)
}

// bootstrapArgoCD parses the engine pin, sharko-engine.yaml
// (BootstrapRootAppPath: multi-document YAML with AppProject + Application),
// and applies each resource to ArgoCD via the API.
func (o *Orchestrator) bootstrapArgoCD(ctx context.Context, rootAppYAML []byte) error {
	// Split on YAML document separator
	docs := bytes.Split(rootAppYAML, []byte("\n---"))

	for _, doc := range docs {
		doc = bytes.TrimSpace(doc)
		if len(doc) == 0 {
			continue
		}

		// Parse YAML to determine the kind
		var resource map[string]interface{}
		if err := yaml.Unmarshal(doc, &resource); err != nil {
			return &stepError{sentence: BootstrapFileNotValidError, text: fmt.Sprintf("parsing YAML document: %v", err), err: err}
		}

		kind, _ := resource["kind"].(string)

		// Convert to JSON for the ArgoCD REST API
		jsonData, err := json.Marshal(resource)
		if err != nil {
			return &stepError{sentence: BootstrapFileNotValidError, text: fmt.Sprintf("converting %s to JSON: %v", kind, err), err: err}
		}

		switch kind {
		case "AppProject":
			if err := o.argocd.CreateProject(ctx, jsonData); err != nil {
				return fmt.Errorf("creating AppProject: %w", err)
			}
		case "Application":
			if err := o.argocd.CreateApplication(ctx, jsonData); err != nil {
				return fmt.Errorf("creating Application: %w", err)
			}
		default:
			return &ownWordsError{msg: BootstrapFileWrongKindError(kind)}
		}
	}

	return nil
}

// ─── Exported step-by-step helpers for the async init flow ───────────────────
//
// These methods expose individual phases of the init workflow so that the API
// handler can drive them one step at a time, recording progress in the
// operations store between each step.

// CollectBootstrapFiles returns the ready-to-commit v4 bootstrap seed:
// empty data folders, the engine pin, and a README — nothing else (design
// doc §1 / Story 4.2). This is the async init flow's Step 1; the API
// handler (runInitOperation) drives CollectBootstrapFiles →
// CommitBootstrapFiles → CreateInitPR → (wait for merge) →
// ReadRootAppTemplate → BootstrapArgoCD → WaitForSync one step at a time,
// recording progress between each.
func (o *Orchestrator) CollectBootstrapFiles(ctx context.Context) (map[string][]byte, error) {
	if o.gitops.RepoURL == "" {
		// The name it used to print is one Sharko never read and now
		// refuses to start with.
		return nil, fmt.Errorf("this connection has no Git repository URL, so there is nothing to initialize. Set it on the connection (Settings → Connection), or with the SHARKO_CONN_GIT_REPO_URL setting")
	}
	// Preflight (Story A1): this is the async init flow's Step 1 (runInitOperation,
	// internal/api/init.go), so failing here means CommitBootstrapFiles
	// never pushes a branch and CreateInitPR never opens a PR.
	if err := o.probeEnginePinChart(ctx); err != nil {
		return nil, err
	}
	return BuildV4SeedFiles(o.gitops, o.paths), nil
}

// CommitBootstrapFiles creates a uniquely-named branch and commits the given
// files to it. Returns the branch name. Does NOT create a PR.
func (o *Orchestrator) CommitBootstrapFiles(ctx context.Context, files map[string][]byte) (string, error) {
	if o.gitMu != nil {
		o.gitMu.Lock()
		defer o.gitMu.Unlock()
	}

	branchName := fmt.Sprintf("%sinitialize-repository-%s", o.gitops.BranchPrefix, initBranchSuffix())

	if err := o.git.CreateBranch(ctx, branchName, o.gitops.BaseBranch); err != nil {
		return "", &gitStepError{step: gitStepBranch, branch: branchName, err: fmt.Errorf("creating branch %q: %w", branchName, err)}
	}
	commitMsg := fmt.Sprintf("%s initialize repository", o.gitops.CommitPrefix)
	if err := o.git.BatchCreateFiles(ctx, files, branchName, commitMsg); err != nil {
		return "", &gitStepError{step: gitStepWrite, branch: branchName, err: fmt.Errorf("writing files on branch %q: %w", branchName, err)}
	}
	return branchName, nil
}

// CreateInitPR opens a pull request for the given branch against the base
// branch. The caller is responsible for merging (or waiting for a human
// to merge).
//
// This path does NOT go through commitChanges (the bootstrap branch was
// already created by CommitBootstrapFiles), so the dashboard PR-tracker
// write is performed inline. Skipped silently when no tracker is wired.
func (o *Orchestrator) CreateInitPR(ctx context.Context, branch string) (*GitResult, error) {
	title := fmt.Sprintf("%s initialize repository", o.gitops.CommitPrefix)
	pr, err := o.git.CreatePullRequest(ctx, title, "initialize repository", branch, o.gitops.BaseBranch)
	if err != nil {
		return nil, &gitStepError{step: gitStepPR, branch: branch, err: fmt.Errorf("creating pull request: %w", err)}
	}

	if o.prTracker != nil {
		_ = o.prTracker.TrackPR(ctx, TrackedPR{
			PRID:       pr.ID,
			PRUrl:      pr.URL,
			PRBranch:   branch,
			PRTitle:    "Initialize repository",
			PRBase:     o.gitops.BaseBranch,
			Operation:  "init-repo",
			User:       prUser(ctx),
			Source:     "api",
			CreatedAt:  time.Now(),
			LastStatus: "open",
		})
	}

	return &GitResult{
		PRUrl:  pr.URL,
		PRID:   pr.ID,
		Branch: branch,
	}, nil
}

// ReadRootAppTemplate reads the engine pin (sharko-engine.yaml, at
// BootstrapRootAppPath) back from the base branch — called after the
// bootstrap PR has merged, so this reads exactly what is now in git rather
// than re-deriving it. Unlike the v3 template path there is no
// placeholder substitution step: BuildV4SeedFiles already resolved every
// value (repo URL, branch, host cluster name) when it wrote the file.
func (o *Orchestrator) ReadRootAppTemplate(ctx context.Context) ([]byte, error) {
	content, err := o.git.GetFileContent(ctx, BootstrapRootAppPath, o.gitops.BaseBranch)
	if err != nil {
		return nil, fmt.Errorf("reading engine pin at %s: %w", BootstrapRootAppPath, err)
	}
	return content, nil
}

// BootstrapArgoCD is the exported counterpart of bootstrapArgoCD.
func (o *Orchestrator) BootstrapArgoCD(ctx context.Context, rootAppYAML []byte) error {
	return o.bootstrapArgoCD(ctx, rootAppYAML)
}

// WaitForSync is the exported counterpart of waitForSync.
func (o *Orchestrator) WaitForSync(ctx context.Context, appName string, timeout time.Duration) (string, string) {
	return o.waitForSync(ctx, appName, timeout)
}

// initBranchSuffix returns a short random hex string for init branch name uniqueness.
func initBranchSuffix() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
