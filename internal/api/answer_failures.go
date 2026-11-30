package api

// answer_failures.go — what a handler answers when a call to the Git host,
// Kubernetes, ArgoCD or the store Sharko keeps its settings in failed (LO raw
// API answers).
//
// # What was wrong
//
// About fifty handlers answered a 5xx with the failed call's own error text:
// writeError(w, 502, err.Error()), or "failed to save dashboards: " +
// err.Error(). That text is the other side's words: an address with a token
// in it, a Secret's name and namespace, a line of a YAML file, the service
// account Sharko runs as.
//
// # What replaces it
//
// The `error` field is one of Sharko's sentences. It names the step that
// failed and, picked by the error's TYPE and never by its words, the kind of
// failure. The error itself goes to the server log on a line with the request
// id (orchestrator.LogAnswerFailure), and the answer goes through
// writeErrorWithCause, so the cause, hint and code rules of shapeError still
// apply. Status codes and JSON field names did not change.
//
// The sentences themselves live where they always did: the Git ones in
// internal/orchestrator/answer_errors.go, the ArgoCD ones in
// argocd_list_failure.go, the "no Git connection" one in credsafe. This file
// only picks between them; it has no second copy of any of them.

import (
	"errors"
	"net/http"

	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// argoReadOverview is what the dashboard overview reads from ArgoCD.
const argoReadOverview argoReadSubject = "clusters and applications"

// writeStepFailure logs err with the request id and answers status with
// sentence, one of Sharko's own. step is a short name for the log line.
func writeStepFailure(w http.ResponseWriter, r *http.Request, status int, step, sentence string, err error) {
	orchestrator.LogAnswerFailure(r.Context(), step, "", err)
	writeErrorWithCause(w, status, sentence, err)
}

// orchestratorFailureSentence is the `error` field for an orchestrator call
// that failed for a reason the handler did not already answer with its own
// status: Sharko's own sentence when the orchestrator built one, else the
// sentence for the Git step that failed. It never reads err.Error() of an
// error that is not Sharko's own.
func orchestratorFailureSentence(err error) string {
	if own, ok := orchestrator.OwnWords(err); ok {
		return own
	}
	var unsupported *credsafe.UnsupportedRepoURLError
	if errors.As(err, &unsupported) {
		return unsupported.Error()
	}
	if errors.Is(err, credsafe.ErrNoActiveGitConnection) {
		return credsafe.NoActiveGitConnectionMessage
	}
	if orchestrator.IsArgoCDListError(err) {
		return argoListFailureSentence(argoReadClusters, err)
	}
	return orchestrator.GitErrorSentence(err)
}

// gitReadFailedSentence is the `error` field for a failed read from Git.
// what names the thing Sharko was reading, in Sharko's words.
func gitReadFailedSentence(what string, err error) string {
	return "Sharko could not read " + what + " from Git. " + orchestrator.GitHostReason(err)
}

// credsafeOr is credsafe's own fixed sentence when err came from a
// credentials backend, else fallback, one of Sharko's own sentences.
// credsafe.Sentence alone hands any other error's own words back, which is
// exactly the raw text this file keeps out of answers. It never reads
// err.Error().
func credsafeOr(err error, fallback string) string {
	if credsafe.Is(err) {
		return credsafe.Sentence(err)
	}
	return fallback
}

// ProviderHealthCheckFailedSentence is the provider status error when the
// credentials provider's health check failed for a reason that is not one of
// credsafe's. Exported so tests pin it by exact text.
const ProviderHealthCheckFailedSentence = "Sharko could not reach the credentials provider. The server log has more detail."

// kubernetesFailedSentence is the `error` field for a failed call to
// Kubernetes in the cluster Sharko runs in. what is the step, in Sharko's
// words, as in "Sharko could not save the dashboards".
func kubernetesFailedSentence(what string, err error) string {
	return "Sharko could not " + what + ". " + orchestrator.KubernetesReason(err)
}
