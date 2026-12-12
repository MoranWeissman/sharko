package gitprovider

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/go-github/v68/github"
)

// ErrFileNotFound is the canonical sentinel returned by GitProvider
// implementations when a requested path does not exist in the repository at
// the requested ref. Callers MUST detect missing-file conditions via
// errors.Is(err, gitprovider.ErrFileNotFound) rather than substring-matching
// the error message — substring matching silently masks legitimate
// auth/branch/perm errors that happen to contain the words "not found"
// or "404".
//
// Implementations should wrap the sentinel with additional context using
// fmt.Errorf("...: %w", gitprovider.ErrFileNotFound) so logs retain the path
// and provider while errors.Is still works.
var ErrFileNotFound = errors.New("file not found")

// ErrPullRequestNotFound is the canonical sentinel returned by GitProvider
// implementations from GetPullRequestStatus when the pull request no longer
// exists on the provider — e.g. the PR was deleted, or the repository was
// recreated and the old PR number is gone. It maps to a definitive HTTP 404
// ONLY. Transient/auth/server errors (network failures, 401, 403, 429, 5xx)
// MUST stay generic errors so callers keep retrying rather than discarding a
// PR that is still live but momentarily unreachable.
//
// Callers (e.g. the PR tracker) MUST detect this condition via
// errors.Is(err, gitprovider.ErrPullRequestNotFound) rather than
// substring-matching the message — substring matching on "404"/"not found"
// silently masks legitimate auth/perm errors.
//
// Implementations may wrap the sentinel with additional context using
// fmt.Errorf("...: %w", gitprovider.ErrPullRequestNotFound) so logs retain
// the PR number while errors.Is still works.
var ErrPullRequestNotFound = errors.New("pull request not found")

// PullRequest represents a pull request from any Git provider.
type PullRequest struct {
	ID           int
	Title        string
	Description  string
	Author       string
	Status       string // "open", "closed", "merged"
	SourceBranch string
	TargetBranch string
	URL          string
	CreatedAt    string
	UpdatedAt    string
	ClosedAt     string
}

// GitProvider defines the operations supported against a Git hosting service.
type GitProvider interface {
	// Read operations
	GetFileContent(ctx context.Context, path, ref string) ([]byte, error)
	ListDirectory(ctx context.Context, path, ref string) ([]string, error)
	ListPullRequests(ctx context.Context, state string) ([]PullRequest, error)
	TestConnection(ctx context.Context) error

	// Write operations
	CreateBranch(ctx context.Context, branchName, fromRef string) error
	CreateOrUpdateFile(ctx context.Context, path string, content []byte, branch, commitMessage string) error
	// BatchCreateFiles writes multiple files in a single commit.
	// Implementations that lack a native batch API may fall back to sequential calls.
	BatchCreateFiles(ctx context.Context, files map[string][]byte, branch, commitMessage string) error
	DeleteFile(ctx context.Context, path, branch, commitMessage string) error
	CreatePullRequest(ctx context.Context, title, body, head, base string) (*PullRequest, error)
	MergePullRequest(ctx context.Context, prNumber int) error
	GetPullRequestStatus(ctx context.Context, prNumber int) (string, error)
	DeleteBranch(ctx context.Context, branchName string) error
}

// BranchRevisioner is an OPTIONAL capability a GitProvider may implement:
// report the current head commit SHA of a branch. It is deliberately NOT
// part of the core GitProvider interface — adding a required method there
// would force every test fake and mock across the codebase (orchestrator,
// service, api, e2e harness — dozens of them) to grow a method they have no
// reason to implement, for a fact only the cluster reconciler's revision
// reporting (P2-C1) actually needs.
//
// A provider that does not implement this interface is simply never asked
// — the caller type-asserts and treats "does not implement it" exactly like
// "the call failed": the row shows nothing, never a guessed or stale SHA.
// GitHubProvider, AzureDevOpsProvider, and GiteaProvider all implement it
// (see their own GetBranchHeadSHA); internal/demo.MockGitProvider
// implements it too, with a fixed, obviously-fake 40-char SHA, so the demo
// walks the exact same code path production does.
type BranchRevisioner interface {
	// GetBranchHeadSHA returns the current commit SHA the named branch
	// points at. Implementations must return an error rather than a
	// guessed, cached, or stale value when they cannot answer honestly.
	GetBranchHeadSHA(ctx context.Context, branch string) (string, error)
}

// IsRateLimited reports whether err says the Git host refused the call
// because Sharko has used up its request allowance (GitHub's hourly limit or
// its "slow down" abuse limit). It reads the error TYPE go-github returns, so
// it still works when the error has been wrapped with context on the way up.
//
// Other hosts (Azure DevOps, Gitea) have no typed error for this; they are
// recognised by a 429 status in the wrapped text, which is the one thing every
// host agrees on. Callers use this to say "the host is limiting Sharko, try
// again in a moment" instead of "the connection is broken".
func IsRateLimited(err error) bool {
	if err == nil {
		return false
	}
	var rl *github.RateLimitError
	var abuse *github.AbuseRateLimitError
	if errors.As(err, &rl) || errors.As(err, &abuse) {
		return true
	}
	var ghErr *github.ErrorResponse
	if errors.As(err, &ghErr) && ghErr.Response != nil && ghErr.Response.StatusCode == http.StatusTooManyRequests {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "rate limit exceeded") || strings.Contains(low, "429 too many requests")
}

// HTTPStatusError carries the HTTP status a Git host answered with, for hosts
// whose client library does not give a typed error (Gitea). Callers sort it
// by Status, never by the words of the error.
type HTTPStatusError struct {
	Status int
	Err    error
}

func (e *HTTPStatusError) Error() string { return e.Err.Error() }
func (e *HTTPStatusError) Unwrap() error { return e.Err }

// withStatus wraps err with the HTTP status of resp, when there is one and it
// is not a success. A nil err stays nil.
func withStatus(resp *http.Response, err error) error {
	if err == nil || resp == nil || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return err
	}
	return &HTTPStatusError{Status: resp.StatusCode, Err: err}
}

// HTTPStatusOf gives the HTTP status an error carries (see HTTPStatusError),
// or 0 when it carries none.
func HTTPStatusOf(err error) int {
	var se *HTTPStatusError
	if errors.As(err, &se) {
		return se.Status
	}
	return 0
}
