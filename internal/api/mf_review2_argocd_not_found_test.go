package api

// MF review 2, item B: the connectivity-check drift sentence that says "this
// repo's engine chart does not include the connectivity check yet" is picked
// by ArgoCD's typed 404 (argocd.ErrEndpointNotFound), never by the words
// "endpoint not found". The sentence itself did not change.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/argocd"
	"github.com/MoranWeissman/sharko/internal/models"
)

const engineChartHasNoCheckSentence = "Sharko expected a connectivity-check application for this cluster, but this repo's engine chart does not include the connectivity check yet. Pin sharko-engine.yaml to the current sharko-engine chart version to add it."

func argocdThatAnswersStatus(t *testing.T, status int) *argocd.Client {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "answer", status)
	}))
	t.Cleanup(s.Close)
	return argocd.NewClient(s.URL, "tok", false)
}

var driftLabels = map[string]string{models.LabelConnectivityCheck: models.LabelEnabled}

// A real ArgoCD client against a server that answers 404 gives the whole
// engine-chart sentence.
func TestConnectivityDrift_RealArgoCD404_GivesEngineChartSentence_MFReview2(t *testing.T) {
	ac := argocdThatAnswersStatus(t, http.StatusNotFound)
	got := detectConnectivityCheckDrift(context.Background(), ac, "c1", driftLabels, nil)
	if got != engineChartHasNoCheckSentence {
		t.Errorf("drift sentence:\n got: %q\nwant: %q", got, engineChartHasNoCheckSentence)
	}
}

// A 500 is not "it is not there": Sharko could not confirm either way, so it
// says nothing.
func TestConnectivityDrift_RealArgoCD500_SaysNothing_MFReview2(t *testing.T) {
	ac := argocdThatAnswersStatus(t, http.StatusInternalServerError)
	if got := detectConnectivityCheckDrift(context.Background(), ac, "c1", driftLabels, nil); got != "" {
		t.Errorf("a 500 gave a drift sentence: %q", got)
	}
}

// An error whose words say "endpoint not found" but that is not ArgoCD's
// typed 404 (a proxy, a wrapper that lost the type) no longer picks the
// engine-chart sentence.
func TestConnectivityDrift_WordsAlone_DoNotPickEngineChartSentence_MFReview2(t *testing.T) {
	ac := &fakeAppSetGetter{otherErr: errors.New("upstream proxy: endpoint not found")}
	if got := detectConnectivityCheckDrift(context.Background(), ac, "c1", driftLabels, nil); got != "" {
		t.Errorf("untyped words picked a drift sentence: %q", got)
	}
}
