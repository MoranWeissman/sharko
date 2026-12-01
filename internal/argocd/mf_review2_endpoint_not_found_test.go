package argocd

// MF review 2, item B: ArgoCD's 404 answer is a typed error. A caller picks
// "ArgoCD says it is not there" with errors.Is(err, ErrEndpointNotFound),
// never by matching the words "endpoint not found". The text stays the same.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func argocdThatAnswers(t *testing.T, status int) *Client {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "answer", status)
	}))
	t.Cleanup(s.Close)
	return NewClient(s.URL, "tok", false)
}

func TestArgoCD404_IsEndpointNotFound_TextUnchanged_MFReview2(t *testing.T) {
	_, err := argocdThatAnswers(t, http.StatusNotFound).GetApplicationSet(context.Background(), "connectivity-check")
	if err == nil {
		t.Fatal("want an error from a 404")
	}
	if !errors.Is(err, ErrEndpointNotFound) {
		t.Errorf("a 404 is not ErrEndpointNotFound: %v", err)
	}
	if !errors.Is(err, ErrAnsweredWithError) {
		t.Errorf("a 404 is no longer ErrAnsweredWithError: %v", err)
	}
	const want = `getting applicationset "connectivity-check": ArgoCD endpoint not found (/api/v1/applicationsets/connectivity-check) — check the server URL`
	if err.Error() != want {
		t.Errorf("text changed:\n got: %q\nwant: %q", err.Error(), want)
	}
}

func TestArgoCDOtherStatus_IsNotEndpointNotFound_MFReview2(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusConflict} {
		_, err := argocdThatAnswers(t, status).GetApplicationSet(context.Background(), "connectivity-check")
		if err == nil {
			t.Fatalf("status %d: want an error", status)
		}
		if errors.Is(err, ErrEndpointNotFound) {
			t.Errorf("status %d is ErrEndpointNotFound, but only a 404 says it is not there: %v", status, err)
		}
		if !errors.Is(err, ErrAnsweredWithError) {
			t.Errorf("status %d is not ErrAnsweredWithError: %v", status, err)
		}
	}
}

// An error that only SAYS "endpoint not found" is not the typed 404.
func TestWordsAlone_AreNotEndpointNotFound_MFReview2(t *testing.T) {
	err := errors.New("ArgoCD endpoint not found (/api/v1/applicationsets/x) — check the server URL")
	if errors.Is(err, ErrEndpointNotFound) {
		t.Error("an untyped error with the same words is ErrEndpointNotFound")
	}
}
