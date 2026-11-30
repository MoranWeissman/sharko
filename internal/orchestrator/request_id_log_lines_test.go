package orchestrator

// SERVER-1, the log half, for the upgrade steps. The upgrade answers that stop
// on an unreadable catalog or a broken cluster file are 502s that hand the
// person a request_id, and the reason stays in the server log. That log line
// is only findable when it carries the same request_id. Each case here runs
// the upgrade with a request_id in the context and looks for the log line
// that names the step together with that id.

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/models"
)

const upgradeLogRequestID = "req-upgrade-0123456789ab"

// captureServeChainLogs sends slog to a buffer, through the same handler
// chain `sharko serve` installs, until the test ends. The one log capture for
// this package's request-id tests. Not safe under t.Parallel().
func captureServeChainLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	slog.SetDefault(slog.New(logging.NewHandler(&buf, slog.LevelDebug)))
	return &buf
}

func assertLogLineCarriesRequestID(t *testing.T, buf *bytes.Buffer, msg string) {
	t.Helper()
	wantID := `"request_id":"` + upgradeLogRequestID + `"`
	sawMsg := false
	for _, line := range strings.Split(buf.String(), "\n") {
		if !strings.Contains(line, `"msg":"`+msg+`"`) {
			continue
		}
		sawMsg = true
		if strings.Contains(line, wantID) {
			return
		}
	}
	if !sawMsg {
		t.Fatalf("no log line %q was written; log:\n%s", msg, buf.String())
	}
	t.Errorf("the log line %q has no request_id %s; log:\n%s", msg, upgradeLogRequestID, buf.String())
}

func TestUpgradeLogLinesCarryTheRequestID_SERVER1(t *testing.T) {
	ctx := logging.WithRequestID(context.Background(), upgradeLogRequestID)

	t.Run("one cluster, catalog cannot be read", func(t *testing.T) {
		buf := captureServeChainLogs(t)
		git := newMockGitProvider()
		_ = seedPodinfoV4Repo(t, git, "6.7.1")
		seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
		orch := New(nil, nil, newMockArgocd(), catalogReadFails{git}, defaultGitOps(), defaultPaths(), nil)
		if _, err := orch.UpgradeAddon(ctx, UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0", Cluster: "spoke-1", DryRun: true}); err == nil {
			t.Fatal("an unreadable catalog must stop the upgrade")
		}
		assertLogLineCarriesRequestID(t, buf, "cluster upgrade: could not read the catalog")
	})

	t.Run("all clusters, catalog cannot be read", func(t *testing.T) {
		buf := captureServeChainLogs(t)
		git := newMockGitProvider()
		_ = seedPodinfoV4Repo(t, git, "6.7.1")
		seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
		orch := New(nil, nil, newMockArgocd(), catalogReadFails{git}, defaultGitOps(), defaultPaths(), nil)
		if _, err := orch.UpgradeAddon(ctx, UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0", DryRun: true}); err == nil {
			t.Fatal("an unreadable catalog must stop the upgrade")
		}
		assertLogLineCarriesRequestID(t, buf, "all-clusters upgrade: could not read the catalog from Git")
	})

	t.Run("all clusters, catalog does not parse", func(t *testing.T) {
		buf := captureServeChainLogs(t)
		git := newMockGitProvider()
		orch := seedPodinfoV4Repo(t, git, "6.7.1")
		seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
		git.files[config.AddonCatalogPath] = []byte("addons: [\n")
		if _, err := orch.UpgradeAddon(ctx, UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0", DryRun: true}); err == nil {
			t.Fatal("a broken catalog must stop the upgrade")
		}
		assertLogLineCarriesRequestID(t, buf, "all-clusters upgrade: the catalog does not parse")
	})

	for _, tc := range []struct {
		name, cluster, msg string
	}{
		{"all clusters, a cluster file is broken", "", "all-clusters upgrade: a cluster file is not valid"},
		{"one cluster, its file is broken", "spoke-2", "cluster upgrade: a cluster file is not valid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureServeChainLogs(t)
			git := newMockGitProvider()
			orch := seedPodinfoV4Repo(t, git, "6.7.1")
			seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
			git.files[assignPath(t, "spoke-2")] = []byte("addons: [\n")
			if _, err := orch.UpgradeAddon(ctx, UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0", Cluster: tc.cluster}); err == nil {
				t.Fatal("a broken cluster file must stop the upgrade")
			}
			assertLogLineCarriesRequestID(t, buf, tc.msg)
		})
	}
}
