package credsafe

// argoreason.go — Sharko's own sentence for "why is this add-on in Error or
// Unknown", chosen by the KIND of failure ArgoCD reports and never by its text.
//
// An add-on whose values file has broken YAML sits at Unknown or Error in
// ArgoCD. ArgoCD says why, in a condition message, but that message quotes the
// repository address (token and all) and Helm's own words. So the page showed a
// bare badge with no reason (LO-15).
//
// The kind of failure is the condition TYPE, which is a closed set in ArgoCD's
// own Go types (see knownConditionTypes). A sentence is picked from that set.
// Nothing here reads, searches or copies a condition message, so nothing in it
// can carry a secret, and a message ArgoCD words differently next release does
// not change which sentence is shown.

// Plain sentences, one per kind of failure. Pinned by exact text in
// argoreason_test.go; do not reword one without moving its test.
const (
	ArgocdReasonComparison = "ArgoCD could not build this add-on from the files in your Git repo. The usual causes are a values file with broken YAML, a chart version that does not exist, or a chart repository ArgoCD cannot reach. Check the add-on's files in your Git repo."
	ArgocdReasonInvalid    = "ArgoCD says this add-on's setup is not valid. Check the add-on's entry and its values files in your Git repo."
	ArgocdReasonSync       = "ArgoCD could not apply this add-on to the cluster. Check the add-on's files in your Git repo. Open the add-on in ArgoCD to read what the cluster said."
	ArgocdReasonDeletion   = "ArgoCD could not remove this add-on from the cluster. Open the add-on in ArgoCD to read what the cluster said."
	ArgocdReasonUnknown    = "ArgoCD reported a problem with this add-on and did not say which kind. Open the add-on in ArgoCD to read it."
)

// ArgocdProblemReason returns Sharko's sentence for the first kind of failure
// found among an application's condition types, or from a failed sync when no
// condition says anything. It returns "" when nothing is wrong.
//
// Only condition types that ArgoCD defines are looked at; a type Sharko does
// not know is ignored rather than guessed at. Warnings (shared or orphaned
// resources) are not failures and give no reason.
func ArgocdProblemReason(conditionTypes []string, operationPhase string) string {
	has := map[string]bool{}
	for _, t := range conditionTypes {
		if knownConditionTypes[t] {
			has[t] = true
		}
	}
	switch {
	case has["InvalidSpecError"]:
		return ArgocdReasonInvalid
	case has["ComparisonError"]:
		return ArgocdReasonComparison
	case has["SyncError"]:
		return ArgocdReasonSync
	case has["DeletionError"]:
		return ArgocdReasonDeletion
	case has["UnknownError"]:
		return ArgocdReasonUnknown
	}
	if operationPhase == "Failed" || operationPhase == "Error" {
		return ArgocdReasonSync
	}
	return ""
}
