package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/google/go-github/v68/github"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/MoranWeissman/sharko/internal/argocd"
	"github.com/MoranWeissman/sharko/internal/argosecrets"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/gitops"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/remoteclient"
	"github.com/MoranWeissman/sharko/internal/verify"
)

// answer_errors.go — what goes in an answer's error field when a step fails
// (LO L3, the PRE-SV-2 and PRE-CL-4 rule for the rest of the orchestrator).
//
// Before, the error field of a register, remove, un-adopt, adopt or add-on
// answer carried the Go error's own words: whatever the Git host, Kubernetes,
// ArgoCD or the cluster said, wrapped in Sharko's step names. Those words can
// quote a file, a Secret, a request body, or an address. The server log never
// had them (the log handler keeps only the error's type), so the answer was
// the one place they still showed up.
//
// Now the field says, in Sharko's own words, which step failed and what kind
// of failure it was. The kind is read from the error's TYPE (a Git host
// status, a Kubernetes reason, a context deadline), never from its words. The
// useful facts stay: the file, the branch, the cluster, "not there", "not
// allowed". The error itself goes to the server log, on a line that carries
// the request id.
//
// The error types below keep the Error() text the code had before, so the
// log, errors.Is and every other caller see the same error. They only mark
// which step it came from.

// ── what kind of failure the Git host gave ─────────────────────────────

// The reason sentences for a failed Git step. Exported so tests pin them by
// exact text.
const (
	GitHostRateLimitedReason   = "The Git host says Sharko has asked too often. Wait a minute or two, then try again."
	GitHostTokenRejectedReason = "The Git host did not accept Sharko's Git token. Check the Git token in Settings."
	GitHostNotAllowedReason    = "The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."
	GitHostNotThereReason      = "The Git host says the repository, branch or file is not there."
	GitHostCannotMergeReason   = "The Git host says the pull request cannot be merged yet, for example because a required check has not passed or a review is needed."
	GitHostConflictReason      = "The Git host says something else changed the same files at the same time."
	GitHostTimeoutReason       = "The Git host did not answer in time."
	GitHostUnreachableReason   = "Sharko could not reach the Git host."
	GitHostTLSReason           = "Sharko could not make a secure connection to the Git host."
	// ServerLogHasMoreReason is the reason when the error's type says
	// nothing Sharko can put in plain words.
	ServerLogHasMoreReason = "The server log has more detail."
)

// gitHostReason picks the reason sentence for a failed Git call. merge says
// the call was the merge, where a 405 means the pull request is not ready.
// It never reads err.Error(); verify.ClassifyError reads the words only to
// pick one of its fixed codes, and echoes none of them.
func gitHostReason(err error, merge bool) string {
	if gitprovider.IsRateLimited(err) {
		return GitHostRateLimitedReason
	}
	var ghErr *github.ErrorResponse
	if errors.As(err, &ghErr) && ghErr.Response != nil {
		switch ghErr.Response.StatusCode {
		case http.StatusUnauthorized:
			return GitHostTokenRejectedReason
		case http.StatusForbidden:
			return GitHostNotAllowedReason
		case http.StatusNotFound:
			return GitHostNotThereReason
		case http.StatusMethodNotAllowed:
			if merge {
				return GitHostCannotMergeReason
			}
		case http.StatusConflict:
			return GitHostConflictReason
		}
	}
	if errors.Is(err, gitprovider.ErrFileNotFound) || errors.Is(err, gitprovider.ErrPullRequestNotFound) {
		return GitHostNotThereReason
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return GitHostTimeoutReason
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return GitHostTimeoutReason
	}
	switch verify.ClassifyError(err) {
	case verify.ERR_AUTH:
		return GitHostTokenRejectedReason
	case verify.ERR_RBAC:
		return GitHostNotAllowedReason
	case verify.ERR_TIMEOUT:
		return GitHostTimeoutReason
	case verify.ERR_NETWORK:
		return GitHostUnreachableReason
	case verify.ERR_TLS:
		return GitHostTLSReason
	}
	return ServerLogHasMoreReason
}

// ── which Git step failed ──────────────────────────────────────────────

type gitStep int

const (
	gitStepBranch gitStep = iota + 1
	gitStepWrite
	gitStepDelete
	gitStepPR
)

// gitStepError is a failed step of commitChangesWithMeta before a pull
// request existed. Its text is the wrapped error's, as before.
type gitStepError struct {
	step   gitStep
	branch string
	path   string
	err    error
}

func (e *gitStepError) Error() string { return e.err.Error() }
func (e *gitStepError) Unwrap() error { return e.err }

// gitReadError is a file Sharko had to read before it rewrote it, and could
// not (readFileForRewrite). Its text is the wrapped error's, as before.
type gitReadError struct {
	path   string
	branch string
	err    error
}

func (e *gitReadError) Error() string { return e.err.Error() }
func (e *gitReadError) Unwrap() error { return e.err }

// GitAutoMergeFailedError is the error field when Sharko opened the pull
// request but the merge it tried at once did not go through. Exported so
// tests pin it by exact text.
func GitAutoMergeFailedError(reason string) string {
	return "Sharko opened the pull request, but the Git host did not merge it. " + reason
}

// GitCreateBranchFailedError and the three below are the error field when a
// Git step failed before any pull request was open. Exported so tests pin
// them by exact text.
func GitCreateBranchFailedError(branch, reason string) string {
	return fmt.Sprintf("Sharko could not create the branch %s in Git, so it opened no pull request. %s", branch, reason)
}

// GitWriteFilesFailedError: see GitCreateBranchFailedError.
func GitWriteFilesFailedError(branch, reason string) string {
	return fmt.Sprintf("Sharko could not write the changed files on the branch %s in Git, so it opened no pull request. %s", branch, reason)
}

// GitDeleteFileFailedError: see GitCreateBranchFailedError.
func GitDeleteFileFailedError(path, branch, reason string) string {
	return fmt.Sprintf("Sharko could not delete %s on the branch %s in Git, so it opened no pull request. %s", path, branch, reason)
}

// GitOpenPRFailedError: see GitCreateBranchFailedError.
func GitOpenPRFailedError(branch, reason string) string {
	return fmt.Sprintf("Sharko could not open the pull request from the branch %s in Git. %s", branch, reason)
}

// GitReadForRewriteFailedError is the error field when Sharko could not read
// a file it was about to change and write back. Exported so tests pin it.
func GitReadForRewriteFailedError(path, branch, reason string) string {
	return fmt.Sprintf("Sharko could not read %s from %s, so it stopped instead of rewriting that file from scratch and losing whatever is in it. %s", path, branchPhrase(branch), reason)
}

// RegisterPreviewReadFailedError is the error field of a register dry run
// that could not read the cluster list. Exported so tests pin it.
func RegisterPreviewReadFailedError(path, branch, cluster, reason string) string {
	return fmt.Sprintf("Sharko could not read %s from %s, so it could not show what registering cluster %s would change. %s", path, branchPhrase(branch), cluster, reason)
}

// branchPhrase names the branch Sharko read from. With no branch set, Git
// reads the repository's default branch, and the sentence says so instead
// of "the  branch".
func branchPhrase(branch string) string {
	if branch == "" {
		return "the repository's default branch"
	}
	return "the " + branch + " branch"
}

// GitChangeFailedError is the error field for a failed Git change that is
// none of the steps above.
func GitChangeFailedError(reason string) string {
	return "Sharko could not make the change in Git. " + reason
}

// GitErrorSentence is the error field for a failed Git change: a failed
// step of commitChangesWithMeta, a failed read before a rewrite, or a pull
// request Sharko opened but could not merge, record or mark. It never reads
// err.Error(). Exported for the API layer.
func GitErrorSentence(err error) string {
	if err == nil {
		return ""
	}
	if credsafe.Is(err) {
		return credsafe.Sentence(err)
	}
	switch {
	case errors.Is(err, ErrPRNotRecorded):
		return ErrPRNotRecorded.Error()
	case errors.Is(err, ErrMarkNotWritten):
		return ErrMarkNotWritten.Error()
	case errors.Is(err, ErrAutoMergeFailed):
		return GitAutoMergeFailedError(gitHostReason(err, true))
	}
	var step *gitStepError
	if errors.As(err, &step) {
		reason := gitHostReason(step.err, false)
		switch step.step {
		case gitStepBranch:
			return GitCreateBranchFailedError(step.branch, reason)
		case gitStepWrite:
			return GitWriteFilesFailedError(step.branch, reason)
		case gitStepDelete:
			return GitDeleteFileFailedError(step.path, step.branch, reason)
		case gitStepPR:
			return GitOpenPRFailedError(step.branch, reason)
		}
	}
	var read *gitReadError
	if errors.As(err, &read) {
		return GitReadForRewriteFailedError(read.path, read.branch, gitHostReason(read.err, false))
	}
	return GitChangeFailedError(gitHostReason(err, false))
}

// ── reading the cluster's ArgoCD connection ────────────────────────────

// What an answer says when Sharko could not READ the cluster's ArgoCD
// connection (the write side is in adopt_write_error.go). Exported so tests
// pin them by exact text.
const (
	ConnectionReadNotAllowedError = "Kubernetes did not let Sharko read the cluster's ArgoCD connection. Check that Sharko is allowed to read Secrets in the ArgoCD namespace."
	ConnectionReadTimeoutError    = "Kubernetes did not answer in time when Sharko tried to read the cluster's ArgoCD connection."
	ConnectionReadFailedError     = "Sharko could not read the cluster's ArgoCD connection. The server log has the error Kubernetes gave."
)

// connectionReadFailed marks a failed read of the cluster's ArgoCD
// connection. Its text is the wrapped error's, as before.
type connectionReadFailed struct{ err error }

func (e *connectionReadFailed) Error() string { return e.err.Error() }
func (e *connectionReadFailed) Unwrap() error { return e.err }

// connectionReadError picks the sentence for a failed read of the cluster's
// ArgoCD connection. It never reads err.Error().
func connectionReadError(err error) string {
	switch {
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return ConnectionReadNotAllowedError
	case apierrors.IsTimeout(err), apierrors.IsServerTimeout(err), errors.Is(err, context.DeadlineExceeded):
		return ConnectionReadTimeoutError
	default:
		return ConnectionReadFailedError
	}
}

// ConnectionReadErrorSentence is connectionReadError for the API layer: the
// takeover checks answer with it when the cluster's ArgoCD connection could
// not be read. It never reads err.Error().
func ConnectionReadErrorSentence(err error) string {
	return connectionReadError(err)
}

// keepMarkError is the error field when the keep mark could not go on the
// cluster's ArgoCD connection before a removal or un-adopt pull request.
func keepMarkError(err error) string {
	var other *OtherRemovalWaitingError
	if errors.As(err, &other) {
		return other.Error()
	}
	var read *connectionReadFailed
	if errors.As(err, &read) {
		return connectionReadError(err)
	}
	return connectionWriteError(err)
}

// ── errors whose words are Sharko's own ────────────────────────────────

// ownWordsError carries a sentence Sharko wrote itself, with no other
// error's words inside it, so it may go in an answer as it is.
type ownWordsError struct{ msg string }

func (e *ownWordsError) Error() string { return e.msg }

// ── calls to the cluster itself ────────────────────────────────────────

// The reason sentences for a failed call to the cluster. Exported so tests
// pin them by exact text.
const (
	ClusterRejectedCredentialsReason = "The cluster did not accept Sharko's credentials."
	ClusterNotAllowedReason          = "The cluster did not let Sharko's credentials do this."
	ClusterUnreachableReason         = "Sharko could not reach the cluster."
	ClusterTLSReason                 = "Sharko could not make a secure connection to the cluster."
	ClusterTimeoutReason             = "The cluster did not answer in time."
	ClusterAWSLoginReason            = "Sharko could not get an AWS login for the cluster."
)

// clusterReason picks the reason sentence for a failed call to the
// cluster, from verify's fixed codes.
func clusterReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return ClusterTimeoutReason
	}
	switch verify.ClassifyError(err) {
	case verify.ERR_AUTH:
		return ClusterRejectedCredentialsReason
	case verify.ERR_RBAC:
		return ClusterNotAllowedReason
	case verify.ERR_NETWORK:
		return ClusterUnreachableReason
	case verify.ERR_TLS:
		return ClusterTLSReason
	case verify.ERR_TIMEOUT:
		return ClusterTimeoutReason
	case verify.ERR_AWS_STS, verify.ERR_AWS_ASSUME:
		return ClusterAWSLoginReason
	}
	return ServerLogHasMoreReason
}

// remoteConnectError is a failed connection to the cluster with the
// credentials Sharko has. Its text is the wrapped error's, as before.
type remoteConnectError struct{ err error }

func (e *remoteConnectError) Error() string { return e.err.Error() }
func (e *remoteConnectError) Unwrap() error { return e.err }

// remoteSecretDeleteError is one addon secret Sharko could not remove from
// the cluster. Its text is the wrapped error's, as before.
type remoteSecretDeleteError struct {
	namespace string
	name      string
	err       error
}

func (e *remoteSecretDeleteError) Error() string { return e.err.Error() }
func (e *remoteSecretDeleteError) Unwrap() error { return e.err }

// errNoClusterCredentials is Sharko's own error when the credentials lookup
// came back with nothing and no error.
var errNoClusterCredentials = errors.New("no credentials found")

// ClusterConnectFailedError and the sentences below are the error field for
// a failed call to the cluster. Exported so tests pin them by exact text.
func ClusterConnectFailedError(reason string) string {
	return "Sharko could not connect to the cluster with the credentials it has. " + reason
}

// ClusterSecretsNotRemovedError: see ClusterConnectFailedError. secrets are
// "namespace/name" pairs.
func ClusterSecretsNotRemovedError(secrets []string, reason string) string {
	return fmt.Sprintf("Sharko could not remove the addon secrets %s from the cluster. %s", strings.Join(secrets, ", "), reason)
}

// ClusterNoCredentialsError: see ClusterConnectFailedError.
const ClusterNoCredentialsError = "Sharko found no credentials for the cluster, so it could not reach it."

// ClusterCredentialsFailedError: see ClusterConnectFailedError.
const ClusterCredentialsFailedError = "Sharko could not get the cluster's credentials, so it could not reach it. The server log has more detail."

// ClusterCallFailedError: see ClusterConnectFailedError.
func ClusterCallFailedError(reason string) string {
	return "Sharko could not finish the change on the cluster. " + reason
}

// clusterCallError is the error field for a failed call to the cluster:
// connecting to it, or removing addon secrets from it. It never reads
// err.Error().
func clusterCallError(err error) string {
	if err == nil {
		return ""
	}
	if credsafe.Is(err) {
		return credsafe.Sentence(err)
	}
	if errors.Is(err, remoteclient.ErrUnverifiedDestination) {
		return capitalizeFirst(remoteclient.ErrUnverifiedDestination.Error()) + "."
	}
	var conn *remoteConnectError
	if errors.As(err, &conn) {
		return ClusterConnectFailedError(clusterReason(conn.err))
	}
	if secrets, first := failedRemoteSecrets(err); len(secrets) > 0 {
		return ClusterSecretsNotRemovedError(secrets, clusterReason(first))
	}
	return ClusterCallFailedError(clusterReason(err))
}

// clusterCredentialsError is the error field when Sharko could not get the
// cluster's credentials. A credentials-backend error gets credsafe's fixed
// sentence; the lookup's other errors are summed up in one sentence.
func clusterCredentialsError(err error) string {
	switch {
	case credsafe.Is(err):
		return credsafe.Sentence(err)
	case errors.Is(err, errNoClusterCredentials):
		return ClusterNoCredentialsError
	default:
		return ClusterCredentialsFailedError
	}
}

// failedRemoteSecrets lists every addon secret in err (an errors.Join of
// them) as "namespace/name", and the first one's error.
func failedRemoteSecrets(err error) ([]string, error) {
	var names []string
	var first error
	var walk func(error)
	walk = func(e error) {
		if e == nil {
			return
		}
		if d, ok := e.(*remoteSecretDeleteError); ok {
			names = append(names, d.namespace+"/"+d.name)
			if first == nil {
				first = d.err
			}
			return
		}
		switch u := e.(type) {
		case interface{ Unwrap() []error }:
			for _, inner := range u.Unwrap() {
				walk(inner)
			}
		case interface{ Unwrap() error }:
			walk(u.Unwrap())
		}
	}
	walk(err)
	return names, first
}

// ── the cluster list file and the ApplicationSets ──────────────────────

// ClusterListError is a failed read (or parse) of Sharko's own list of
// clusters. Its text is the wrapped error's, as before. Exported so the API
// layer marks its own read the same way.
type ClusterListError struct {
	Path   string
	Branch string
	Parse  bool
	Err    error
}

func (e *ClusterListError) Error() string { return e.Err.Error() }
func (e *ClusterListError) Unwrap() error { return e.Err }

// ClusterListUnreadableClause and ClusterListInvalidClause finish the
// sentence "Sharko could not read its own list of clusters: ...". Exported
// so tests pin them by exact text.
func ClusterListUnreadableClause(path, branch, reason string) string {
	return fmt.Sprintf("%s could not be read from %s. %s", path, branchPhrase(branch), reason)
}

// ClusterListInvalidClause: see ClusterListUnreadableClause.
func ClusterListInvalidClause(path string) string {
	return fmt.Sprintf("%s in Git is not a valid list of clusters.", path)
}

// ClusterListErrorClause is what follows "Sharko could not read its own
// list of clusters: " in a check's detail. It never reads err.Error()
// except for credsafe's own fixed sentence.
func ClusterListErrorClause(err error) string {
	if errors.Is(err, credsafe.ErrNoActiveGitConnection) {
		return credsafe.ErrNoActiveGitConnection.Error()
	}
	var list *ClusterListError
	if errors.As(err, &list) {
		if list.Parse {
			return ClusterListInvalidClause(list.Path)
		}
		return ClusterListUnreadableClause(list.Path, list.Branch, gitHostReason(list.Err, false))
	}
	return ServerLogHasMoreReason
}

// The clauses that follow "Sharko could not read the ApplicationSets in the
// argocd namespace: ". Exported so tests pin them by exact text.
const (
	ApplicationSetsNoReaderClause   = "Sharko has no read access to ApplicationSets in this install"
	ApplicationSetsNotAllowedClause = "Kubernetes did not let Sharko read them"
	ApplicationSetsTimeoutClause    = "Kubernetes did not answer in time"
	ApplicationSetsNoTypeClause     = "this cluster has no ApplicationSet resource type"
	ApplicationSetsFailedClause     = "the server log has the error Kubernetes gave"
)

// ApplicationSetsErrorClause picks the clause for a failed ApplicationSets
// list. It never reads err.Error().
func ApplicationSetsErrorClause(err error) string {
	switch {
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return ApplicationSetsNotAllowedClause
	case apierrors.IsTimeout(err), apierrors.IsServerTimeout(err), errors.Is(err, context.DeadlineExceeded):
		return ApplicationSetsTimeoutClause
	case apierrors.IsNotFound(err):
		return ApplicationSetsNoTypeClause
	default:
		return ApplicationSetsFailedClause
	}
}

// DropLabelsAppSetsUnreadableWarning is the warning when dropping labels
// cannot read the ApplicationSets: the clause for the kind of failure, never
// Kubernetes' own words. Exported for the API layer and for tests.
func DropLabelsAppSetsUnreadableWarning(err error) string {
	return "Sharko could not read the ApplicationSets (" + ApplicationSetsErrorClause(err) + "), so it cannot tell you whether anything still selects these labels. Check by hand before you go ahead."
}

// ── editing a file Sharko read from Git ────────────────────────────────

// ClusterListNotValidForLabelError is the error field when the addon label
// could not be changed because managed-clusters.yaml does not parse.
// Exported so tests pin it by exact text.
const ClusterListNotValidForLabelError = "managed-clusters.yaml in Git is not valid, so Sharko could not change the addon label in it. Fix the file, then try again."

// labelEditError is the error field for a failed addon-label change in
// managed-clusters.yaml. A cluster that is not in the file keeps its own
// sentence (Sharko's words); a file that does not parse says so, without
// the parser's words, which quote lines of the file.
func labelEditError(err error) string {
	var missing *gitops.ClusterNotInFileError
	if errors.As(err, &missing) {
		return missing.Error()
	}
	return ClusterListNotValidForLabelError
}

// fileBuildError is a file an adopt or take over could not build from what
// it read. Its text is the wrapped error's, as before.
type fileBuildError struct {
	path    string
	cluster string
	err     error
}

func (e *fileBuildError) Error() string { return e.err.Error() }
func (e *fileBuildError) Unwrap() error { return e.err }

// ClusterFileNotValidError is the error field when an adopt could not add
// the cluster to a file because the file in Git does not parse. Exported so
// tests pin it by exact text.
func ClusterFileNotValidError(path, cluster string) string {
	return fmt.Sprintf("%s in Git is not valid, so Sharko could not add cluster %s to it. Fix the file, then try again.", path, cluster)
}

// AdoptFilesFailedError is the error field when building the adopt's files
// failed in a way none of the sentences above names.
const AdoptFilesFailedError = "Sharko could not build the files for this change. The server log has more detail."

// takeoverFilesError is the error field when buildTakeoverFiles failed.
func takeoverFilesError(err error) string {
	var own *ownWordsError
	if errors.As(err, &own) {
		return own.msg
	}
	var read *gitReadError
	if errors.As(err, &read) {
		return GitErrorSentence(err)
	}
	var build *fileBuildError
	if errors.As(err, &build) {
		return ClusterFileNotValidError(build.path, build.cluster)
	}
	return AdoptFilesFailedError
}

// adoptCheckError is the error field when the adopt check could not gather
// what it needs: Sharko's own sentence, or a failed read of the cluster's
// ArgoCD connection.
func adoptCheckError(err error) string {
	var own *ownWordsError
	if errors.As(err, &own) {
		return own.msg
	}
	return connectionReadError(err)
}

// registerConnectionWriteError is the error field when registering cannot
// write the cluster's ArgoCD connection. Sharko's own refusal to write over
// another tool's connection keeps its words (they say what to do); any
// other failure is the Kubernetes sentence for that kind of failure.
func registerConnectionWriteError(err error) string {
	var foreign *argosecrets.ForeignOwnerError
	if errors.As(err, &foreign) {
		return foreign.Error()
	}
	return connectionWriteError(err)
}

// ── ArgoCD writes ──────────────────────────────────────────────────────

// argocdWriteError is the error field for a failed ArgoCD API write.
func argocdWriteError(err error) string {
	return argocd.SafeWriteFailure(err)
}

// ── the log line ───────────────────────────────────────────────────────

// LogAnswerFailure writes the server-log line for a step whose answer now
// says only what kind of failure it was. The error goes in as a VALUE, so
// the log handler keeps its type and drops its words. Exported for the API
// layer.
func LogAnswerFailure(ctx context.Context, step, cluster string, err error) {
	logging.LoggerFromContext(ctx).Warn("a step failed; the answer names the kind of failure",
		"step", step, "cluster", cluster, "error", err)
}
