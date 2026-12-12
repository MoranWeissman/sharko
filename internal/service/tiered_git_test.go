package service

import (
	"errors"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
)

const (
	testServiceTok = "service-tok-abc"
	testUserTok    = "user-tok-xyz"
)

func aliceIdentity() UserIdentity {
	return UserIdentity{
		Username:    "alice",
		DisplayName: "Alice Example",
		Email:       "alice@example.com",
	}
}

// Settled design (docs/design/2026-04-16-attribution-and-permissions-model.md):
// Tier 1 (enable, disable, upgrade, cluster changes) always uses the service
// token with a Co-authored-by trailer for the person, mode co_author, and no
// "set up your token" warning — even when the person saved a personal token.
// Only Tier 2 prefers the personal token.

func TestPickToken_Tier1_PersonalTokenSaved_StillServicePlusTrailer(t *testing.T) {
	res, err := PickGitTokenForTier(audit.Tier1, aliceIdentity(), testServiceTok, func(string) (string, error) {
		t.Fatal("user lookup must NOT be called for Tier 1")
		return testUserTok, nil
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Token != testServiceTok {
		t.Errorf("Tier 1 must use the service token, got %q", res.Token)
	}
	if res.AttributionMode != audit.AttributionCoAuthor {
		t.Errorf("expected co_author mode, got %q", res.AttributionMode)
	}
	if res.AttributionFallback {
		t.Error("Tier 1 must never set AttributionFallback (no warning)")
	}
	if res.Attribution.HasAuthor() {
		t.Error("Tier 1 must NOT override the commit author")
	}
	if got, want := res.Attribution.CoAuthorTrailer(), "Co-authored-by: Alice Example <alice@example.com>"; got != want {
		t.Errorf("trailer = %q, want %q", got, want)
	}
}

func TestPickToken_Tier1_NoPersonalToken_ServicePlusTrailerNoWarning(t *testing.T) {
	res, err := PickGitTokenForTier(audit.Tier1, aliceIdentity(), testServiceTok, func(string) (string, error) {
		return "", nil
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Token != testServiceTok || res.AttributionMode != audit.AttributionCoAuthor || res.AttributionFallback {
		t.Errorf("Tier 1 = token %q mode %q fallback %v, want service, co_author, no fallback", res.Token, res.AttributionMode, res.AttributionFallback)
	}
	if got, want := res.Attribution.CoAuthorTrailer(), "Co-authored-by: Alice Example <alice@example.com>"; got != want {
		t.Errorf("trailer = %q, want %q", got, want)
	}
}

func TestPickToken_Tier1_LookupNeverCalled_SoLookupErrorsCannotBreakIt(t *testing.T) {
	res, err := PickGitTokenForTier(audit.Tier1, aliceIdentity(), testServiceTok, func(string) (string, error) {
		return "", errors.New("decryption boom")
	})
	if err != nil {
		t.Fatalf("Tier 1 must not depend on the personal token store: %v", err)
	}
	if res.Token != testServiceTok {
		t.Errorf("got %q, want service token", res.Token)
	}
}

func TestPickToken_Tier1_NoIdentity_PureService(t *testing.T) {
	res, err := PickGitTokenForTier(audit.Tier1, UserIdentity{}, testServiceTok, nil)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Token != testServiceTok {
		t.Errorf("no identity must use the service token, got %q", res.Token)
	}
	if res.AttributionMode != audit.AttributionService {
		t.Errorf("expected service mode without identity, got %q", res.AttributionMode)
	}
	if res.Attribution.HasCoAuthor() {
		t.Error("no identity should mean no trailer")
	}
}

func TestPickToken_Tier2_HappyPath_PerUserPAT(t *testing.T) {
	res, err := PickGitTokenForTier(audit.Tier2, aliceIdentity(), testServiceTok, func(u string) (string, error) {
		if u != "alice" {
			t.Errorf("expected lookup for alice, got %q", u)
		}
		return testUserTok, nil
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Token != testUserTok {
		t.Errorf("Tier 2 happy path must use per-user PAT, got %q", res.Token)
	}
	if res.AttributionMode != audit.AttributionPerUser {
		t.Errorf("expected per_user mode, got %q", res.AttributionMode)
	}
	if res.AttributionFallback {
		t.Error("happy path must NOT flag fallback")
	}
	if !res.Attribution.HasAuthor() {
		t.Error("Tier 2 happy path must set commit author to user")
	}
	// Trailer suppressed because author == co-author.
	if res.Attribution.HasCoAuthor() {
		t.Error("trailer must be suppressed when author == user")
	}
}

func TestPickToken_Tier2_FallbackWhenNoPAT(t *testing.T) {
	res, err := PickGitTokenForTier(audit.Tier2, aliceIdentity(), testServiceTok, func(string) (string, error) {
		return "", nil // no PAT configured
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Token != testServiceTok {
		t.Errorf("Tier 2 fallback must use service token, got %q", res.Token)
	}
	if res.AttributionMode != audit.AttributionCoAuthor {
		t.Errorf("expected co_author mode on fallback, got %q", res.AttributionMode)
	}
	if !res.AttributionFallback {
		t.Error("fallback path must set AttributionFallback=true")
	}
	if !res.Attribution.HasCoAuthor() {
		t.Error("fallback must add co-author trailer")
	}
	if res.Attribution.HasAuthor() {
		t.Error("fallback must NOT override author (commit appears as Sharko Bot)")
	}
}

func TestPickToken_Tier2_LookupErrorIsPropagated(t *testing.T) {
	_, err := PickGitTokenForTier(audit.Tier2, aliceIdentity(), testServiceTok, func(string) (string, error) {
		return "", errors.New("decryption boom")
	})
	if err == nil {
		t.Fatal("expected error from lookup")
	}
}

func TestPickToken_TierWebhook_ServiceMode(t *testing.T) {
	res, err := PickGitTokenForTier(audit.TierWebhook, UserIdentity{}, testServiceTok, nil)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.AttributionMode != audit.AttributionService {
		t.Errorf("webhook with no identity should be service mode, got %q", res.AttributionMode)
	}
}
