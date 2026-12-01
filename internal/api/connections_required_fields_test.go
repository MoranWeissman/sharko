package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/service"
)

// V124-4.2 / BUG-017 — POST /api/v1/connections/ and PUT /api/v1/connections/{name}
// must reject empty `{}` bodies with 400 + an actionable validation message,
// not silently persist a name="default" placeholder with no usable Git config.
//
// V124-3.3 added URL-parse validation but only fired when RepoURL was non-empty;
// an empty body skipped both the URL parse AND the required-field check, so the
// SaveConnection path persisted garbage. V124-4.2 adds the missing required-
// field gate before any other processing.

func TestHandleCreateConnection_EmptyBody_Returns400(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader([]byte("{}")))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (V124-4.2: empty body must NOT persist garbage)", w.Code)
	}
	var resp map[string]string
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	assertGitProviderMissingSentence(t, resp["error"])
	// error review package 2: the message no longer carries the meaningless
	// ": validation failed" segment ErrValidation's own text used to leave
	// behind — errors.Is(err, ErrValidation) still holds server-side (see
	// internal/service/connection_test.go), it just doesn't leak into the
	// user-visible string anymore.
	if strings.Contains(resp["error"], "validation failed") {
		t.Errorf("error body should NOT carry the meaningless 'validation failed' segment, got: %q", resp["error"])
	}
}

func TestHandleCreateConnection_MissingProvider_Returns400(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Name: "any",
		Git: models.GitRepoConfig{
			Owner: "owner", Repo: "repo", // identifier present but no Provider
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	var resp map[string]string
	_ = json.NewDecoder(w.Body).Decode(&resp)
	assertGitProviderMissingSentence(t, resp["error"])
}

func TestHandleCreateConnection_MissingIdentifier_GitHub_Returns400(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			Provider: models.GitProviderGitHub,
			// no RepoURL, no Owner, no Repo
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	var resp map[string]string
	_ = json.NewDecoder(w.Body).Decode(&resp)
	if !strings.Contains(resp["error"], "owner") || !strings.Contains(resp["error"], "repo") {
		t.Errorf("error body should mention owner+repo, got: %q", resp["error"])
	}
}

func TestHandleCreateConnection_MissingIdentifier_AzureDevOps_Returns400(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			Provider: models.GitProviderAzureDevOps,
			// no RepoURL, no organization/project/repository
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	var resp map[string]string
	_ = json.NewDecoder(w.Body).Decode(&resp)
	if !strings.Contains(resp["error"], "organization") || !strings.Contains(resp["error"], "project") {
		t.Errorf("error body should mention organization+project+repository, got: %q", resp["error"])
	}
}

func TestHandleCreateConnection_UnsupportedProvider_Returns400(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			Provider: "gitlab", // not supported
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	var resp map[string]string
	_ = json.NewDecoder(w.Body).Decode(&resp)
	if !strings.Contains(resp["error"], "gitlab") {
		t.Errorf("error body should echo the unsupported provider value, got: %q", resp["error"])
	}
}

func TestHandleCreateConnection_ValidBody_Returns201(t *testing.T) {
	// Regression: existing happy path must still work after the new validator.
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Name: "good",
		Git: models.GitRepoConfig{
			Provider: models.GitProviderGitHub,
			Owner:    "owner",
			Repo:     "repo",
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (regression: V124-4.2 must not break the happy path)", w.Code)
	}
}

func TestHandleUpdateConnection_EmptyBody_Returns400(t *testing.T) {
	// PUT goes through the same Create() path (handler overlays partial fields
	// from the saved connection then calls Create), so the validator must fire
	// the same way when the merged request still has no provider.
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/connections/nonexistent", bytes.NewReader([]byte("{}")))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

// TestList_SkipsEmptyNameEntries_Defensive — V124-4.2 read-side guard.
//
// Pre-V124-4 the Create path persisted an empty-name "default" entry on
// `POST {}`. The maintainer's demo cluster currently has such an entry from
// the BUG-017 reproducer. The List handler must skip empty-name entries with
// a single warning rather than expose them via the API. We verify by writing
// a fixture YAML that contains an empty-name entry alongside a valid one and
// asserting List returns only the valid one.
func TestList_SkipsEmptyNameEntries_Defensive(t *testing.T) {
	// Hand-roll a fixture YAML with an empty-name entry. We can't reach the
	// store via Create() to seed this state because Create() now rejects it.
	fixture := []byte(`
connections:
  - name: ""
    git:
      provider: github
      owner: ""
      repo: ""
  - name: real-conn
    git:
      provider: github
      owner: owner
      repo: repo
`)
	f, err := os.CreateTemp("", "sharko-bug017-fixture-*.yaml")
	if err != nil {
		t.Fatalf("create temp fixture: %v", err)
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(fixture); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	f.Close()

	store := config.NewFileStore(f.Name())
	connSvc := service.NewConnectionService(store)

	resp, err := connSvc.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(resp.Connections) != 1 {
		t.Fatalf("expected 1 connection (empty-name skipped), got %d: %+v", len(resp.Connections), resp.Connections)
	}
	if resp.Connections[0].Name != "real-conn" {
		t.Errorf("expected real-conn to remain, got %q", resp.Connections[0].Name)
	}
}

// TestList_SkipsAnyMissingRequiredField_Defensive — V124-6.2 / BUG-022.
//
// V124-4.2's read-side guard only checked Name == "". The maintainer's
// 2026-05-08 walkthrough surfaced a record with name="default" and ALL OTHER
// required fields empty (git.provider="", repo identifiers all blank) — which
// slipped past the empty-name guard. V124-6.2 broadens the guard to mirror
// the create-time validator: any record missing a required field is skipped
// on load with a structured warning naming the missing fields.
//
// We verify the broadened behavior with a fixture containing four kinds of
// garbage records and one valid record, expecting only the valid one through.
func TestList_SkipsAnyMissingRequiredField_Defensive(t *testing.T) {
	fixture := []byte(`
connections:
  # Pre-V124-4 wizard residue: name set, everything else empty.
  # This is the exact shape that slipped past V124-4.2's empty-name-only guard.
  - name: default
    git:
      provider: ""
      owner: ""
      repo: ""
  # Empty-name (V124-4.2 case still needs to keep passing). NOTE: owner/repo
  # are intentionally empty so the FileStore.load auto-derive (which renames
  # ""/"default" to owner/repo) does NOT promote this entry to a non-empty
  # name. This is the exact shape V124-4.2 already filters.
  - name: ""
    git:
      provider: github
      owner: ""
      repo: ""
  # Provider set but per-provider identifiers all empty (github).
  - name: github-no-identifier
    git:
      provider: github
      owner: ""
      repo: ""
      repo_url: ""
  # Provider set but per-provider identifiers all empty (azuredevops).
  - name: azure-no-identifier
    git:
      provider: azuredevops
      organization: ""
      project: ""
      repository: ""
      repo_url: ""
  # Unsupported provider value.
  - name: gitlab-not-supported
    git:
      provider: gitlab
      owner: o
      repo: r
  # The only legitimate record — must survive.
  - name: real-conn
    git:
      provider: github
      owner: owner
      repo: repo
`)
	f, err := os.CreateTemp("", "sharko-bug022-fixture-*.yaml")
	if err != nil {
		t.Fatalf("create temp fixture: %v", err)
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(fixture); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	f.Close()

	store := config.NewFileStore(f.Name())
	connSvc := service.NewConnectionService(store)

	resp, err := connSvc.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(resp.Connections) != 1 {
		names := make([]string, len(resp.Connections))
		for i, c := range resp.Connections {
			names[i] = c.Name
		}
		t.Fatalf("expected 1 connection (5 garbage skipped), got %d: %v", len(resp.Connections), names)
	}
	if resp.Connections[0].Name != "real-conn" {
		t.Errorf("expected real-conn to remain, got %q", resp.Connections[0].Name)
	}
}

// TestMissingRequiredConnectionFields covers the helper directly (the same
// helper is used by both the create-time validator and the read-side guard,
// so we want unit-level coverage independent of the API surface).
func TestMissingRequiredConnectionFields(t *testing.T) {
	tests := []struct {
		name string
		conn models.Connection
		want []string
	}{
		{
			name: "valid github with owner+repo",
			conn: models.Connection{
				Name: "ok",
				Git:  models.GitRepoConfig{Provider: "github", Owner: "o", Repo: "r"},
			},
			want: nil,
		},
		{
			name: "valid github with repo_url",
			conn: models.Connection{
				Name: "ok",
				Git:  models.GitRepoConfig{Provider: "github", RepoURL: "https://github.com/o/r"},
			},
			want: nil,
		},
		{
			name: "valid azuredevops with org+project+repository",
			conn: models.Connection{
				Name: "ok",
				Git:  models.GitRepoConfig{Provider: "azuredevops", Organization: "o", Project: "p", Repository: "r"},
			},
			want: nil,
		},
		{
			name: "empty everything (BUG-022 garbage)",
			conn: models.Connection{Name: "default", Git: models.GitRepoConfig{}},
			want: []string{"git.provider"},
		},
		{
			name: "empty name only",
			conn: models.Connection{Name: "", Git: models.GitRepoConfig{Provider: "github", Owner: "o", Repo: "r"}},
			want: []string{"name"},
		},
		{
			name: "github missing identifier",
			conn: models.Connection{Name: "n", Git: models.GitRepoConfig{Provider: "github"}},
			want: []string{"git.owner_repo_or_repo_url"},
		},
		{
			name: "azuredevops missing identifier",
			conn: models.Connection{Name: "n", Git: models.GitRepoConfig{Provider: "azuredevops"}},
			want: []string{"git.azure_repo_or_repo_url"},
		},
		{
			name: "unsupported provider",
			conn: models.Connection{Name: "n", Git: models.GitRepoConfig{Provider: "gitlab"}},
			want: []string{"git.provider_unsupported:gitlab"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := service.MissingRequiredConnectionFieldsForTest(tt.conn)
			if len(got) != len(tt.want) {
				t.Fatalf("missing fields = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("missing[%d] = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// V124-10 / BUG-028 — auto-derive git.provider from the URL host when the
// caller didn't supply one.
//
// Background: V124-4.2 made git.provider required, but the FirstRunWizard's
// payload only carries repo_url + token (no provider field). The maintainer's
// 2026-05-08 walkthrough hit "git.provider is required" at the step 3 → 4
// transition with a real github.com URL. The fix derives the provider from
// the URL host before V124-4.2's required-field check runs.

// TestHandleCreateConnection_AutoDeriveProvider_GitHub — wizard's exact
// payload shape (repo_url + token, no explicit provider) must succeed for a
// github.com URL. The stored connection should have git_provider="github".
func TestHandleCreateConnection_AutoDeriveProvider_GitHub(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			RepoURL: "https://github.com/MoranWeissman/sharko-smoke-addons",
			Token:   "fake-token-for-test",
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (V124-10: auto-derive must allow no-provider payload)\nbody: %s", w.Code, w.Body.String())
	}
}

// TestHandleCreateConnection_AutoDeriveProvider_GitHubSubdomain — *.github.com
// (e.g. api.github.com) also auto-derives to "github". The maintainer's
// repos may use enterprise subdomains.
func TestHandleCreateConnection_AutoDeriveProvider_GitHubSubdomain(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			RepoURL: "https://api.github.com/foo/bar",
			Token:   "fake-token",
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 for *.github.com subdomain\nbody: %s", w.Code, w.Body.String())
	}
}

// TestHandleCreateConnection_AutoDeriveProvider_AzureDevOps — dev.azure.com
// URL with full /_git/repo path auto-derives to "azuredevops".
func TestHandleCreateConnection_AutoDeriveProvider_AzureDevOps(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			RepoURL: "https://dev.azure.com/myorg/myproj/_git/myrepo",
			Token:   "fake-pat",
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 for dev.azure.com\nbody: %s", w.Code, w.Body.String())
	}
}

// TestHandleCreateConnection_AutoDeriveProvider_LegacyVisualStudio — the
// pre-Microsoft Azure DevOps host (org.visualstudio.com) is still in the
// wild for older tenants. Must auto-derive to "azuredevops".
func TestHandleCreateConnection_AutoDeriveProvider_LegacyVisualStudio(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			RepoURL: "https://myorg.visualstudio.com/myproj/_git/myrepo",
			Token:   "fake-pat",
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 for legacy *.visualstudio.com\nbody: %s", w.Code, w.Body.String())
	}
}

// TestHandleCreateConnection_AutoDeriveProvider_UnsupportedHost — gitlab.com
// (and any other non-whitelisted host) must reject with a 400 naming the
// host. This is the explicit acceptance path that prevents derivation from
// silently classifying unknown hosts as GitHub Enterprise (which
// ParseRepoURL would do — see deriveProviderFromURL doc).
func TestHandleCreateConnection_AutoDeriveProvider_UnsupportedHost(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			RepoURL: "https://gitlab.com/foo/bar",
			Token:   "fake",
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for unsupported host\nbody: %s", w.Code, w.Body.String())
	}
	var resp map[string]string
	_ = json.NewDecoder(w.Body).Decode(&resp)
	// LO-128: one whole sentence that names the host and the three providers.
	const want = `Sharko cannot tell which Git provider runs at "gitlab.com". Set the Git provider to one of the three Sharko works with: github, azuredevops or gitea. Then try again.`
	if resp["error"] != want {
		t.Errorf("error body:\n got: %q\nwant: %q", resp["error"], want)
	}
	if strings.Contains(resp["error"], "unsupported git host") {
		t.Errorf("the old words 'unsupported git host' came back: %q", resp["error"])
	}
}

// TestHandleCreateConnection_AutoDeriveProvider_OperatorWins — when the
// operator explicitly sets git.provider, derivation MUST NOT overwrite it
// even if the URL host disagrees. This preserves the contract that
// explicit values always take precedence.
func TestHandleCreateConnection_AutoDeriveProvider_OperatorWins(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	// Operator explicitly says "github" with a URL that the URL parser
	// would classify as github anyway — the test value here is that the
	// derivation code path never runs (Provider is already set).
	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			Provider: models.GitProviderAzureDevOps,
			RepoURL:  "https://dev.azure.com/org/proj/_git/repo",
			Token:    "fake-pat",
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (operator-supplied provider must succeed)\nbody: %s", w.Code, w.Body.String())
	}
}

// TestHandleCreateConnection_AutoDeriveProvider_ExplicitInvalidStillRejected
// — when the operator sets an UNSUPPORTED explicit provider value, derivation
// is skipped (operator wins) and the existing whitelist validator surfaces
// the bad value. This locks the order: derivation does NOT mask a bad
// explicit input by overwriting it with a derived value.
func TestHandleCreateConnection_AutoDeriveProvider_ExplicitInvalidStillRejected(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			Provider: "gitlab", // unsupported explicit value
			RepoURL:  "https://github.com/foo/bar",
			Token:    "fake",
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (explicit unsupported provider must surface from validator)\nbody: %s", w.Code, w.Body.String())
	}
	var resp map[string]string
	_ = json.NewDecoder(w.Body).Decode(&resp)
	if !strings.Contains(resp["error"], "gitlab") {
		t.Errorf("error body should echo the bad value (validator path, not derivation path), got: %q", resp["error"])
	}
}

// TestHandleCreateConnection_AutoDeriveProvider_NoURLNoProvider —
// when neither an explicit provider nor a repo_url is supplied, derivation
// is skipped (the repo_url == "" guard) and V124-4.2's required-field
// validator surfaces "git.provider is required". This locks the contract
// that derivation is purely additive — it cannot suppress an existing 400.
func TestHandleCreateConnection_AutoDeriveProvider_NoURLNoProvider(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			Token: "fake",
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (no URL + no provider must still fail validation)", w.Code)
	}
	var resp map[string]string
	_ = json.NewDecoder(w.Body).Decode(&resp)
	assertGitProviderMissingSentence(t, resp["error"])
}

// TestHandleCreateConnection_AutoDeriveProvider_MalformedURL —
// a syntactically broken URL (no host) returns 400 from the URL parser
// rather than crashing or falling through to the required-field validator.
func TestHandleCreateConnection_AutoDeriveProvider_MalformedURL(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			RepoURL: "not-a-url",
			Token:   "fake",
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for malformed URL", w.Code)
	}
}

// TestHandleUpdateConnection_AutoDeriveProvider_GitHub — PUT goes through
// the same Create() service path so derivation must apply on update too.
// (The handler overlays empty token fields from the saved connection then
// calls Create — see handleUpdateConnection.)
func TestHandleUpdateConnection_AutoDeriveProvider_GitHub(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			RepoURL: "https://github.com/owner/repo",
			Token:   "fake",
		},
	})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/connections/owner-repo", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (PUT must auto-derive provider too)\nbody: %s", w.Code, w.Body.String())
	}
}

// TestHandleUpdateConnection_GitOpsOnlySave — walk finding: the GitOps
// Settings and Secrets Provider pages in the UI call this same PUT endpoint
// to save only their own section, and never send git identity fields (they
// cannot reconstruct a self-hosted Gitea's repo_url/host, and GET
// /connections never exposes it). Before the fix, a request with no git
// identity fields fell through to "git.provider is required" for a stored
// Gitea connection (github/azuredevops accidentally survived because their
// URLs are reconstructible from public-SaaS hosts) — and even where it did
// not 400, sending a zero-valued argocd block silently flipped a verified
// (insecure: false) ArgoCD connection to insecure: true.
//
// This table drives all three providers through: create with a full git
// config, then PUT with ONLY a gitops block (the exact shape the GitOps
// Settings page sends), and assert (a) 200, not 400, and (b) the saved git
// config — including fields the client cannot know, like Gitea's repo_url —
// comes back byte-for-byte unchanged.
func TestHandleUpdateConnection_GitOpsOnlySave(t *testing.T) {
	cases := []struct {
		name string
		git  models.GitRepoConfig
	}{
		{
			name: "github",
			git: models.GitRepoConfig{
				Provider: models.GitProviderGitHub,
				RepoURL:  "https://github.com/prod-org/prod-repo",
				Token:    "gh-token",
			},
		},
		{
			name: "azuredevops",
			git: models.GitRepoConfig{
				Provider: models.GitProviderAzureDevOps,
				RepoURL:  "https://dev.azure.com/prod-org/prod-project/_git/prod-repo",
				PAT:      "ado-pat",
			},
		},
		{
			name: "gitea",
			git: models.GitRepoConfig{
				Provider: models.GitProviderGitea,
				// Self-hosted, arbitrary host — the exact shape GET
				// /connections cannot round-trip (only owner/repo is
				// exposed, never the host).
				RepoURL: "https://git.internal.example.org/prod-org/prod-repo",
				Token:   "gitea-token",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newIsolatedTestServer(t)
			router := NewRouter(srv, nil)

			connName := "conn-" + tc.name
			createBody, _ := json.Marshal(models.CreateConnectionRequest{
				Name: connName,
				Git:  tc.git,
				Argocd: models.ArgocdConfig{
					ServerURL: "https://argocd." + tc.name + ".example.org",
					Namespace: "argocd",
					Insecure:  false, // verified TLS — must survive the save below
				},
			})
			createReq := httptest.NewRequest(http.MethodPost, "/api/v1/connections/", bytes.NewReader(createBody))
			createReq.Header.Set("Content-Type", "application/json")
			createW := httptest.NewRecorder()
			router.ServeHTTP(createW, createReq)
			if createW.Code != http.StatusCreated {
				t.Fatalf("create status = %d, want 201 (body=%s)", createW.Code, createW.Body.String())
			}

			// The GitOps Settings page's exact payload shape: name + gitops
			// only, no git/argocd/provider blocks at all.
			updateBody, _ := json.Marshal(map[string]interface{}{
				"name": connName,
				"gitops": map[string]interface{}{
					"base_branch": "develop",
				},
			})
			updateReq := httptest.NewRequest(http.MethodPut, "/api/v1/connections/"+connName, bytes.NewReader(updateBody))
			updateReq.Header.Set("Content-Type", "application/json")
			updateW := httptest.NewRecorder()
			router.ServeHTTP(updateW, updateReq)

			if updateW.Code != http.StatusOK {
				t.Fatalf("update status = %d, want 200 (body=%s)", updateW.Code, updateW.Body.String())
			}

			saved, err := srv.connSvc.GetConnection(connName)
			if err != nil || saved == nil {
				t.Fatalf("GetConnection after update: %v", err)
			}
			if saved.Git.Provider != tc.git.Provider {
				t.Errorf("git.provider = %q, want %q (must not be wiped by a gitops-only save)", saved.Git.Provider, tc.git.Provider)
			}
			if saved.Git.RepoURL != tc.git.RepoURL {
				t.Errorf("git.repo_url = %q, want %q", saved.Git.RepoURL, tc.git.RepoURL)
			}
			if saved.Argocd.Insecure {
				t.Errorf("argocd.insecure = true, want false (gitops-only save must not touch it)")
			}
			if saved.Argocd.ServerURL == "" {
				t.Errorf("argocd.server_url was wiped by a gitops-only save")
			}
			if saved.GitOps == nil || saved.GitOps.BaseBranch != "develop" {
				t.Errorf("gitops.base_branch = %+v, want develop (the field the save DID intend to change)", saved.GitOps)
			}
		})
	}
}

// LO-128: a save with no Git provider answers one whole sentence that names
// the three providers by the values the API takes, not a field path.
const wantGitProviderMissing = "The Git provider is missing. Set it to one of the three Sharko works with: github, azuredevops or gitea."

func assertGitProviderMissingSentence(t *testing.T, got string) {
	t.Helper()
	if got != wantGitProviderMissing {
		t.Errorf("error body:\n got: %q\nwant: %q", got, wantGitProviderMissing)
	}
	if strings.Contains(got, "git.provider is required") {
		t.Errorf("the old field-path words came back: %q", got)
	}
}
