package gitprovider

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"code.gitea.io/sdk/gitea"
)

// GiteaProvider implements GitProvider for Gitea repositories.
type GiteaProvider struct {
	client *gitea.Client
	owner  string
	repo   string

	// mergePollDelay is the delay between merge-poll attempts. Exported for test injection.
	mergePollDelay time.Duration
}

// NewGiteaProvider creates a new Gitea-backed GitProvider.
// The baseURL should be the scheme+host (e.g. "https://gitea.example.com");
// the SDK appends /api/v1 automatically.
// The token is used for authentication.
func NewGiteaProvider(baseURL, owner, repo, token string) (*GiteaProvider, error) {
	client, err := gitea.NewClient(baseURL, gitea.SetToken(token), gitea.SetGiteaVersion(""))
	if err != nil {
		return nil, fmt.Errorf("create gitea client: %w", err)
	}
	return &GiteaProvider{
		client:         client,
		owner:          owner,
		repo:           repo,
		mergePollDelay: 2 * time.Second, // default poll delay for merge readiness
	}, nil
}

// Compile-time assertion that GiteaProvider implements GitProvider.
var _ GitProvider = (*GiteaProvider)(nil)

// base64Encode encodes content to base64 string (required by Gitea SDK).
func base64Encode(content []byte) string {
	return base64.StdEncoding.EncodeToString(content)
}

// commitIdentityFor returns the gitea.Identity to use as both author and
// committer for a write, mirroring commitAuthorFor's GitHub behaviour
// (github.go): the attribution's explicit override when one is set (Tier 2
// happy path with a per-user PAT) is used as-is, otherwise the same
// "Sharko Bot" fallback identity GitHub falls back to. This is what makes
// tiered attribution behave the same on Gitea as it does on GitHub — before
// this, the Gitea write methods left FileOptions.Author/Committer at their
// zero value, so every Gitea commit was authored as whichever account the
// service PAT belongs to, silently dropping the per-user identity the tier
// resolver (internal/api/tiered_git.go) had already picked.
//
// Read through CommitAttribution.EffectiveAuthor so the identity here is
// the exact same (name, email) pair the Signed-off-by trailer signs off in
// ApplyToMessage below — the two must never drift, same reasoning as
// commitAuthorFor's doc comment.
func commitIdentityFor(attr CommitAttribution) gitea.Identity {
	name, email := attr.EffectiveAuthor()
	return gitea.Identity{Name: name, Email: email}
}

// ---------- Read operations ----------

// TestConnection verifies that the configured repository is accessible.
func (g *GiteaProvider) TestConnection(ctx context.Context) error {
	_, resp, err := g.client.GetRepo(g.owner, g.repo)
	if err != nil {
		return fmt.Errorf("test connection: %w", withStatus(respOf(resp), err))
	}
	if resp == nil {
		return fmt.Errorf("test connection: nil response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("test connection: unexpected status %d", resp.StatusCode)})
	}
	slog.Info("gitea connection ok", "owner", g.owner, "repo", g.repo)
	return nil
}

// GetBranchHeadSHA returns the commit SHA the named branch currently points
// at (P2-C1's BranchRevisioner capability). ctx is unused — the Gitea SDK
// (pinned v0.23.2) does not accept a context on this call, matching every
// other read method in this file.
func (g *GiteaProvider) GetBranchHeadSHA(_ context.Context, branch string) (string, error) {
	b, resp, err := g.client.GetRepoBranch(g.owner, g.repo, branch)
	if err != nil {
		return "", fmt.Errorf("get branch head sha: %w", withStatus(respOf(resp), err))
	}
	if resp != nil && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return "", (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("get branch head sha: unexpected status %d", resp.StatusCode)})
	}
	if b == nil || b.Commit == nil || b.Commit.ID == "" {
		return "", fmt.Errorf("get branch head sha: branch %q returned no commit id", branch)
	}
	return b.Commit.ID, nil
}

// GetFileContent retrieves the raw content of a single file at the given ref.
//
// When the path does not exist Gitea returns 404; the error is wrapped
// with gitprovider.ErrFileNotFound so callers can use errors.Is to detect the
// missing-file case (review finding H2).
func (g *GiteaProvider) GetFileContent(ctx context.Context, filePath, ref string) ([]byte, error) {
	content, resp, err := g.client.GetFile(g.owner, g.repo, ref, filePath)
	if err != nil {
		if resp != nil && resp.StatusCode == 404 {
			return nil, fmt.Errorf("get file content: path %q at ref %q: %w", filePath, ref, ErrFileNotFound)
		}
		// Gitea 1.22 answers a raw read on a repo with no commits with
		// 500 "no open git repo", not 404. Never match the words: ask the
		// repo whether it is empty. An empty repo has no file; anything
		// else keeps the original error so a real 500 still shows.
		if resp != nil && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
			if repo, _, repoErr := g.client.GetRepo(g.owner, g.repo); repoErr == nil && repo != nil && repo.Empty {
				return nil, fmt.Errorf("get file content: path %q at ref %q: the repository has no commits yet: %w", filePath, ref, ErrFileNotFound)
			}
		}
		return nil, fmt.Errorf("get file content: %w", withStatus(respOf(resp), err))
	}
	if resp == nil {
		return nil, fmt.Errorf("get file content: nil response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("get file content: unexpected status %d", resp.StatusCode)})
	}
	// Gitea 1.22 answers 200 with the body `[]` (an empty directory
	// listing) instead of 404 when the repo has no commits yet, or when the
	// path is not there. Handing that back as the file's content made an
	// empty repo look like a repo with a file in it, and the caller never
	// saw "file not found". A real file can also hold just `[]`, so ask the
	// JSON contents API what is at the path before deciding.
	if bytes.Equal(bytes.TrimSpace(content), []byte("[]")) {
		real, checkErr := g.isRealFile(ctx, filePath, ref)
		if checkErr != nil {
			return nil, fmt.Errorf("get file content: path %q at ref %q: could not check what is there: %w", filePath, ref, checkErr)
		}
		if !real {
			return nil, fmt.Errorf("get file content: path %q at ref %q: %w", filePath, ref, ErrFileNotFound)
		}
	}
	slog.Info("gitea file fetched", "path", filePath, "ref", ref, "size", len(content))
	return content, nil
}

// isRealFile reports whether filePath at ref is a file Gitea can describe.
// An empty repo, a missing path and a directory answer false. A check that
// fails for another reason (network, rate limit) is an error, never "not
// there": the caller could otherwise create the file again over a real
// one that holds `[]` (EP3 dry run round R, R13). The Gitea SDK takes no
// context, so ctx is checked before each call.
func (g *GiteaProvider) isRealFile(ctx context.Context, filePath, ref string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	repo, resp, err := g.client.GetRepo(g.owner, g.repo)
	if err != nil {
		return false, fmt.Errorf("read the repo: %w", withStatus(respOf(resp), err))
	}
	if repo != nil && repo.Empty {
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	cr, resp, err := g.client.GetContents(g.owner, g.repo, ref, filePath)
	if err != nil {
		switch {
		case resp != nil && resp.StatusCode == http.StatusNotFound:
			return false, nil
		case resp != nil && resp.StatusCode == http.StatusOK:
			// A 200 the SDK cannot read as one file is a directory
			// listing: the path is a directory.
			return false, nil
		default:
			return false, fmt.Errorf("read what is at the path: %w", withStatus(respOf(resp), err))
		}
	}
	return cr != nil && cr.Type == "file", nil
}

// ListDirectory returns the names of entries in a directory at the given ref.
//
// When the directory does not exist at all Gitea returns 404, the same as
// GetFileContent does for a missing file. That is wrapped with
// gitprovider.ErrFileNotFound so callers can use errors.Is to tell "nothing
// here" apart from a genuine listing failure (task #147 acceptance-walk
// finding).
func (g *GiteaProvider) ListDirectory(ctx context.Context, dirPath, ref string) ([]string, error) {
	contents, resp, err := g.client.ListContents(g.owner, g.repo, ref, dirPath)
	if err != nil {
		if resp != nil && resp.StatusCode == 404 {
			return nil, fmt.Errorf("list directory: path %q at ref %q: %w", dirPath, ref, ErrFileNotFound)
		}
		return nil, fmt.Errorf("list directory: %w", withStatus(respOf(resp), err))
	}
	if resp == nil {
		return nil, fmt.Errorf("list directory: nil response")
	}
	if resp.StatusCode == 404 {
		return nil, fmt.Errorf("list directory: path %q at ref %q: %w", dirPath, ref, ErrFileNotFound)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("list directory: unexpected status %d", resp.StatusCode)})
	}

	names := make([]string, 0, len(contents))
	for _, entry := range contents {
		// Return just the basename, consistent with GitHub and AzureDevOps providers.
		names = append(names, path.Base(entry.Path))
	}
	return names, nil
}

// ListPullRequests returns pull requests filtered by state ("open", "closed", or "all").
func (g *GiteaProvider) ListPullRequests(ctx context.Context, state string) ([]PullRequest, error) {
	// Map generic state to Gitea StateType.
	var giteaState gitea.StateType
	switch state {
	case "open":
		giteaState = gitea.StateOpen
	case "closed":
		giteaState = gitea.StateClosed
	case "all":
		giteaState = gitea.StateAll
	default:
		slog.Warn("gitea: unknown PR state, defaulting to 'all'", "state", state)
		giteaState = gitea.StateAll
	}

	opt := gitea.ListPullRequestsOptions{
		State: giteaState,
	}

	prs, resp, err := g.client.ListRepoPullRequests(g.owner, g.repo, opt)
	if err != nil {
		return nil, fmt.Errorf("list pull requests: %w", withStatus(respOf(resp), err))
	}
	if resp == nil {
		return nil, fmt.Errorf("list pull requests: nil response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("list pull requests: unexpected status %d", resp.StatusCode)})
	}

	result := make([]PullRequest, 0, len(prs))
	for _, p := range prs {
		// Map Gitea PullRequest to the interface PullRequest.
		pr := PullRequest{
			ID:           int(p.Index), // Use Index (the PR number) as ID
			Title:        p.Title,
			Description:  p.Body,
			Author:       "", // Will be set below if Poster is not nil
			SourceBranch: "",
			TargetBranch: "",
			URL:          p.HTMLURL,
			CreatedAt:    "",
			UpdatedAt:    "",
			ClosedAt:     "",
		}

		// Gitea reports merged PRs with State "closed" — merged-ness lives
		// in the separate HasMerged/Merged fields. Without this, a merged
		// PR maps to Status "closed" and the Merged PRs panel (which
		// filters on Status == "merged") stays empty forever, even though
		// the PR really is merged. Mirror the GitHub provider's vocabulary:
		// "merged", "closed", "open".
		switch {
		case p.HasMerged:
			pr.Status = "merged"
		case p.State == gitea.StateClosed:
			pr.Status = "closed"
		default:
			pr.Status = "open"
		}

		if p.Poster != nil {
			pr.Author = p.Poster.UserName // Gitea SDK User struct field
		}
		if p.Base != nil {
			pr.TargetBranch = p.Base.Ref
		}
		if p.Head != nil {
			pr.SourceBranch = p.Head.Ref
		}
		if p.Created != nil {
			pr.CreatedAt = p.Created.String()
		}
		if p.Updated != nil {
			pr.UpdatedAt = p.Updated.String()
		}
		if p.Closed != nil {
			pr.ClosedAt = p.Closed.String()
		}
		// Prefer Merged over Closed for the surfaced timestamp on merged
		// PRs — same value in practice but semantically what the UI labels
		// render ("Merged …"). Done after the Closed check so it wins when
		// both are populated.
		if p.Merged != nil {
			pr.ClosedAt = p.Merged.String()
		}

		result = append(result, pr)
	}

	return result, nil
}

// ---------- Write operations ----------

// isGiteaEmptyRepo reports whether err says the repository exists but has no
// commit yet. Gitea 1.22 answers branch calls on such a repo with the text
// "Git Repository is empty." (status 404 on 1.22, 409 on some other versions),
// and the SDK puts that text in the error. Matching on the text keeps this
// from firing on a normal missing-branch error.
func isGiteaEmptyRepo(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "repository is empty")
}

// initEmptyRepo gives an empty Gitea repository its first commit: a README
// written through the contents API on the base branch. Gitea creates the
// branch with that first commit, like the GitHub provider's initEmptyRepo.
func (g *GiteaProvider) initEmptyRepo(ctx context.Context, branchName string) error {
	attr := FromContext(ctx)
	identity := commitIdentityFor(attr)
	opt := gitea.CreateFileOptions{
		FileOptions: gitea.FileOptions{
			Message:    attr.ApplyToMessage("Initial commit"),
			BranchName: branchName,
			Author:     identity,
			Committer:  identity,
		},
		Content: base64Encode([]byte("# Sharko Addons Repository\n\nManaged by [Sharko](https://github.com/MoranWeissman/sharko).\n")),
	}
	_, resp, err := g.client.CreateFile(g.owner, g.repo, "README.md", opt)
	if err != nil {
		return fmt.Errorf("creating initial commit: %w", withStatus(respOf(resp), err))
	}
	if resp == nil {
		return fmt.Errorf("creating initial commit: nil response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("creating initial commit: unexpected status %d", resp.StatusCode)})
	}
	return nil
}

// CreateBranch creates a new branch from the given ref. If the repository is
// empty (no commit yet), it first writes a README on fromRef, then creates the
// branch from that commit, so the first-run Set Up works on a brand-new repo.
func (g *GiteaProvider) CreateBranch(ctx context.Context, branchName, fromRef string) error {
	opt := gitea.CreateBranchOption{
		BranchName:    branchName,
		OldBranchName: fromRef,
	}
	_, resp, err := g.client.CreateBranch(g.owner, g.repo, opt)
	if err != nil && isGiteaEmptyRepo(err) {
		slog.Info("gitea repo is empty, creating the first commit", "branch", fromRef)
		if initErr := g.initEmptyRepo(ctx, fromRef); initErr != nil {
			return fmt.Errorf("create branch: init empty repo: %w", initErr)
		}
		_, resp, err = g.client.CreateBranch(g.owner, g.repo, opt)
	}
	if err != nil {
		return fmt.Errorf("create branch: %w", withStatus(respOf(resp), err))
	}
	if resp == nil {
		return fmt.Errorf("create branch: nil response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("create branch: unexpected status %d", resp.StatusCode)})
	}
	slog.Info("gitea branch created", "branch", branchName, "from", fromRef)
	return nil
}

// CreateOrUpdateFile creates a new file or updates an existing one on the given branch.
// It automatically decides between create and update by first checking if the file exists.
func (g *GiteaProvider) CreateOrUpdateFile(ctx context.Context, filePath string, content []byte, branch, commitMessage string) error {
	// First, check if the file exists to decide between create and update.
	existing, resp, err := g.client.GetContents(g.owner, g.repo, branch, filePath)
	if err != nil {
		// If 404, the file doesn't exist — use CreateFile.
		if resp != nil && resp.StatusCode == 404 {
			return g.createFile(ctx, filePath, content, branch, commitMessage)
		}
		return fmt.Errorf("create or update file: check existence: %w", withStatus(respOf(resp), err))
	}
	// File exists — use UpdateFile with the existing SHA.
	if existing == nil {
		return fmt.Errorf("create or update file: path %q is not a file", filePath)
	}
	return g.updateFile(ctx, filePath, content, branch, commitMessage, existing.SHA)
}

// createFile creates a new file using the Gitea SDK CreateFile.
func (g *GiteaProvider) createFile(ctx context.Context, filePath string, content []byte, branch, commitMessage string) error {
	encoded := base64Encode(content)
	attr := FromContext(ctx)
	identity := commitIdentityFor(attr)
	opt := gitea.CreateFileOptions{
		FileOptions: gitea.FileOptions{
			Message:    attr.ApplyToMessage(commitMessage),
			BranchName: branch,
			Author:     identity,
			Committer:  identity,
		},
		Content: encoded,
	}
	_, resp, err := g.client.CreateFile(g.owner, g.repo, filePath, opt)
	if err != nil {
		return fmt.Errorf("create file: %w", withStatus(respOf(resp), err))
	}
	if resp == nil {
		return fmt.Errorf("create file: nil response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("create file: unexpected status %d", resp.StatusCode)})
	}
	slog.Info("gitea file created", "path", filePath, "branch", branch)
	return nil
}

// updateFile updates an existing file using the Gitea SDK UpdateFile.
func (g *GiteaProvider) updateFile(ctx context.Context, filePath string, content []byte, branch, commitMessage, sha string) error {
	encoded := base64Encode(content)
	attr := FromContext(ctx)
	identity := commitIdentityFor(attr)
	opt := gitea.UpdateFileOptions{
		FileOptions: gitea.FileOptions{
			Message:    attr.ApplyToMessage(commitMessage),
			BranchName: branch,
			Author:     identity,
			Committer:  identity,
		},
		SHA:     sha,
		Content: encoded,
	}
	_, resp, err := g.client.UpdateFile(g.owner, g.repo, filePath, opt)
	if err != nil {
		return fmt.Errorf("update file: %w", withStatus(respOf(resp), err))
	}
	if resp == nil {
		return fmt.Errorf("update file: nil response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("update file: unexpected status %d", resp.StatusCode)})
	}
	slog.Info("gitea file updated", "path", filePath, "branch", branch)
	return nil
}

// BatchCreateFiles writes multiple files in a single commit.
// Gitea lacks a native batch API, so this falls back to sequential CreateOrUpdateFile calls
// (one commit per file). The interface contract explicitly permits this.
func (g *GiteaProvider) BatchCreateFiles(ctx context.Context, files map[string][]byte, branch, commitMessage string) error {
	for filePath, content := range files {
		if err := g.CreateOrUpdateFile(ctx, filePath, content, branch, commitMessage); err != nil {
			return err
		}
	}
	slog.Info("gitea batch files written", "count", len(files), "branch", branch)
	return nil
}

// DeleteFile removes a file from the given branch.
func (g *GiteaProvider) DeleteFile(ctx context.Context, filePath, branch, commitMessage string) error {
	// Fetch the current file to get its SHA (required by Gitea).
	existing, resp, err := g.client.GetContents(g.owner, g.repo, branch, filePath)
	if err != nil {
		// If 404, the file doesn't exist. Match github_write.go semantics: error on missing file.
		if resp != nil && resp.StatusCode == 404 {
			return fmt.Errorf("delete file: file %q not found on branch %q", filePath, branch)
		}
		return fmt.Errorf("delete file: get SHA: %w", withStatus(respOf(resp), err))
	}
	if existing == nil {
		return fmt.Errorf("delete file: path %q is not a file", filePath)
	}

	attr := FromContext(ctx)
	identity := commitIdentityFor(attr)
	opt := gitea.DeleteFileOptions{
		FileOptions: gitea.FileOptions{
			Message:    attr.ApplyToMessage(commitMessage),
			BranchName: branch,
			Author:     identity,
			Committer:  identity,
		},
		SHA: existing.SHA,
	}
	resp, err = g.client.DeleteFile(g.owner, g.repo, filePath, opt)
	if err != nil {
		return fmt.Errorf("delete file: %w", withStatus(respOf(resp), err))
	}
	if resp == nil {
		return fmt.Errorf("delete file: nil response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("delete file: unexpected status %d", resp.StatusCode)})
	}
	slog.Info("gitea file deleted", "path", filePath, "branch", branch)
	return nil
}

// CreatePullRequest opens a new pull request.
func (g *GiteaProvider) CreatePullRequest(ctx context.Context, title, body, head, base string) (*PullRequest, error) {
	opt := gitea.CreatePullRequestOption{
		Title: title,
		Body:  body,
		Head:  head,
		Base:  base,
	}
	pr, resp, err := g.client.CreatePullRequest(g.owner, g.repo, opt)
	if err != nil {
		return nil, fmt.Errorf("create pull request: %w", withStatus(respOf(resp), err))
	}
	if resp == nil {
		return nil, fmt.Errorf("create pull request: nil response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("create pull request: unexpected status %d", resp.StatusCode)})
	}

	result := &PullRequest{
		ID:           int(pr.Index),
		Title:        pr.Title,
		Description:  pr.Body,
		Status:       "open",
		SourceBranch: head,
		TargetBranch: base,
		URL:          pr.HTMLURL,
	}
	if pr.Poster != nil {
		result.Author = pr.Poster.UserName
	}
	if pr.Created != nil {
		result.CreatedAt = pr.Created.Format("2006-01-02T15:04:05Z")
	}

	slog.Info("gitea pull request created", "number", result.ID, "url", result.URL)
	return result, nil
}

// MergePullRequest merges an open pull request by number.
//
// Gitea computes PR mergeability asynchronously after PR creation. Attempting to
// merge immediately can return HTTP 405 (method not allowed) if the mergeable
// field is still being calculated. This method polls the PR's mergeable state and
// retries the merge attempt until success, the PR is already merged (idempotent),
// or attempts are exhausted.
func (g *GiteaProvider) MergePullRequest(ctx context.Context, prNumber int) error {
	const maxAttempts = 10
	opt := gitea.MergePullRequestOption{
		Style: gitea.MergeStyleMerge,
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		// Check context cancellation before each attempt.
		if ctx.Err() != nil {
			return ctx.Err()
		}

		// Poll the PR's current state to check if it's already merged or is mergeable.
		pr, resp, err := g.client.GetPullRequest(g.owner, g.repo, int64(prNumber))
		if err != nil {
			// 404 = PR was deleted or never existed → wrap with sentinel for errors.Is.
			if resp != nil && resp.StatusCode == 404 {
				return fmt.Errorf("merge pull request #%d: %w", prNumber, ErrPullRequestNotFound)
			}
			// Other errors (auth, transient network) → retry unless attempts exhausted.
			if attempt == maxAttempts {
				return fmt.Errorf("merge pull request #%d: get PR failed after %d attempts: %w", prNumber, maxAttempts, withStatus(respOf(resp), err))
			}
			slog.Warn("gitea merge: get PR failed, retrying", "number", prNumber, "attempt", attempt, "error", err)
			time.Sleep(g.mergePollDelay)
			continue
		}
		if resp == nil {
			return fmt.Errorf("merge pull request: nil response from GetPullRequest")
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			// Non-success status on GET (not 404, already handled) — likely transient.
			if attempt == maxAttempts {
				return fmt.Errorf("merge pull request: get PR returned status %d after %d attempts", resp.StatusCode, maxAttempts)
			}
			slog.Warn("gitea merge: get PR returned non-2xx, retrying", "number", prNumber, "status", resp.StatusCode, "attempt", attempt)
			time.Sleep(g.mergePollDelay)
			continue
		}

		// If already merged, return success (idempotent).
		if pr.HasMerged {
			slog.Info("gitea pull request already merged", "number", prNumber)
			return nil
		}

		// If not yet mergeable, retry.
		if !pr.Mergeable {
			if attempt == maxAttempts {
				return fmt.Errorf("merge pull request #%d: still not mergeable after %d attempts", prNumber, maxAttempts)
			}
			slog.Info("gitea pull request not yet mergeable, retrying", "number", prNumber, "attempt", attempt)
			time.Sleep(g.mergePollDelay)
			continue
		}

		// PR is mergeable → attempt the merge.
		_, mergeResp, mergeErr := g.client.MergePullRequest(g.owner, g.repo, int64(prNumber), opt)
		if mergeErr != nil {
			// On 404 for the merge call itself (PR vanished mid-flight) → wrap sentinel.
			if mergeResp != nil && mergeResp.StatusCode == 404 {
				return fmt.Errorf("merge pull request #%d: %w", prNumber, ErrPullRequestNotFound)
			}
			// On 405 (still not ready, despite mergeable=true race) → retry.
			if mergeResp != nil && mergeResp.StatusCode == 405 {
				if attempt == maxAttempts {
					return fmt.Errorf("merge pull request #%d: still not ready (status 405) after %d attempts", prNumber, maxAttempts)
				}
				slog.Warn("gitea merge: 405 not ready, retrying", "number", prNumber, "attempt", attempt)
				time.Sleep(g.mergePollDelay)
				continue
			}
			// Other hard errors (401/403 auth, 409 conflict that won't resolve) → fail immediately.
			return fmt.Errorf("merge pull request #%d: %w", prNumber, mergeErr)
		}
		if mergeResp == nil {
			return fmt.Errorf("merge pull request: nil response from MergePullRequest")
		}
		if mergeResp.StatusCode < 200 || mergeResp.StatusCode >= 300 {
			// Non-success from merge call — treat 405 specially.
			if mergeResp.StatusCode == 405 {
				if attempt == maxAttempts {
					return fmt.Errorf("merge pull request #%d: still not ready (status 405) after %d attempts", prNumber, maxAttempts)
				}
				slog.Warn("gitea merge: 405 not ready, retrying", "number", prNumber, "attempt", attempt)
				time.Sleep(g.mergePollDelay)
				continue
			}
			// Other non-2xx → fail immediately (hard error).
			return (&HTTPStatusError{Status: mergeResp.StatusCode, Err: fmt.Errorf("merge pull request: unexpected status %d", mergeResp.StatusCode)})
		}

		// Success!
		slog.Info("gitea pull request merged", "number", prNumber, "attempt", attempt)
		return nil
	}

	// Should not reach here (loop always returns or continues), but guard against logic errors.
	return fmt.Errorf("merge pull request #%d: exhausted %d attempts", prNumber, maxAttempts)
}

// GetPullRequestStatus returns the status of a pull request: "open", "merged", or "closed".
//
// When Gitea returns HTTP 404 the pull request no longer exists (it was deleted,
// or the repository was recreated and the old PR number is gone). In that case
// the error is wrapped with gitprovider.ErrPullRequestNotFound so callers can use
// errors.Is to distinguish a definitively-gone PR from a transient/auth failure.
// Only a 404 maps to the sentinel — every other error stays generic so the caller
// keeps retrying.
func (g *GiteaProvider) GetPullRequestStatus(ctx context.Context, prNumber int) (string, error) {
	pr, resp, err := g.client.GetPullRequest(g.owner, g.repo, int64(prNumber))
	if err != nil {
		if resp != nil && resp.StatusCode == 404 {
			return "", fmt.Errorf("get pull request #%d: %w", prNumber, ErrPullRequestNotFound)
		}
		return "", fmt.Errorf("get pull request #%d: %w", prNumber, withStatus(respOf(resp), err))
	}
	if resp == nil {
		return "", fmt.Errorf("get pull request: nil response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("get pull request: unexpected status %d", resp.StatusCode)})
	}

	// Match GitHub + AzureDevOps vocabulary: "merged", "closed", "open".
	if pr.HasMerged {
		return "merged", nil
	}
	if pr.State == gitea.StateClosed {
		return "closed", nil
	}
	return "open", nil
}

// DeleteBranch removes a branch by name.
func (g *GiteaProvider) DeleteBranch(ctx context.Context, branchName string) error {
	_, resp, err := g.client.DeleteRepoBranch(g.owner, g.repo, branchName)
	if err != nil {
		return fmt.Errorf("delete branch %q: %w", branchName, withStatus(respOf(resp), err))
	}
	if resp == nil {
		return fmt.Errorf("delete branch: nil response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return (&HTTPStatusError{Status: resp.StatusCode, Err: fmt.Errorf("delete branch: unexpected status %d", resp.StatusCode)})
	}
	slog.Info("gitea branch deleted", "branch", branchName)
	return nil
}

// respOf gives the plain HTTP response inside a Gitea SDK response, or nil.
func respOf(r *gitea.Response) *http.Response {
	if r == nil {
		return nil
	}
	return r.Response
}
