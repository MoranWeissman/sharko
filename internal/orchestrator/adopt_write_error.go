package orchestrator

import (
	"context"
	"errors"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// What an adopt puts in its result's error field when Kubernetes would not
// take a change to the cluster's ArgoCD connection (PRE-CL-4). Before, the
// field carried Kubernetes' own words, which quote the Secret, its fields and
// whatever the API server said. That text now goes to the server log only;
// the field says which kind of failure it was, read from the error's type,
// never from its words. Exported so tests pin them by exact text.
const (
	ConnectionWriteNotAllowedError = "Kubernetes did not let Sharko change the cluster's ArgoCD connection. Check that Sharko is allowed to update Secrets in the ArgoCD namespace."
	ConnectionWriteConflictError   = "Something else changed the cluster's ArgoCD connection while Sharko was writing to it."
	ConnectionWriteGoneError       = "The cluster's ArgoCD connection was not there when Sharko tried to change it."
	ConnectionWriteTimeoutError    = "Kubernetes did not answer in time when Sharko tried to change the cluster's ArgoCD connection."
	ConnectionWriteFailedError     = "Sharko could not change the cluster's ArgoCD connection. " + ServerLogHasMoreReason
)

// connectionWriteError picks the sentence for a failed write to the
// cluster's ArgoCD connection. It never reads err.Error().
func connectionWriteError(err error) string {
	if sentence, ok := connectionAmbiguous(err); ok {
		return sentence
	}
	switch {
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return ConnectionWriteNotAllowedError
	case apierrors.IsConflict(err):
		return ConnectionWriteConflictError
	case apierrors.IsNotFound(err):
		return ConnectionWriteGoneError
	case apierrors.IsTimeout(err), apierrors.IsServerTimeout(err), errors.Is(err, context.DeadlineExceeded):
		return ConnectionWriteTimeoutError
	default:
		return ConnectionWriteFailedError
	}
}

// ConnectionWriteErrorSentence is connectionWriteError for the API layer:
// the take over answers with it when the swap on the cluster's ArgoCD
// connection fails (MF-LAST 3). It never reads err.Error().
func ConnectionWriteErrorSentence(err error) string {
	return connectionWriteError(err)
}

// joinBookkeepingError is the error field for a pull request Sharko opened
// but could not record, or could not mark the connection for. Both come
// back wrapped around Kubernetes' own words; only Sharko's own sentence
// for the step that failed goes in the field.
func joinBookkeepingError(err error) string {
	switch {
	case errors.Is(err, ErrPRNotRecorded):
		return ErrPRNotRecorded.Error()
	case errors.Is(err, ErrMarkNotWritten):
		return ErrMarkNotWritten.Error()
	default:
		return connectionWriteError(err)
	}
}
