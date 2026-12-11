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

// F8 (walk C3, finding 1): Tier 1 changes (enable, disable, upgrade,
// cluster changes) are credited to the person exactly like Tier 2 catalog
// edits. With a personal token the person is the commit author and opens
// the pull request; without one the service token is used, the person is
// a Co-authored-by trailer, and the caller is told (AttributionFallback).

func TestPickToken_Tier1_PersonalTokenWins(t *testing.T) {
	looked := ""
	res, err := PickGitTokenForTier(audit.Tier1, aliceIdentity(), testServiceTok, func(u string) (string, error) {
		looked = u
		return testUserTok, nil
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if looked != "alice" {
		t.Errorf("Tier 1 must look up the caller's personal token, looked up %q", looked)
	}
	if res.Token != testUserTok {
		t.Errorf("Tier 1 with a personal token must use it, got %q", res.Token)
	}
	if res.AttributionMode != audit.AttributionPerUser {
		t.Errorf("expected per_user mode, got %q", res.AttributionMode)
	}
	if res.AttributionFallback {
		t.Error("a personal token is not a fallback")
	}
	if name, email := res.Attribution.EffectiveAuthor(); name != "Alice Example" || email != "alice@example.com" {
		t.Errorf("commit author = %s <%s>, want Alice Example <alice@example.com>", name, email)
	}
	if res.Attribution.HasCoAuthor() {
		t.Error("no trailer when the person is already the author")
	}
}

func TestPickToken_Tier1_NoPersonalToken_ServicePlusTrailerPlusWarning(t *testing.T) {
	res, err := PickGitTokenForTier(audit.Tier1, aliceIdentity(), testServiceTok, func(string) (string, error) {
		return "", nil
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Token != testServiceTok {
		t.Errorf("Tier 1 without a personal token should use service token, got %q", res.Token)
	}
	if res.AttributionMode != audit.AttributionCoAuthor {
		t.Errorf("Tier 1 with identity should use co_author mode, got %q", res.AttributionMode)
	}
	if !res.AttributionFallback {
		t.Error("Tier 1 without a personal token must set AttributionFallback=true, same as Tier 2")
	}
	if res.Attribution.HasAuthor() {
		t.Error("fallback must NOT override commit author")
	}
	if got, want := res.Attribution.CoAuthorTrailer(), "Co-authored-by: Alice Example <alice@example.com>"; got != want {
		t.Errorf("trailer = %q, want %q", got, want)
	}
}

func TestPickToken_Tier1_LookupErrorIsPropagated(t *testing.T) {
	_, err := PickGitTokenForTier(audit.Tier1, aliceIdentity(), testServiceTok, func(string) (string, error) {
		return "", errors.New("decryption boom")
	})
	if err == nil {
		t.Fatal("expected error from lookup")
	}
}

func TestPickToken_Tier1_NoIdentity_PureService(t *testing.T) {
	res, err := PickGitTokenForTier(audit.Tier1, UserIdentity{}, testServiceTok, func(string) (string, error) {
		t.Fatal("no identity: nothing to look up")
		return "", nil
	})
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

// Tier 1 and Tier 2 must resolve identically for every input: one path.
func TestPickToken_Tier1AndTier2_ResolveTheSame(t *testing.T) {
	lookups := map[string]UserTokenLookup{
		"personal token": func(string) (string, error) { return testUserTok, nil },
		"no token":       func(string) (string, error) { return "", nil },
	}
	for name, lookup := range lookups {
		for _, who := range []UserIdentity{aliceIdentity(), {}} {
			r1, err1 := PickGitTokenForTier(audit.Tier1, who, testServiceTok, lookup)
			r2, err2 := PickGitTokenForTier(audit.Tier2, who, testServiceTok, lookup)
			if (err1 == nil) != (err2 == nil) || r1 != r2 {
				t.Errorf("%s, user %q: Tier 1 %+v differs from Tier 2 %+v", name, who.Username, r1, r2)
			}
		}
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
