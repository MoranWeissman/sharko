package orchestrator

import (
	"context"
	"strings"
	"testing"
)

// I2: the Settings item that holds the Git repository is named "Connection".
// The sentence used to say "Settings → Connections", a name the page never had.
func TestInitWithNoRepoURL_NamesSettingsConnection_I2(t *testing.T) {
	const want = "this connection has no Git repository URL, so there is nothing to initialize. Set it on the connection (Settings → Connection), or with the SHARKO_CONN_GIT_REPO_URL setting"
	cfg := defaultGitOps()
	cfg.RepoURL = ""
	orch := New(nil, defaultCreds(), newMockArgocd(), newMockGitProvider(), cfg, defaultPaths(), testTemplateFS())

	_, err := orch.InitRepo(context.Background(), InitRepoRequest{})
	if err == nil || err.Error() != want {
		t.Fatalf("InitRepo error = %v, want exactly %q", err, want)
	}
	_, err = orch.CollectBootstrapFiles(context.Background())
	if err == nil || err.Error() != want {
		t.Fatalf("CollectBootstrapFiles error = %v, want exactly %q", err, want)
	}
	if strings.Contains(err.Error(), "Settings → Connections") {
		t.Fatalf("still names the old Settings item: %v", err)
	}
}
