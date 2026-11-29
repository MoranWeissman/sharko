package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-github/v68/github"
)

// LO-88: Test Git and Test ArgoCD say "the host is limiting Sharko" when it
// is, and no longer "Sharko can't reach your Git host".
func TestConnectionTest_RateLimitedHasItsOwnSentence(t *testing.T) {
	limited := fmt.Errorf("reading the repository: %w", &github.RateLimitError{Message: "API rate limit exceeded"})
	cases := []struct {
		kind   connectionKind
		wantID string
		want   string
	}{
		{connectionKindGit, "connectionFailureGitRateLimited", "The Git host says Sharko has asked too often, so the test could not finish. Wait a minute or two, then test again."},
		{connectionKindArgoCD, "connectionFailureArgoCDRateLimited", "ArgoCD, or the Git host used in this test, says Sharko has asked too often, so the test could not finish. Wait a minute or two, then test again."},
	}
	for _, c := range cases {
		body := connectionErrorFields(c.kind, limited)
		if body["message"] != c.want || body["message_id"] != c.wantID {
			t.Errorf("%s: message %q id %q, want %q / %q", c.kind, body["message"], body["message_id"], c.want, c.wantID)
		}
		if strings.Contains(fmt.Sprint(body["message"]), "can't reach") {
			t.Errorf("%s: the old 'can't reach' wording is back: %v", c.kind, body["message"])
		}
	}
	// A plain failure still says the old thing, so this is not a blanket change.
	plain := connectionErrorFields(connectionKindGit, errors.New("dial tcp: connection refused"))
	if !strings.HasPrefix(fmt.Sprint(plain["message"]), "Sharko can't reach your Git host") {
		t.Errorf("a plain network failure changed: %v", plain["message"])
	}
}
