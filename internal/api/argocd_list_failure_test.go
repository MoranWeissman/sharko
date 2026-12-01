package api

import (
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/argocd"
)

// LO-58: the Clusters page sorts a failed GET /clusters/available by the first
// words of these two sentences (ui/src/views/ClustersOverview.tsx,
// ARGOCD_REFUSAL_PREFIXES). If the words change here, the page would go back
// to saying "Refresh to try again" for a refused token. Pin both ends.
func TestArgoListFailureSentence_RefusalSentencesStartWithTheWordsThePageReads(t *testing.T) {
	cases := []struct {
		err    error
		prefix string
	}{
		{argocd.ErrTokenInvalid, "ArgoCD refused Sharko's token"},
		{argocd.ErrPermissionDenied, "Sharko's ArgoCD account is not allowed to list"},
	}
	for _, c := range cases {
		got := argoListFailureSentence(argoReadClusters, c.err)
		if !strings.HasPrefix(got, c.prefix) {
			t.Errorf("sentence %q does not start with %q", got, c.prefix)
		}
	}
}
