package api

// f8_attribution_test.go — walk C3, finding 1.
//
// Turning an add-on on or off and upgrading it were never credited to the
// person in Git: the commit said only "Sharko Bot", there was no
// Co-authored-by trailer, and the pull request came from the service
// account, while the docs and the Settings page promised the person's name
// and the audit log even recorded attribution_mode co_author.
//
// These tests drive the real routes against a fake Git host that keeps
// the attribution each write carried, and check the exact author and
// trailer a real provider would write (gitprovider.CommitAttribution is
// what the GitHub, Gitea and Azure DevOps providers all read), plus the
// answer's attribution_warning and the audit entry, with and without a
// personal token.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
)

const (
	f8User          = "gapdev"
	f8PersonalToken = "f8-personal-token-value"
	f8UserEmail     = f8User + "@" + noreplyEmailDomain
	f8Trailer       = "Co-authored-by: " + f8User + " <" + f8UserEmail + ">"
	f8BotSignoff    = "Signed-off-by: " + gitprovider.DefaultAuthorName + " <" + gitprovider.DefaultAuthorEmail + ">"
	f8UserSignoff   = "Signed-off-by: " + f8User + " <" + f8UserEmail + ">"
)

// attributionRecordingGit is upgradeFakeGit plus a record of the commit
// attribution on every write and on the pull request.
type attributionRecordingGit struct {
	*upgradeFakeGit
	amu      sync.Mutex
	commits  []recordedCommit
	prAttrib []gitprovider.CommitAttribution
}

type recordedCommit struct {
	authorName, authorEmail string
	message                 string // exactly what a provider would send
}

func (g *attributionRecordingGit) record(ctx context.Context, msg string) {
	attr := gitprovider.FromContext(ctx)
	name, email := attr.EffectiveAuthor()
	g.amu.Lock()
	defer g.amu.Unlock()
	g.commits = append(g.commits, recordedCommit{authorName: name, authorEmail: email, message: attr.ApplyToMessage(msg)})
}

func (g *attributionRecordingGit) CreateOrUpdateFile(ctx context.Context, path string, content []byte, branch, msg string) error {
	g.record(ctx, msg)
	return g.upgradeFakeGit.CreateOrUpdateFile(ctx, path, content, branch, msg)
}

func (g *attributionRecordingGit) BatchCreateFiles(ctx context.Context, files map[string][]byte, branch, msg string) error {
	g.record(ctx, msg)
	return g.upgradeFakeGit.BatchCreateFiles(ctx, files, branch, msg)
}

func (g *attributionRecordingGit) DeleteFile(ctx context.Context, path, branch, msg string) error {
	g.record(ctx, msg)
	return g.upgradeFakeGit.DeleteFile(ctx, path, branch, msg)
}

func (g *attributionRecordingGit) CreatePullRequest(ctx context.Context, title, body, head, base string) (*gitprovider.PullRequest, error) {
	g.amu.Lock()
	g.prAttrib = append(g.prAttrib, gitprovider.FromContext(ctx))
	g.amu.Unlock()
	return g.upgradeFakeGit.CreatePullRequest(ctx, title, body, head, base)
}

// newF8Server is the v4 upgrade-walk repo with the recording Git host, and
// the user gapdev, with or without a saved personal token.
func newF8Server(t *testing.T, withPersonalToken bool) (*Server, *attributionRecordingGit, string) {
	t.Helper()
	srv, inner := newUpgradeWalkServer(t)
	rec := &attributionRecordingGit{upgradeFakeGit: inner}
	srv.connSvc.SetGitProviderOverride(rec)

	key := "f8-test-encryption-key-0123456789abcdef"
	t.Setenv("SHARKO_ENCRYPTION_KEY", key)
	if err := srv.authStore.AddUser(f8User, "correct-horse-battery-staple", "admin"); err != nil {
		t.Fatalf("add user: %v", err)
	}
	if withPersonalToken {
		if err := srv.authStore.SetUserGitHubToken(f8User, f8PersonalToken, key); err != nil {
			t.Fatalf("save personal token: %v", err)
		}
	}
	// A real login, so the auth middleware (not the test) says who it is.
	session := "f8-session-" + strings.ReplaceAll(t.Name(), "/", "-")
	sessionsMu.Lock()
	activeSessions[session] = &sessionInfo{Username: f8User, Expiry: time.Now().Add(time.Hour)}
	sessionsMu.Unlock()
	t.Cleanup(func() {
		sessionsMu.Lock()
		delete(activeSessions, session)
		sessionsMu.Unlock()
	})
	return srv, rec, session
}

func f8Do(t *testing.T, srv *Server, session, method, path string, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+session)
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)
	return w
}

type f8Door struct {
	name   string
	method string
	path   string
	body   map[string]interface{}
}

// The three doors the walk found, plus enable with values (the walk's
// PR 28 was an enable that only set values).
var f8Doors = []f8Door{
	{"enable", http.MethodPost, "/api/v1/v4/clusters/spoke-1/addons/podinfo", map[string]interface{}{"yes": true}},
	{"enable with values", http.MethodPost, "/api/v1/v4/clusters/spoke-1/addons/podinfo", map[string]interface{}{"yes": true, "values": map[string]interface{}{"replicaCount": 2}}},
	{"disable", http.MethodDelete, "/api/v1/v4/clusters/spoke-2/addons/podinfo", map[string]interface{}{"yes": true}},
	{"upgrade one cluster", http.MethodPost, "/api/v1/addons/podinfo/upgrade", map[string]interface{}{"version": "6.8.0", "cluster": "spoke-2"}},
	{"upgrade all clusters", http.MethodPost, "/api/v1/addons/podinfo/upgrade", map[string]interface{}{"version": "6.8.0"}},
	{"upgrade chosen clusters", http.MethodPost, "/api/v1/addons/podinfo/upgrade-clusters", map[string]interface{}{"version": "6.8.0", "clusters": []string{"spoke-2"}, "yes": true}},
}

func f8LastAudit(t *testing.T, srv *Server) audit.Entry {
	t.Helper()
	entries := srv.auditLog.List(1)
	if len(entries) == 0 {
		t.Fatal("no audit entry was written")
	}
	return entries[0]
}

func TestF8_NoPersonalToken_ServiceAccountWithTrailerAndWarning(t *testing.T) {
	for _, door := range f8Doors {
		t.Run(door.name, func(t *testing.T) {
			srv, git, session := newF8Server(t, false)
			w := f8Do(t, srv, session, door.method, door.path, door.body)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			if len(git.commits) == 0 || len(git.prAttrib) != 1 {
				t.Fatalf("commits = %d, pull requests = %d; want commits and one pull request", len(git.commits), len(git.prAttrib))
			}
			for i, c := range git.commits {
				if c.authorName != gitprovider.DefaultAuthorName || c.authorEmail != gitprovider.DefaultAuthorEmail {
					t.Errorf("commit %d author = %s <%s>, want the service identity", i, c.authorName, c.authorEmail)
				}
				if !containsLine(c.message, f8Trailer) {
					t.Errorf("commit %d has no %q trailer:\n%s", i, f8Trailer, c.message)
				}
				if !containsLine(c.message, f8BotSignoff) || !containsLine(c.message, f8UserSignoff) {
					t.Errorf("commit %d is missing a sign-off:\n%s", i, c.message)
				}
			}
			if git.prAttrib[0].HasAuthor() {
				t.Errorf("no personal token: the pull request must come from the service account, got author %+v", git.prAttrib[0])
			}

			var resp struct {
				Warning string          `json:"attribution_warning"`
				Result  json.RawMessage `json:"result"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode: %v: %s", err, w.Body.String())
			}
			if resp.Warning != AttributionWarning || len(resp.Result) == 0 {
				t.Errorf("answer must carry attribution_warning %q around the result, got %s", AttributionWarning, w.Body.String())
			}

			e := f8LastAudit(t, srv)
			if e.User != f8User || e.Tier != audit.Tier1 || e.AttributionMode != audit.AttributionCoAuthor {
				t.Errorf("audit = user %q tier %q mode %q, want %q tier1 co_author", e.User, e.Tier, e.AttributionMode, f8User)
			}
		})
	}
}

func TestF8_PersonalToken_ThePersonIsTheAuthor(t *testing.T) {
	for _, door := range f8Doors {
		t.Run(door.name, func(t *testing.T) {
			srv, git, session := newF8Server(t, true)
			w := f8Do(t, srv, session, door.method, door.path, door.body)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			if len(git.commits) == 0 || len(git.prAttrib) != 1 {
				t.Fatalf("commits = %d, pull requests = %d; want commits and one pull request", len(git.commits), len(git.prAttrib))
			}
			for i, c := range git.commits {
				if c.authorName != f8User || c.authorEmail != f8UserEmail {
					t.Errorf("commit %d author = %s <%s>, want %s <%s>", i, c.authorName, c.authorEmail, f8User, f8UserEmail)
				}
				if strings.Contains(c.message, "Co-authored-by:") {
					t.Errorf("commit %d names the author twice:\n%s", i, c.message)
				}
				if !containsLine(c.message, f8UserSignoff) || strings.Contains(c.message, gitprovider.DefaultAuthorName) {
					t.Errorf("commit %d must be signed off by the person only:\n%s", i, c.message)
				}
			}
			if a := git.prAttrib[0]; a.AuthorName != f8User {
				t.Errorf("pull request opened with author %+v, want %s", a, f8User)
			}
			if strings.Contains(w.Body.String(), "attribution_warning") {
				t.Errorf("a personal token is no fallback; the answer warns anyway: %s", w.Body.String())
			}
			if strings.Contains(w.Body.String(), f8PersonalToken) {
				t.Fatal("the answer carries the personal token")
			}

			e := f8LastAudit(t, srv)
			if e.User != f8User || e.Tier != audit.Tier1 || e.AttributionMode != audit.AttributionPerUser {
				t.Errorf("audit = user %q tier %q mode %q, want %q tier1 per_user", e.User, e.Tier, e.AttributionMode, f8User)
			}
		})
	}
}

// The pull request author is whoever owns the token the provider was built
// with. The fake host above cannot see the token, so check it here: for a
// Tier 1 change the resolver hands out the person's own token.
func TestF8_Tier1Resolver_HandsOutThePersonalToken(t *testing.T) {
	for _, tc := range []struct {
		name      string
		withToken bool
		wantToken string
	}{
		{"personal token", true, f8PersonalToken},
		{"no personal token", false, ""}, // the test connection has no service token
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, _ := newF8Server(t, tc.withToken)
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			req.Header.Set("X-Sharko-User", f8User)
			_, _, res, err := srv.GitProviderForTier(context.Background(), req, audit.Tier1)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if res.Token != tc.wantToken {
				t.Errorf("Tier 1 resolved the wrong token (personal=%v)", res.Token == f8PersonalToken)
			}
			if res.AttributionFallback == tc.withToken {
				t.Errorf("AttributionFallback = %v with personal token = %v", res.AttributionFallback, tc.withToken)
			}
		})
	}
}

// A write that does not go through the resolver puts no name in Git, so
// its audit entry must not claim a co-author (the walk saw co_author on
// commits that had no trailer).
func TestF8_AuditInference_NeverClaimsATrailerItDidNotWrite(t *testing.T) {
	for _, tier := range []audit.Tier{audit.Tier1, audit.Tier2} {
		if got := inferAttributionMode(tier, f8User); got != audit.AttributionService {
			t.Errorf("inferAttributionMode(%s, signed-in user) = %q, want service", tier, got)
		}
	}
}

func containsLine(msg, line string) bool {
	for _, l := range strings.Split(msg, "\n") {
		if l == line {
			return true
		}
	}
	return false
}

// attributionInner returns the payload inside a withAttributionWarning
// envelope, or raw unchanged when it is not wrapped. Since F8, Tier 1
// answers (enable, disable, upgrade, take over) are wrapped whenever the
// caller has no personal token, which is every test that sends no login.
func attributionInner(raw []byte) []byte {
	var probe struct {
		Result  json.RawMessage `json:"result"`
		Warning string          `json:"attribution_warning"`
	}
	if json.Unmarshal(raw, &probe) == nil && probe.Warning != "" && len(probe.Result) > 0 {
		return probe.Result
	}
	return raw
}
