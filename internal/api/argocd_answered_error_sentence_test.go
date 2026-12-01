package api

// SERVER-10: an ArgoCD that answered with an error (a 500, a 404) was called
// "can't reach" in three places: the connection test, the list failure and the
// bootstrap check with its bell. Sharko did reach it. Every sentence here is a
// literal, and the old wording is banned.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/argocd"
	"github.com/MoranWeissman/sharko/internal/notifications"
)

func argocdThatAnswers500(t *testing.T) *argocd.Client {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(s.Close)
	return argocd.NewClient(s.URL, "tok", false)
}

func assertNoCantReach(t *testing.T, where, got string) {
	t.Helper()
	for _, banned := range []string{"can't reach", "cannot reach", "could not reach", "couldn't reach"} {
		if strings.Contains(got, banned) {
			t.Errorf("%s still says %q about an ArgoCD that answered: %s", where, banned, got)
		}
	}
}

func TestArgoCDAnsweredWithError_ConnectionTestSentence_SERVER10(t *testing.T) {
	err := argocdThatAnswers500(t).TestConnection(context.Background())
	if err == nil {
		t.Fatal("want an error from a 500")
	}
	fields := connectionErrorFields(connectionKindArgoCD, err)
	const want = "ArgoCD answered the test with an error, so Sharko could not tell if the connection works. Check that ArgoCD is running and healthy, and that the ArgoCD address points at the ArgoCD server itself, then test again."
	if fields["message"] != want {
		t.Errorf("message:\n got: %q\nwant: %q", fields["message"], want)
	}
	if fields["message_id"] != "connectionFailureArgoCDAnsweredWithError" {
		t.Errorf("message_id = %v", fields["message_id"])
	}
	assertNoCantReach(t, "connection test", fields["message"].(string))
}

func TestArgoCDAnsweredWithError_ListSentence_SERVER10(t *testing.T) {
	_, err := argocdThatAnswers500(t).ListApplications(context.Background())
	if err == nil {
		t.Fatal("want an error from a 500")
	}
	got := argoListFailureSentence(argoReadApplications, err)
	const want = "ArgoCD answered Sharko with an error, so Sharko did not list applications. Check that ArgoCD is running and healthy, and that the ArgoCD address on the connection in Settings points at the ArgoCD server itself, then try again."
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	assertNoCantReach(t, "list failure", got)
}

func TestArgoCDAnsweredWithError_BootstrapCheckAndBell_SERVER10(t *testing.T) {
	status, detail := ProbeBootstrapApp(context.Background(), argocdThatAnswers500(t))
	if status != bootstrapUnknown {
		t.Fatalf("status = %q, want %q", status, bootstrapUnknown)
	}
	const want = "Sharko did not get a usable answer from ArgoCD when it checked the bootstrap application, so it does not know whether the bootstrap is healthy. Check that the ArgoCD server address in Settings is right, that Sharko can reach it, and that ArgoCD is healthy."
	if detail != want {
		t.Errorf("detail:\n got: %q\nwant: %q", detail, want)
	}
	assertNoCantReach(t, "bootstrap check", strings.ReplaceAll(detail, "that Sharko can reach it", ""))
	for what, got := range map[string]string{
		"bell title": notifications.TitleArgoUnreachable,
		"bell lead":  notifications.LeadArgoUnreachable,
	} {
		assertNoCantReach(t, what, got)
	}
	if notifications.TitleArgoUnreachable != "Sharko got no usable answer from ArgoCD" {
		t.Errorf("bell title = %q", notifications.TitleArgoUnreachable)
	}
}
