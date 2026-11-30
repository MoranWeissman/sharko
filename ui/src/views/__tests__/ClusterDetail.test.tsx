import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent, act, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { ClusterDetail, TOGGLE_NOTHING_CHANGED, TOGGLE_NO_PR_ERROR } from '@/views/ClusterDetail';
import { AuthContext } from '@/hooks/useAuth';
import type { TestClusterUnavailable } from '@/services/api';
import { ApiError } from '@/services/api';

// V125-1-10.5: render the view inside a fake admin AuthContext so admin-only
// actions (Test, Diagnose, Remove) are visible. The Test button lives behind
// `<RoleGuard roles={['admin', 'operator']}>` and is hidden by default in a
// raw render — without this provider the button-driven test cases fail to
// find the click target.
const adminAuth = {
  token: 'test-token',
  username: 'admin',
  role: 'admin',
  login: vi.fn(),
  logout: vi.fn(),
  isAuthenticated: true,
  isAdmin: true,
  loading: false,
  error: null,
};

const mockNavigate = vi.fn();
vi.mock('react-router-dom', async () => {
  const actual = await vi.importActual('react-router-dom');
  return {
    ...actual,
    useNavigate: () => mockNavigate,
  };
});

const mockGetClusterComparison = vi.fn();
const mockTestClusterConnection = vi.fn();
const mockFetchTrackedPRs = vi.fn();
const mockDeregisterCluster = vi.fn();
const mockUpdateClusterAddons = vi.fn();
const mockUpdateClusterSettings = vi.fn();
const mockGetAddonCatalog = vi.fn();
const mockRestartAddonSync = vi.fn();
const mockGetClusterHistory = vi.fn();
const mockGetClusterChanges = vi.fn();
// Managed cluster secret panel (walk day 4 locks, S1) — Refresh calls
// reconcileCluster, Sync (behind its confirm modal) calls
// resyncClusterLabels. Default to resolved no-ops; per-test overrides drive
// the toolbar assertions below.
const mockReconcileCluster = vi.fn().mockResolvedValue({});
const mockResyncClusterLabels = vi.fn().mockResolvedValue({ message: 'Synced.' });
// UnregisterConsequencesPanel (story 6.5 / v4-wave2 review confirm-gate
// fix) fetches this the moment the remove modal opens. Default to a
// quick, minimal resolve so existing remove-flow tests — which click
// Remove right after the modal appears — aren't left staring at a
// confirm button the ready-gate is still holding disabled.
const mockUnregisterConsequences = vi.fn().mockResolvedValue({
  cluster: 'prod-eu',
  summary: 'Nothing worth flagging.',
  confirmation_required: 'Nothing here has happened yet.',
  consequences: [],
});

// V2-cleanup-13: capture toast calls so the removal-feedback assertions can
// distinguish "cluster removed" (auto-merged) from "removal PR opened".
const mockShowToast = vi.fn();
vi.mock('@/components/ToastNotification', async () => {
  const actual = await vi.importActual<typeof import('@/components/ToastNotification')>(
    '@/components/ToastNotification',
  );
  return { ...actual, showToast: (...args: unknown[]) => mockShowToast(...args) };
});

vi.mock('@/services/api', async () => {
  // V125-1-10.5: keep `isTestClusterUnavailable` real so the view's
  // discriminator stays in sync with the API contract; only stub the
  // network call and the write helpers used by other actions on this page.
  const actual = await vi.importActual<typeof import('@/services/api')>('@/services/api');
  return {
    ...actual,
    api: {
      getClusterComparison: (...args: unknown[]) => mockGetClusterComparison(...args),
      getConnections: vi.fn().mockResolvedValue({ connections: [], active_connection: '' }),
      enableAddonOnCluster: vi.fn().mockResolvedValue({}),
      getAddonCatalog: (...args: unknown[]) => mockGetAddonCatalog(...args),
      restartAddonSync: (...args: unknown[]) => mockRestartAddonSync(...args),
      // V2-cleanup-39: AI-status is fetched once on mount to gate "Ask AI"
      // button rendering. Default to disabled so existing tests don't need
      // to assert on AI-specific elements.
      getAIStatus: vi.fn().mockResolvedValue({ enabled: false }),
      // getClusterHistory (the old ArgoCD sync-activity feed) is no longer
      // called from the Changes tab as of V2-cleanup-84.2, but the mock is
      // kept here in case other code paths still reach it.
      getClusterHistory: (...args: unknown[]) => mockGetClusterHistory(...args),
      // V2-cleanup-84.2: the Changes tab's "Completed changes" half is
      // CompletedChangesPanel, which calls api.getClusterChanges directly.
      getClusterChanges: (...args: unknown[]) => mockGetClusterChanges(...args),
      // v4-wave2 8.1: Diagnostics also probes global connection health.
      testConnection: vi.fn().mockResolvedValue({ git: { status: 'ok' }, argocd: { status: 'ok' } }),
      testProvider: vi.fn().mockResolvedValue({ status: 'connected' }),
    },
    testClusterConnection: (...args: unknown[]) => mockTestClusterConnection(...args),
    unregisterConsequences: (...args: unknown[]) => mockUnregisterConsequences(...args),
    deregisterCluster: (...args: unknown[]) => mockDeregisterCluster(...args),
    updateClusterAddons: (...args: unknown[]) => mockUpdateClusterAddons(...args),
    updateClusterSettings: (...args: unknown[]) => mockUpdateClusterSettings(...args),
    // BUG-042: ClusterDetail now fetches /api/v1/prs?status=open&cluster=<name>
    // alongside the cluster comparison to overlay pending-PR badges on
    // addon rows. Default to an empty PR list so existing tests keep
    // observing the no-badges baseline; per-test overrides drive the
    // BUG-042 assertions below.
    fetchTrackedPRs: (...args: unknown[]) => mockFetchTrackedPRs(...args),
    reconcileCluster: (...args: unknown[]) => mockReconcileCluster(...args),
    resyncClusterLabels: (...args: unknown[]) => mockResyncClusterLabels(...args),
  };
});

const comparisonResponse = {
  cluster: {
    name: 'prod-eu',
    labels: { env: 'prod' },
    server_version: '1.28',
    connection_status: 'connected',
  },
  git_total_addons: 5,
  git_enabled_addons: 4,
  git_disabled_addons: 1,
  argocd_total_applications: 4,
  argocd_healthy_applications: 3,
  argocd_synced_applications: 4,
  argocd_degraded_applications: 0,
  argocd_out_of_sync_applications: 0,
  addon_comparisons: [
    {
      addon_name: 'ingress-nginx',
      git_configured: true,
      git_version: '4.7.0',
      git_enabled: true,
      environment_version: '4.7.0',
      custom_version: '4.6.0',
      has_version_override: true,
      argocd_deployed: true,
      argocd_deployed_version: '4.7.0',
      argocd_namespace: 'ingress',
      argocd_health_status: 'Healthy',
      status: 'healthy',
      issues: [],
    },
    {
      addon_name: 'cert-manager',
      git_configured: true,
      git_version: '1.12.0',
      git_enabled: true,
      environment_version: '1.12.0',
      has_version_override: false,
      argocd_deployed: false,
      status: 'missing_in_argocd',
      issues: [
        'Addon is configured in Git but not deployed in ArgoCD',
        'This may indicate a deployment issue',
      ],
    },
    {
      addon_name: 'prometheus',
      git_configured: true,
      git_version: '2.45.0',
      git_enabled: true,
      environment_version: '2.45.0',
      has_version_override: false,
      argocd_deployed: true,
      argocd_deployed_version: '2.44.0',
      argocd_namespace: 'monitoring',
      argocd_health_status: 'Degraded',
      status: 'unhealthy',
      issues: ['Health status is Degraded'],
    },
  ],
  total_healthy: 1,
  total_with_issues: 1,
  total_missing_in_argocd: 1,
  total_untracked_in_argocd: 0,
  total_disabled_in_git: 0,
};

function renderView(section?: string) {
  const initialEntry = section
    ? `/clusters/prod-eu?section=${section}`
    : '/clusters/prod-eu';
  // Wrap in a fake admin AuthContext so RoleGuard-protected actions
  // (Test, Diagnose, Remove) render. Existing tests that assert on
  // role-agnostic content keep working — RoleGuard only ever gates UI
  // additively.
  return render(
    <AuthContext.Provider value={adminAuth}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <Routes>
          <Route path="/clusters/:name" element={<ClusterDetail />} />
        </Routes>
      </MemoryRouter>
    </AuthContext.Provider>,
  );
}

describe('ClusterDetail', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockGetClusterComparison.mockResolvedValue(comparisonResponse);
    // BUG-042: default to "no pending PRs" so existing assertions don't
    // accidentally find a badge. Per-test overrides drive the badge cases.
    mockFetchTrackedPRs.mockResolvedValue({ prs: [] });
    // Default: secret-path save/preview resolves to a no-PR result.
    mockUpdateClusterSettings.mockResolvedValue({});
    // V2-cleanup-13: default removal returns an opened-but-not-merged PR.
    mockDeregisterCluster.mockResolvedValue({});
    // V2-cleanup-31: default apply-addons returns an empty result (no PR).
    mockUpdateClusterAddons.mockResolvedValue({});
    // V3-BUG-2: default catalog returns the addons present in comparisonResponse
    // (which represents a cluster with 3 enabled addons). Before V3-BUG-2, the
    // catalog fetch was lazy (triggered only when the picker opened), so tests
    // that never opened the picker didn't need catalog data. Now the catalog is
    // fetched eagerly on mount — if it returns empty, `noCatalog` becomes true
    // and hides the "Add addon" button + the enabled-addon rows, breaking
    // most existing tests. Per-test overrides can still replace this default.
    mockGetAddonCatalog.mockResolvedValue({
      addons: [
        { addon_name: 'ingress-nginx', version: '4.7.0' },
        { addon_name: 'cert-manager', version: '1.12.0' },
        { addon_name: 'prometheus', version: '2.45.0' },
      ],
    });
    // V2-cleanup-81.1: default to an empty change timeline so History-section
    // tests don't need to stub this unless they exercise the timeline itself.
    mockGetClusterHistory.mockResolvedValue({ history: [] });
    // V2-cleanup-84.2: default to an empty completed-changes list so Changes-
    // tab tests don't need to stub this unless they exercise that list.
    mockGetClusterChanges.mockResolvedValue({ changes: [] });
  });

  // V2-cleanup-8.3 introduced "Host Cluster Nodes" labelling; V2-cleanup-78.1
  // removed the card entirely — it reported the Sharko HOST cluster's node
  // count, not this target cluster's, which was misleading on a per-cluster
  // page. The fetch, state, and card are gone; nothing to assert here anymore.

  it('renders loading state initially', () => {
    mockGetClusterComparison.mockReturnValue(new Promise(() => {}));
    renderView();
    expect(screen.getByText('Loading cluster details...')).toBeInTheDocument();
  });

  it('renders error state on API failure', async () => {
    mockGetClusterComparison.mockRejectedValue(new Error('Server error'));
    renderView();

    await waitFor(() => {
      expect(screen.getByText('Server error')).toBeInTheDocument();
    });
  });

  it('renders cluster name in header', async () => {
    renderView();

    await waitFor(() => {
      expect(screen.getByText('prod-eu')).toBeInTheDocument();
    });
  });

  // V2-cleanup-78.1: opening a cluster now leads with its addons, not a
  // dissolved Overview tab. Cluster identity + version + connection live in
  // the persistent vitals ribbon, which renders on every section — including
  // the new default.
  it('shows the addons section by default, with the vitals ribbon showing cluster info', async () => {
    renderView();

    await waitFor(() => {
      expect(screen.getByText('prod-eu')).toBeInTheDocument();
    });

    // Vitals ribbon shows cluster version.
    expect(screen.getByText('Cluster Version')).toBeInTheDocument();
    expect(screen.getByText('1.28')).toBeInTheDocument();

    // Addons is the default section — the addons table renders without
    // clicking anything in the nav.
    expect(screen.getByText('All Addons')).toBeInTheDocument();
    expect(screen.getAllByText('ingress-nginx').length).toBeGreaterThan(0);
  });

  it('renders cluster detail with stat cards and comparison table on addons section', async () => {
    renderView('addons');

    await waitFor(() => {
      expect(screen.getByText('prod-eu')).toBeInTheDocument();
    });

    // Stat cards — zero-count cards (Not managed, Not Enabled) are hidden.
    // Names follow the V2-cleanup-61.2 canonical vocabulary.
    expect(screen.getByText('All Addons')).toBeInTheDocument();
    expect(screen.getByText('Healthy')).toBeInTheDocument();
    expect(screen.getByText('With Issues')).toBeInTheDocument();
    expect(screen.getAllByText('Missing from ArgoCD').length).toBeGreaterThanOrEqual(1);
    // Not managed (0) and Not Enabled (0) should be hidden
    expect(screen.queryByText('Not managed')).not.toBeInTheDocument();
    expect(screen.queryByText('Not Enabled')).not.toBeInTheDocument();

    // Table rows
    expect(screen.getAllByText('ingress-nginx').length).toBeGreaterThan(0);
    expect(screen.getAllByText('cert-manager').length).toBeGreaterThan(0);
    expect(screen.getAllByText('prometheus').length).toBeGreaterThan(0);

    // Version override shown as Declared (Git) (LW-20)
    expect(screen.getByText('4.6.0')).toBeInTheDocument();

    // LW-20: Issues are now in a popover, shows "1 error" chip for prometheus
    expect(screen.getByText('1 error')).toBeInTheDocument();
  });

  it('calls API with cluster name from route params', async () => {
    renderView();

    await waitFor(() => {
      expect(mockGetClusterComparison).toHaveBeenCalledWith('prod-eu');
    });
  });

  it('filters addons by clicking stat card', async () => {
    renderView('addons');

    await waitFor(() => {
      expect(screen.getAllByText('ingress-nginx').length).toBeGreaterThan(0);
    });

    // Click "Healthy" stat card
    const healthyCard = screen.getByText('Healthy').closest('[role="button"]');
    expect(healthyCard).toBeTruthy();
    fireEvent.click(healthyCard!);

    // Only healthy addon should show in the comparison table. Scoped to
    // the table itself (not `screen`) because the addon names also appear,
    // unfiltered, in the separate "Manage Addons" toggle panel further
    // down the page — that panel isn't touched by the table's stat-card
    // filter, so a page-wide query would see cert-manager/prometheus there
    // regardless of whether the table filtered correctly.
    const table = screen.getByRole('table');
    expect(within(table).getAllByText('ingress-nginx').length).toBeGreaterThan(0);
    expect(within(table).queryByText('cert-manager')).not.toBeInTheDocument();
    expect(within(table).queryByText('prometheus')).not.toBeInTheDocument();
  });

  it('navigates back when clicking back button', async () => {
    renderView();

    await waitFor(() => {
      expect(screen.getByText('prod-eu')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Back to Clusters Overview'));
    expect(mockNavigate).toHaveBeenCalledWith('/clusters');
  });

  it('LW-20: issues appear in popover when clicking the error chip', async () => {
    const user = userEvent.setup();
    renderView('addons');

    await waitFor(() => {
      expect(screen.getAllByText('cert-manager').length).toBeGreaterThan(0);
    });

    // LW-20: cert-manager has 2 issues, should show "2 errors" chip
    const chip = screen.getByText('2 errors');
    expect(chip).toBeInTheDocument();

    // Click the chip to open the popover
    await user.click(chip);

    // Issues should now be visible in the popover
    await waitFor(() => {
      expect(
        screen.getByText('Addon is configured in Git but not deployed in ArgoCD'),
      ).toBeInTheDocument();
      expect(
        screen.getByText('This may indicate a deployment issue'),
      ).toBeInTheDocument();
    });
  });

  // V2-cleanup-78.1: the Overview tab is dissolved — Addons, Config, History,
  // and the new admin-relevant Settings section remain.
  it('shows nav panel with section items (no Overview — dissolved)', async () => {
    renderView();

    await waitFor(() => {
      expect(screen.getByText('prod-eu')).toBeInTheDocument();
    });

    // Nav panel items should be visible. "Addons" also appears as the
    // section heading since it's the default section now — assert at
    // least one match rather than a single unique one.
    expect(screen.getAllByText('Addons').length).toBeGreaterThan(0);
    expect(screen.getByText('Config')).toBeInTheDocument();
    // V2-cleanup-84.2: nav label renamed History -> Changes (the section
    // key stays 'history' to preserve deep links).
    expect(screen.getByText('Changes')).toBeInTheDocument();
    expect(screen.getByText('Settings')).toBeInTheDocument();
    expect(screen.queryByText('Overview')).not.toBeInTheDocument();
  });

  // V2-cleanup-81.1: every cluster change is a PR, so the standalone
  // "Pull Requests" tab duplicated History — it's gone. Open PRs now show
  // at the top of History instead.
  it('does not show a standalone Pull Requests nav tab', async () => {
    renderView();

    await waitFor(() => {
      expect(screen.getByText('prod-eu')).toBeInTheDocument();
    });

    expect(screen.queryByText('Pull Requests')).not.toBeInTheDocument();
  });

  it('switches away from and back to the addons section via nav', async () => {
    renderView();

    await waitFor(() => {
      expect(screen.getByText('prod-eu')).toBeInTheDocument();
    });

    // Addons is the default — the table is already visible with no clicks.
    expect(screen.getByText('All Addons')).toBeInTheDocument();
    expect(screen.getAllByText('ingress-nginx').length).toBeGreaterThan(0);

    // Click Settings in nav panel — addons table goes away.
    fireEvent.click(screen.getByText('Settings'));

    await waitFor(() => {
      expect(screen.queryByText('All Addons')).not.toBeInTheDocument();
    });

    // Click back to Addons — the table returns.
    fireEvent.click(screen.getByText('Addons'));

    await waitFor(() => {
      expect(screen.getByText('All Addons')).toBeInTheDocument();
    });
    expect(screen.getAllByText('ingress-nginx').length).toBeGreaterThan(0);
  });

  // BUG-042: the cluster→addons sub-page must show open pending-PR
  // badges inline on each addon row. The Sharko GitOps model opens a PR
  // for every addon enable / disable / upgrade — before this fix the
  // operator only saw the merged-state addon list and had to switch to
  // the cluster's PRs section to learn that work was in flight.
  describe('BUG-042: pending PR badges on cluster addons sub-page', () => {
    it('renders one badge per open PR targeting an addon on this cluster', async () => {
      mockFetchTrackedPRs.mockResolvedValueOnce({
        prs: [
          {
            pr_id: 4242,
            pr_url: 'https://github.com/example/repo/pull/4242',
            pr_branch: 'sharko/addon-upgrade-ingress-nginx-prod-eu',
            pr_title: 'Upgrade ingress-nginx to 4.8.0 on prod-eu',
            cluster: 'prod-eu',
            addon: 'ingress-nginx',
            operation: 'addon-upgrade',
            user: 'admin',
            source: 'sharko',
            created_at: '2026-05-20T10:00:00Z',
            last_status: 'open',
            last_polled_at: '2026-05-20T10:01:00Z',
          },
          {
            pr_id: 4243,
            pr_url: 'https://github.com/example/repo/pull/4243',
            pr_branch: 'sharko/addon-add-cert-manager-prod-eu',
            pr_title: 'Enable cert-manager on prod-eu',
            cluster: 'prod-eu',
            addon: 'cert-manager',
            operation: 'addon-add',
            user: 'admin',
            source: 'sharko',
            created_at: '2026-05-20T10:05:00Z',
            last_status: 'open',
            last_polled_at: '2026-05-20T10:06:00Z',
          },
        ],
      });

      renderView('addons');

      await waitFor(() => {
        expect(screen.getAllByText('ingress-nginx').length).toBeGreaterThan(0);
      });

      // Wait for the PR fetch to resolve and badges to render.
      await waitFor(() => {
        expect(screen.getAllByTestId('addon-pending-pr-badge').length).toBeGreaterThanOrEqual(2);
      });

      const badges = screen.getAllByTestId('addon-pending-pr-badge');
      // Two open PRs → two badges
      expect(badges).toHaveLength(2);

      // Each badge links to the PR with target="_blank" — click opens in a new tab.
      const prUrls = badges.map((b) => b.getAttribute('href'));
      expect(prUrls).toContain('https://github.com/example/repo/pull/4242');
      expect(prUrls).toContain('https://github.com/example/repo/pull/4243');
      for (const badge of badges) {
        expect(badge).toHaveAttribute('target', '_blank');
        expect(badge).toHaveAttribute('rel', expect.stringContaining('noopener'));
      }

      // The /prs fetch must be scoped to this cluster + open status so we
      // don't drag in noise from other clusters or merged PRs.
      expect(mockFetchTrackedPRs).toHaveBeenCalledWith(
        expect.objectContaining({ cluster: 'prod-eu', status: 'open' }),
      );
    });

    it('renders no badges when no open PRs match', async () => {
      // beforeEach already sets the empty default; this test is the
      // explicit regression guard for "happy path = no badges".
      renderView('addons');

      await waitFor(() => {
        expect(screen.getAllByText('ingress-nginx').length).toBeGreaterThan(0);
      });

      // Allow the PR fetch to resolve.
      await waitFor(() => {
        expect(mockFetchTrackedPRs).toHaveBeenCalled();
      });

      expect(screen.queryAllByTestId('addon-pending-pr-badge')).toHaveLength(0);
    });

    it('supports multiple open PRs against the same addon', async () => {
      // Rare but possible — e.g. an upgrade PR opened while a values
      // edit PR is still in flight. Both must render so the operator
      // can see (and resolve) both.
      mockFetchTrackedPRs.mockResolvedValueOnce({
        prs: [
          {
            pr_id: 1001,
            pr_url: 'https://github.com/example/repo/pull/1001',
            pr_branch: 'sharko/addon-upgrade-prometheus-prod-eu',
            pr_title: 'Upgrade prometheus to 2.46 on prod-eu',
            cluster: 'prod-eu',
            addon: 'prometheus',
            operation: 'addon-upgrade',
            user: 'admin',
            source: 'sharko',
            created_at: '2026-05-20T09:00:00Z',
            last_status: 'open',
            last_polled_at: '2026-05-20T09:01:00Z',
          },
          {
            pr_id: 1002,
            pr_url: 'https://github.com/example/repo/pull/1002',
            pr_branch: 'sharko/values-edit-prometheus-prod-eu',
            pr_title: 'Edit prometheus values on prod-eu',
            cluster: 'prod-eu',
            addon: 'prometheus',
            operation: 'values-edit',
            user: 'admin',
            source: 'sharko',
            created_at: '2026-05-20T09:10:00Z',
            last_status: 'open',
            last_polled_at: '2026-05-20T09:11:00Z',
          },
        ],
      });

      renderView('addons');

      await waitFor(() => {
        expect(screen.getAllByText('prometheus').length).toBeGreaterThan(0);
      });

      await waitFor(() => {
        expect(screen.getAllByTestId('addon-pending-pr-badge').length).toBe(2);
      });

      // Both badges link to their respective PRs.
      const badges = screen.getAllByTestId('addon-pending-pr-badge');
      const hrefs = badges.map((b) => b.getAttribute('href')).sort();
      expect(hrefs).toEqual([
        'https://github.com/example/repo/pull/1001',
        'https://github.com/example/repo/pull/1002',
      ]);
    });

    it('drops PRs without an addon attribution (e.g. cluster register/deregister)', async () => {
      // Cluster-scope PRs (register / deregister / init) appear in the
      // cluster PRs section, not on individual addon rows. The handler
      // dropped any pr.addon === undefined.
      mockFetchTrackedPRs.mockResolvedValueOnce({
        prs: [
          {
            pr_id: 9999,
            pr_url: 'https://github.com/example/repo/pull/9999',
            pr_branch: 'sharko/register-prod-eu',
            pr_title: 'Register cluster prod-eu',
            cluster: 'prod-eu',
            // no `addon` — cluster-scope PR
            operation: 'cluster-register',
            user: 'admin',
            source: 'sharko',
            created_at: '2026-05-20T08:00:00Z',
            last_status: 'open',
            last_polled_at: '2026-05-20T08:01:00Z',
          },
        ],
      });

      renderView('addons');

      await waitFor(() => {
        expect(screen.getAllByText('ingress-nginx').length).toBeGreaterThan(0);
      });

      await waitFor(() => {
        expect(mockFetchTrackedPRs).toHaveBeenCalled();
      });

      // No per-addon badges — the cluster-scope PR was correctly ignored.
      expect(screen.queryAllByTestId('addon-pending-pr-badge')).toHaveLength(0);
    });
  });

  // Walk day 5 finding: an addon whose enable PR hasn't merged yet has no
  // comparison row at all (git doesn't know about it until the PR lands),
  // so right after the operator clicks "Done" in the enable dialog they
  // saw nothing pending. Fix: render a pending row for any open PR whose
  // addon has no matching comparison entry.
  describe('walk day 5: pending-addon rows for addons with no comparison row yet', () => {
    it('renders a pending row for an open enable-PR whose addon has no comparison row', async () => {
      mockFetchTrackedPRs.mockResolvedValueOnce({
        prs: [
          {
            pr_id: 5001,
            pr_url: 'https://github.com/example/repo/pull/5001',
            pr_branch: 'sharko/addon-add-metrics-server-prod-eu',
            pr_title: 'Enable metrics-server on prod-eu',
            cluster: 'prod-eu',
            addon: 'metrics-server',
            operation: 'addon-add',
            user: 'admin',
            source: 'sharko',
            created_at: '2026-05-20T10:00:00Z',
            last_status: 'open',
            last_polled_at: '2026-05-20T10:01:00Z',
          },
        ],
      });

      renderView('addons');

      await waitFor(() => {
        expect(screen.getAllByText('ingress-nginx').length).toBeGreaterThan(0);
      });

      await waitFor(() => {
        expect(screen.getByTestId('pending-addon-row')).toBeInTheDocument();
      });

      const row = screen.getByTestId('pending-addon-row');
      expect(row.textContent).toContain('metrics-server');
      expect(row.textContent).toContain('Pending');
      expect(row.textContent).toContain('PR #5001');
      expect(row.textContent).toMatch(/merge to approve/i);

      // No fake health/version data — the addon isn't deployed yet.
      expect(row.textContent).not.toMatch(/healthy/i);

      // The pending badge inside the row links to the PR in a new tab.
      const badge = within(row).getByTestId('addon-pending-pr-badge');
      expect(badge).toHaveAttribute('href', 'https://github.com/example/repo/pull/5001');
      expect(badge).toHaveAttribute('target', '_blank');
    });

    it('does not render a pending row for an addon that already has a comparison row (badge only)', async () => {
      mockFetchTrackedPRs.mockResolvedValueOnce({
        prs: [
          {
            pr_id: 5002,
            pr_url: 'https://github.com/example/repo/pull/5002',
            pr_branch: 'sharko/addon-upgrade-ingress-nginx-prod-eu',
            pr_title: 'Upgrade ingress-nginx to 4.8.0 on prod-eu',
            cluster: 'prod-eu',
            addon: 'ingress-nginx',
            operation: 'addon-upgrade',
            user: 'admin',
            source: 'sharko',
            created_at: '2026-05-20T10:00:00Z',
            last_status: 'open',
            last_polled_at: '2026-05-20T10:01:00Z',
          },
        ],
      });

      renderView('addons');

      await waitFor(() => {
        expect(screen.getAllByTestId('addon-pending-pr-badge').length).toBeGreaterThan(0);
      });

      // ingress-nginx already has a comparison row, so no separate
      // ghost/pending row is rendered for it — just the inline badge.
      expect(screen.queryByTestId('pending-addon-row')).not.toBeInTheDocument();
    });

    it('the pending row disappears once the comparison contains the addon (PR merged)', async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      try {
        mockFetchTrackedPRs.mockResolvedValueOnce({
          prs: [
            {
              pr_id: 5003,
              pr_url: 'https://github.com/example/repo/pull/5003',
              pr_branch: 'sharko/addon-add-metrics-server-prod-eu',
              pr_title: 'Enable metrics-server on prod-eu',
              cluster: 'prod-eu',
              addon: 'metrics-server',
              operation: 'addon-add',
              user: 'admin',
              source: 'sharko',
              created_at: '2026-05-20T10:00:00Z',
              last_status: 'open',
              last_polled_at: '2026-05-20T10:01:00Z',
            },
          ],
        });

        renderView('addons');

        await waitFor(() => {
          expect(screen.getByTestId('pending-addon-row')).toBeInTheDocument();
        });

        // The PR merges: the next background refetch returns
        // metrics-server as a real comparison row and no more open PRs.
        mockGetClusterComparison.mockResolvedValue({
          ...comparisonResponse,
          addon_comparisons: [
            ...comparisonResponse.addon_comparisons,
            {
              addon_name: 'metrics-server',
              git_configured: true,
              git_version: '0.6.0',
              git_enabled: true,
              environment_version: '0.6.0',
              has_version_override: false,
              argocd_deployed: true,
              argocd_deployed_version: '0.6.0',
              argocd_namespace: 'kube-system',
              argocd_health_status: 'Healthy',
              status: 'healthy',
              issues: [],
            },
          ],
        });
        mockFetchTrackedPRs.mockResolvedValue({ prs: [] });

        // No active (deploying/sync_failing) addons in the fixture, so the
        // background poll runs every 30s.
        await act(async () => {
          vi.advanceTimersByTime(30_000);
          await Promise.resolve();
        });

        await waitFor(() => {
          expect(screen.getAllByText('metrics-server').length).toBeGreaterThan(0);
        });
        expect(screen.queryByTestId('pending-addon-row')).not.toBeInTheDocument();
      } finally {
        vi.useRealTimers();
      }
    }, 15_000);
  });

  // BUG-034: the connection-status banner copy must distinguish "Unknown"
  // (no observation yet) from an actual failure. Previously the banner
  // showed "ArgoCD Connection Failed" whenever connection_status was
  // anything other than "Successful" — including "Unknown", which is
  // simply the absence of an observation.
  describe('BUG-034: cluster status banner copy', () => {
    // V2-cleanup-85.1: argocd_connection_status: 'Unknown' + no server_url
    // (comparisonResponse.cluster has none) is exactly the "not connected
    // yet" case — the type badge, status badge, and this banner used to all
    // say "Unknown" independently. They now collapse into one banner and
    // the two badges are hidden, instead of the old standalone "Status
    // unknown" copy.
    it('renders "Not connected yet" banner (not "Connection Failed", not "Status unknown", no type/status badges) when argocd_connection_status is Unknown and there is no server URL', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        argocd_connection_status: 'Unknown',
        cluster_connection_state: '',
      });
      renderView();

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // The single collapsed banner must appear …
      expect(screen.getByText('Not connected yet')).toBeInTheDocument();
      // … and none of the redundant "Unknown" signals may appear alongside it.
      expect(screen.queryByText('ArgoCD status unknown')).not.toBeInTheDocument();
      expect(screen.queryByText('ArgoCD Connection Failed')).not.toBeInTheDocument();
      expect(screen.queryByText('Unknown')).not.toBeInTheDocument();
    });

    // The neutral "ArgoCD status unknown" banner is still used for the
    // narrower, non-redundant case: ArgoCD hasn't reported a status yet, but
    // Sharko does have a server URL for the cluster (so the type badge
    // resolves to something other than "Unknown" and isn't hidden). The
    // title names ArgoCD specifically (walk day 4 / S4) so it never reads
    // like a contradiction next to a StatusBadge showing Sharko's own
    // persisted test result.
    it('renders "ArgoCD status unknown" banner when argocd_connection_status is Unknown but a server URL is known', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        cluster: { ...comparisonResponse.cluster, server_url: 'https://prod-eu.eks.amazonaws.com' },
        argocd_connection_status: 'Unknown',
        cluster_connection_state: '',
      });
      renderView();

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      expect(screen.getByText('ArgoCD status unknown')).toBeInTheDocument();
      expect(screen.queryByText('Not connected yet')).not.toBeInTheDocument();
      expect(screen.queryByText('ArgoCD Connection Failed')).not.toBeInTheDocument();
    });

    it('renders "ArgoCD Connection Failed" banner when argocd_connection_status is a real failure', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        argocd_connection_status: 'Failed',
        argocd_connection_message: 'unable to reach apiserver',
        cluster_connection_state: '',
      });
      renderView();

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // Real failures still get the red Connection Failed banner with the
      // underlying reason.
      expect(screen.getByText('ArgoCD Connection Failed')).toBeInTheDocument();
      expect(screen.getByText('unable to reach apiserver')).toBeInTheDocument();
    });

    it('renders neither banner when argocd_connection_status is Successful', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        argocd_connection_status: 'Successful',
        cluster_connection_state: 'Successful',
      });
      renderView();

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      expect(screen.queryByText('ArgoCD status unknown')).not.toBeInTheDocument();
      expect(screen.queryByText('ArgoCD Connection Failed')).not.toBeInTheDocument();
    });
  });

  // ep4 round S, S2: Sharko could not get a new EKS sign-in token, but ArgoCD
  // still says its connection works (the old token still does). The page
  // shows the renewal problem in its own amber banner, and none of the red
  // "unreachable" / "connection failed" wording, and no "may be stale" line:
  // ArgoCD is connected and the addon health is live.
  describe('a failed EKS token renewal while ArgoCD is still connected (S2)', () => {
    const renewalSentence =
      'Sharko could not get a new sign-in token for this cluster, so ArgoCD will lose its connection to it soon. Check that Sharko can reach your secrets provider and AWS, then click Refresh EKS connection.';

    function expectNoRedConnectionWording() {
      expect(screen.queryByText('Cluster Unreachable — ArgoCD Connection Failed')).not.toBeInTheDocument();
      expect(screen.queryByText('ArgoCD Connection Failed')).not.toBeInTheDocument();
      expect(screen.queryByText('Cluster unreachable')).not.toBeInTheDocument();
      expect(screen.queryByText(/may be stale/)).not.toBeInTheDocument();
    }

    it('shows the amber renewal banner and no red banner', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        argocd_connection_status: 'Successful',
        cluster_connection_state: 'Successful',
        token_renewal_problem: renewalSentence,
      });
      renderView();
      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      const banner = screen.getByTestId('token-renewal-banner');
      expect(within(banner).getByText('ArgoCD is still connected, for now')).toBeInTheDocument();
      expect(within(banner).getByText(renewalSentence)).toBeInTheDocument();
      expectNoRedConnectionWording();
    });

    it('still no red banner when Sharko\'s own test also failed for the same reason', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        cluster: { ...comparisonResponse.cluster, sharko_status: 'Unreachable' },
        argocd_connection_status: 'Successful',
        cluster_connection_state: 'Successful',
        token_renewal_problem: renewalSentence,
      });
      renderView();
      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      expect(screen.getByTestId('token-renewal-banner')).toBeInTheDocument();
      expectNoRedConnectionWording();
    });

    it('a real ArgoCD failure keeps the old red banner, and no renewal banner', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        argocd_connection_status: 'Failed',
        argocd_connection_message: 'unable to reach apiserver',
        cluster_connection_state: '',
        token_renewal_problem: renewalSentence,
      });
      renderView();
      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      expect(screen.getByText('ArgoCD Connection Failed')).toBeInTheDocument();
      expect(screen.getByText('unable to reach apiserver')).toBeInTheDocument();
      expect(screen.queryByTestId('token-renewal-banner')).not.toBeInTheDocument();
    });

    it('no renewal problem: no renewal banner', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        argocd_connection_status: 'Successful',
        cluster_connection_state: 'Successful',
      });
      renderView();
      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });
      expect(screen.queryByTestId('token-renewal-banner')).not.toBeInTheDocument();
    });
  });

  // V125-1-10.5: per-error-code Test failure rendering. Story 10.3 added
  // typed `error_code` values to the structured 503 envelope returned by
  // POST /api/v1/clusters/{name}/test. The UI must render branch-specific
  // copy + an action link per code instead of a generic "Test failed".
  //
  // Cases:
  //   1. no_secrets_backend                 — REGRESSION GUARD for BUG-035
  //   2. argocd_provider_iam_required       — Story 10.3 new code
  //   3. argocd_provider_exec_unsupported   — Story 10.3 new code
  //   4. argocd_provider_unsupported_auth   — Story 10.3 new code
  //   5. NO error_code on 503               — REGRESSION GUARD for pre-Story-10.3 servers
  //   6. 200 success                        — REGRESSION GUARD for happy path
  describe('V125-1-10.5: per-error-code Test failure banner', () => {
    function unavailable(
      error_code: TestClusterUnavailable['error_code'],
      error: string,
    ): TestClusterUnavailable {
      return { unavailable: true, error_code, error };
    }

    async function clickTestAndWaitForBanner(testid?: string) {
      // Render the default (addons) section and click Test — the header
      // action buttons and test-result rendering are section-agnostic.
      renderView();
      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });
      const testBtn = screen.getByRole('button', { name: /^test connection$/i });
      fireEvent.click(testBtn);
      if (testid) {
        await waitFor(() => {
          expect(screen.getByTestId(testid)).toBeInTheDocument();
        });
      }
    }

    it('renders no_secrets_backend banner with Settings link (BUG-035 regression)', async () => {
      mockTestClusterConnection.mockResolvedValueOnce(
        unavailable(
          'no_secrets_backend',
          'Cluster connectivity test needs a secrets backend (ArgoCD, AWS Secrets Manager or Kubernetes Secrets). Choose one in Settings → Secrets Provider to turn testing on.',
        ),
      );
      await clickTestAndWaitForBanner('test-unavailable-banner');

      const banner = screen.getByTestId('test-unavailable-banner');
      expect(banner).toHaveAttribute('data-error-code', 'no_secrets_backend');
      expect(banner).toHaveTextContent('Cluster test unavailable');
      expect(banner).toHaveTextContent(/secrets backend/i);

      // I2: the secrets backend is chosen under Settings → Secrets Provider.
      const link = screen.getByRole('link', { name: /^Open Settings → Secrets Provider$/ });
      expect(link).toHaveAttribute('href', '/settings?section=secrets-provider');
      expect(screen.queryByRole('link', { name: /^Open Settings → Connection$/ })).not.toBeInTheDocument();
    });

    it('renders argocd_provider_iam_required banner with IAM setup guide link', async () => {
      mockTestClusterConnection.mockResolvedValueOnce(
        unavailable(
          'argocd_provider_iam_required',
          'cluster Secret references AWS IAM authentication; configure AWS credentials for the Sharko pod role',
        ),
      );
      await clickTestAndWaitForBanner('test-unavailable-banner');

      const banner = screen.getByTestId('test-unavailable-banner');
      expect(banner).toHaveAttribute('data-error-code', 'argocd_provider_iam_required');
      expect(banner).toHaveTextContent(/AWS IAM authentication/i);
      // Production framing — speaks to AWS-managed clusters generally, not
      // EKS-specific copy and never anchors on kind/minikube.
      expect(banner).toHaveTextContent(/AWS-managed clusters/i);
      expect(banner).not.toHaveTextContent(/kind|minikube/i);

      const link = screen.getByRole('link', { name: /Open IAM setup guide/i });
      expect(link).toHaveAttribute('href', 'https://sharko.readthedocs.io/en/latest/operator/aws-iam-cluster-auth/');
      expect(link.getAttribute('href')).not.toMatch(/^\/docs\//);
    });

    it('renders argocd_provider_exec_unsupported banner with NO action link', async () => {
      mockTestClusterConnection.mockResolvedValueOnce(
        unavailable(
          'argocd_provider_exec_unsupported',
          'cluster Secret uses execProviderConfig; exec-plugin auth is not supported in v1.x',
        ),
      );
      await clickTestAndWaitForBanner('test-unavailable-banner');

      const banner = screen.getByTestId('test-unavailable-banner');
      expect(banner).toHaveAttribute(
        'data-error-code',
        'argocd_provider_exec_unsupported',
      );
      expect(banner).toHaveTextContent(/exec-plugin auth/i);
      // The cloud-managed examples (gcloud / azure-cli / aws-iam-authenticator)
      // anchor the production concern.
      expect(banner).toHaveTextContent(/gcloud|azure-cli|aws-iam-authenticator/i);
      expect(banner).toHaveTextContent(
        'This cluster signs in with a helper program (for example gcloud, azure-cli or aws-iam-authenticator). Sharko cannot run helper programs yet, so it cannot test this cluster. Your other clusters are not affected.',
      );
      expect(banner).not.toHaveTextContent(/v1\.x/);
      expect(banner).not.toHaveTextContent(/tracked for v2/);
      expect(banner).not.toHaveTextContent(/kind|minikube/i);

      // No action link inside the banner.
      const linksInBanner = banner.querySelectorAll('a');
      expect(linksInBanner.length).toBe(0);
    });

    it('renders argocd_provider_unsupported_auth banner with NO action link', async () => {
      mockTestClusterConnection.mockResolvedValueOnce(
        unavailable(
          'argocd_provider_unsupported_auth',
          'cluster Secret has unrecognized auth shape',
        ),
      );
      await clickTestAndWaitForBanner('test-unavailable-banner');

      const banner = screen.getByTestId('test-unavailable-banner');
      expect(banner).toHaveAttribute(
        'data-error-code',
        'argocd_provider_unsupported_auth',
      );
      expect(banner).toHaveTextContent(/Unrecognized/i);
      expect(banner).toHaveTextContent(/argocd namespace/i);

      const linksInBanner = banner.querySelectorAll('a');
      expect(linksInBanner.length).toBe(0);
    });

    it('falls back to generic test-failure rendering when 503 envelope has no error_code (pre-Story-10.3 server)', async () => {
      // testClusterConnection's 503 path with no/unknown error_code throws
      // a plain Error today (legacy behaviour). The view renders that as a
      // generic Unreachable badge — it must NOT crash and must NOT show the
      // typed banner.
      mockTestClusterConnection.mockRejectedValueOnce(new Error('Service unavailable'));
      renderView();
      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });
      fireEvent.click(screen.getByRole('button', { name: /^test connection$/i }));

      await waitFor(() => {
        expect(screen.getByText('Service unavailable')).toBeInTheDocument();
      });
      expect(screen.queryByTestId('test-unavailable-banner')).not.toBeInTheDocument();
    });

    it('renders happy-path Connected badge when test succeeds (200 regression guard)', async () => {
      mockTestClusterConnection.mockResolvedValueOnce({
        reachable: true,
        success: true,
        server_version: 'v1.29.3',
        steps: [
          { name: 'Fetch credentials', status: 'pass' },
          { name: 'Fetch server version', status: 'pass' },
        ],
      });
      renderView();
      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });
      fireEvent.click(screen.getByRole('button', { name: /^test connection$/i }));

      await waitFor(() => {
        expect(screen.getByText(/Connected.*v1\.29\.3/)).toBeInTheDocument();
      });
      expect(screen.queryByTestId('test-unavailable-banner')).not.toBeInTheDocument();
    });

    // V2-cleanup-91.1/F5: the Test-connection result now lives in a modal
    // (TestConnectionModal), mirroring "Check permissions". Clicking the
    // button opens the modal and renders the same step-by-step result the
    // old inline panel showed.
    it('opens the Test connection modal and renders the step-by-step result (F5)', async () => {
      mockTestClusterConnection.mockResolvedValueOnce({
        reachable: true,
        success: true,
        server_version: 'v1.29.3',
        steps: [
          { name: 'Fetch credentials', status: 'pass' },
          { name: 'Fetch server version', status: 'pass' },
        ],
      });
      renderView();
      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // Modal is not mounted until the button is clicked.
      expect(screen.queryByTestId('test-connection-modal')).not.toBeInTheDocument();

      fireEvent.click(screen.getByRole('button', { name: /^test connection$/i }));

      // Modal opens, titled for this cluster, and shows the step rows +
      // Connected badge.
      await waitFor(() => {
        expect(screen.getByTestId('test-connection-modal')).toBeInTheDocument();
      });
      expect(screen.getByText('Test connection: prod-eu')).toBeInTheDocument();
      expect(screen.getByText('Fetch credentials')).toBeInTheDocument();
      expect(screen.getByText(/Connected.*v1\.29\.3/)).toBeInTheDocument();
    });
  });

  // V2-cleanup-13 → V2-cleanup-40: cluster removal uses the global auto-merge
  // setting (no per-flow checkbox). The dialog shows a muted hint linking to
  // Settings → GitOps instead.
  describe('V2-cleanup-40: removal uses global auto-merge (no per-flow checkbox)', () => {
    async function openRemoveModal() {
      renderView();
      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });
      fireEvent.click(screen.getByRole('button', { name: /Remove Cluster/i }));
      // The confirmation dialog appears.
      await waitFor(() => {
        expect(screen.getByText(/Remove cluster "prod-eu"\?/i)).toBeInTheDocument();
      });
      // Review fix — the confirm button stays disabled until
      // UnregisterConsequencesPanel has loaded. Wait for it so the
      // existing click-Remove-immediately flow in these tests keeps
      // working against a real (not accidentally-disabled) button.
      await waitFor(() => {
        expect(screen.getByRole('button', { name: /^Remove$/i })).not.toBeDisabled();
      });
    }

    // Ep3 dry run, finding 10: the Remove dialog does not say "cannot be
    // undone" (the panel under it says how to undo it by reverting the PR).
    it('says what the pull request does and drops "cannot be undone"', async () => {
      await openRemoveModal();
      expect(
        screen.getByText(
          'This opens a pull request that removes the cluster from your GitOps repo. Nothing changes until you merge it.',
        ),
      ).toBeInTheDocument();
      expect(screen.queryByText(/cannot be undone/i)).not.toBeInTheDocument();
    });

    it('does NOT render the "Merge PR automatically" toggle — global setting governs', async () => {
      await openRemoveModal();
      expect(screen.queryByLabelText(/Merge PR automatically/i)).not.toBeInTheDocument();
    });

    // Story G2: the auto-merge note replaces the old "global GitOps
    // setting" sentence.
    it('shows the auto-merge note instead', async () => {
      await openRemoveModal();
      expect(screen.getByTestId('auto-merge-note')).toBeInTheDocument();
      expect(screen.getByRole('link', { name: 'GitOps settings' })).toHaveAttribute('href', '/settings?section=gitops');
      expect(screen.queryByText(/global GitOps setting/i)).not.toBeInTheDocument();
    });

    // v4.0.4 review fix: a "failed" reply (HTTP 200) used to navigate away
    // as if the cluster had been removed.
    it('a "failed" reply stays on the page and shows the failure', async () => {
      mockDeregisterCluster.mockResolvedValue({
        status: 'failed',
        message: 'Git commit failed during cluster removal',
      });
      await openRemoveModal();
      fireEvent.click(screen.getByRole('button', { name: /^Remove$/i }));
      expect(await screen.findByText('Git commit failed during cluster removal')).toBeInTheDocument();
      expect(screen.getByText('prod-eu')).toBeInTheDocument();
    });

    it('does NOT send auto_merge — falls back to connection default', async () => {
      mockDeregisterCluster.mockResolvedValue({ git: { merged: true, pr_id: 7 } });
      await openRemoveModal();

      fireEvent.click(screen.getByRole('button', { name: /^Remove$/i }));

      await waitFor(() => {
        // Called with only the cluster name — no auto_merge arg.
        expect(mockDeregisterCluster).toHaveBeenCalledWith('prod-eu');
      });
    });

    // V3-D5: successful removal (both auto-merge and manual) navigates to
    // /clusters with the removalPR in router state — ClustersOverview shows
    // it as a dismissible note. Only failure stays on the detail page.
    it('merged: navigates to /clusters with removalPR state', async () => {
      mockDeregisterCluster.mockResolvedValue({
        git: { merged: true, pr_id: 7, pr_url: 'https://github.com/example/repo/pull/7' },
      });
      await openRemoveModal();
      fireEvent.click(screen.getByRole('button', { name: /^Remove$/i }));

      await waitFor(() => {
        expect(mockNavigate).toHaveBeenCalledWith('/clusters', {
          state: {
            removalPR: {
              cluster: 'prod-eu',
              pr_url: 'https://github.com/example/repo/pull/7',
              pr_id: 7,
              merged: true,
            },
          },
        });
      });
    });

    // LO-103: the line about the login left in AWS goes with the note.
    it('carries where the login stays in AWS to the Clusters page', async () => {
      const line =
        'Sharko does not delete this cluster\'s login. It stays in AWS Secrets Manager in region eu-west-1, under the name "prod-eu". Delete it there if you no longer need it. Until it is deleted in AWS, Test Secrets Store still counts it, and adding clusters from the secrets store offers this cluster again.';
      mockDeregisterCluster.mockResolvedValue({
        git: { merged: true, pr_id: 7, pr_url: 'https://github.com/example/repo/pull/7' },
        login_kept: line,
      });
      await openRemoveModal();
      fireEvent.click(screen.getByRole('button', { name: /^Remove$/i }));

      await waitFor(() => {
        expect(mockNavigate).toHaveBeenCalledWith('/clusters', {
          state: {
            removalPR: {
              cluster: 'prod-eu',
              pr_url: 'https://github.com/example/repo/pull/7',
              pr_id: 7,
              merged: true,
              login_kept: line,
            },
          },
        });
      });
    });

    it('open PR: navigates to /clusters with removalPR state', async () => {
      mockDeregisterCluster.mockResolvedValue({
        git: { merged: false, pr_id: 12, pr_url: 'https://github.com/example/repo/pull/12' },
      });
      await openRemoveModal();
      fireEvent.click(screen.getByRole('button', { name: /^Remove$/i }));

      await waitFor(() => {
        expect(mockNavigate).toHaveBeenCalledWith('/clusters', {
          state: {
            removalPR: {
              cluster: 'prod-eu',
              pr_url: 'https://github.com/example/repo/pull/12',
              pr_id: 12,
              merged: false,
            },
          },
        });
      });
    });

    it('failure: stays on the detail page and shows the error', async () => {
      mockDeregisterCluster.mockRejectedValue(new Error('Network error'));
      await openRemoveModal();
      fireEvent.click(screen.getByRole('button', { name: /^Remove$/i }));

      await waitFor(() => {
        expect(screen.getByText(/Network error/i)).toBeInTheDocument();
      });
      // Must NOT navigate away on failure.
      expect(mockNavigate).not.toHaveBeenCalled();
    });
  });

  // v4-wave2 review fix — no removing a cluster before the consequences
  // panel has actually rendered something. The confirm button must stay
  // disabled while UnregisterConsequencesPanel is still loading, and
  // unlock once it has (data OR error — either counts as "shown").
  // LO-51: the window offers the same choice the CLI has (--cleanup=git).
  describe('LO-51: remove window can keep the ArgoCD connection', () => {
    async function openRemove() {
      mockDeregisterCluster.mockResolvedValue({ git: { merged: false, pr_id: 1 } });
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      fireEvent.click(screen.getByRole('button', { name: /Remove Cluster/i }));
      await waitFor(() => expect(screen.getByText(/Remove cluster "prod-eu"\?/i)).toBeInTheDocument());
      await waitFor(() => expect(screen.getByRole('button', { name: /^Remove$/i })).not.toBeDisabled());
    }

    it('shows the exact choice text, unticked by default, and removes everything when left alone', async () => {
      await openRemove();
      expect(screen.getByText("Keep this cluster's connection in ArgoCD")).toBeInTheDocument();
      expect(
        screen.getByText(
          'Sharko stops managing the cluster, but ArgoCD keeps its login and anything it already runs there. Only the Sharko label comes off.',
        ),
      ).toBeInTheDocument();
      const box = screen.getByTestId('keep-argo-connection') as HTMLInputElement;
      expect(box.checked).toBe(false);
      fireEvent.click(screen.getByRole('button', { name: /^Remove$/i }));
      await waitFor(() => expect(mockDeregisterCluster).toHaveBeenCalledWith('prod-eu'));
    });

    // UI-3: the consequences above the box follow it.
    it('ticking the box asks for the consequences of keeping the connection', async () => {
      await openRemove();
      expect(mockUnregisterConsequences).toHaveBeenLastCalledWith('prod-eu', false);
      fireEvent.click(screen.getByTestId('keep-argo-connection'));
      await waitFor(() => expect(mockUnregisterConsequences).toHaveBeenLastCalledWith('prod-eu', true));
      fireEvent.click(screen.getByTestId('keep-argo-connection'));
      await waitFor(() => expect(mockUnregisterConsequences).toHaveBeenLastCalledWith('prod-eu', false));
    });

    it('ticking the box sends cleanup git (keep the connection)', async () => {
      await openRemove();
      fireEvent.click(screen.getByTestId('keep-argo-connection'));
      // The list is asked again for the new choice; Remove waits for it.
      await waitFor(() => expect(screen.getByRole('button', { name: /^Remove$/i })).not.toBeDisabled());
      fireEvent.click(screen.getByRole('button', { name: /^Remove$/i }));
      await waitFor(() =>
        expect(mockDeregisterCluster).toHaveBeenCalledWith('prod-eu', undefined, false, 'git'),
      );
    });
  });

  describe('remove-cluster confirm gate — UnregisterConsequencesPanel must load first', () => {
    it('the confirm button starts disabled and stays disabled while the consequences are still loading', async () => {
      let resolveConsequences: (v: unknown) => void = () => {};
      mockUnregisterConsequences.mockReturnValueOnce(new Promise((resolve) => { resolveConsequences = resolve; }));

      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      fireEvent.click(screen.getByRole('button', { name: /Remove Cluster/i }));
      await waitFor(() => expect(screen.getByText(/Remove cluster "prod-eu"\?/i)).toBeInTheDocument());

      const confirmBtn = screen.getByRole('button', { name: /^Remove$/i });
      expect(confirmBtn).toBeDisabled();
      fireEvent.click(confirmBtn);
      expect(mockDeregisterCluster).not.toHaveBeenCalled();

      // Unblock the fetch — now it should unlock.
      resolveConsequences({
        cluster: 'prod-eu',
        summary: 'Nothing worth flagging.',
        confirmation_required: 'Nothing here has happened yet.',
        consequences: [],
      });
      await waitFor(() => expect(confirmBtn).not.toBeDisabled());
    });

    it('a failed consequences fetch still unlocks the confirm button — the error IS the thing the user was shown', async () => {
      mockUnregisterConsequences.mockRejectedValueOnce(new Error('argocd unreachable'));

      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      fireEvent.click(screen.getByRole('button', { name: /Remove Cluster/i }));
      await waitFor(() => expect(screen.getByText(/Remove cluster "prod-eu"\?/i)).toBeInTheDocument());

      await waitFor(() => expect(screen.getByTestId('unregister-consequences-error')).toBeInTheDocument());
      // The error box renders in one pass; onReadyChange(true) fires from a
      // separate effect and only the PARENT's next render actually enables
      // the button. Wait for that propagation instead of asserting sync —
      // on a slow CI runner the two renders don't land in the same tick.
      await waitFor(() => expect(screen.getByRole('button', { name: /^Remove$/i })).not.toBeDisabled());
    });
  });

  // V3-TX-A3: "Preview changes" on every PR-opening operation. ClusterDetail
  // owns three PR-opening surfaces: remove-cluster (deregister), apply-changes
  // (updateClusterAddons), and update-cluster-settings (secret_path). Each gets
  // a Preview button that calls the op's dry-run, renders the DryRunResult, and
  // still requires a separate confirm to open the PR.
  describe('V3-TX-A3: Preview changes', () => {
    // Surface 2 — Remove cluster preview.
    it('remove-cluster: Preview calls deregisterCluster(dry-run) and renders deletions without removing', async () => {
      mockDeregisterCluster.mockImplementation((_name: string, _autoMerge: unknown, dryRun?: boolean) => {
        if (dryRun) {
          return Promise.resolve({
            pr_title: 'Remove cluster prod-eu',
            files_to_write: [
              { path: 'configuration/managed-clusters.yaml', action: 'update' },
              { path: 'configuration/clusters/prod-eu.yaml', action: 'delete' },
            ],
          });
        }
        return Promise.resolve({ git: { merged: false, pr_id: 1 } });
      });

      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      fireEvent.click(screen.getByRole('button', { name: /Remove Cluster/i }));
      await waitFor(() =>
        expect(screen.getByText(/Remove cluster "prod-eu"\?/i)).toBeInTheDocument(),
      );

      fireEvent.click(screen.getByRole('button', { name: /preview changes/i }));

      await waitFor(() =>
        expect(mockDeregisterCluster).toHaveBeenCalledWith('prod-eu', undefined, true),
      );
      // Dry-run rendered — the deletion path is the whole point.
      await waitFor(() =>
        expect(screen.getByText('configuration/clusters/prod-eu.yaml')).toBeInTheDocument(),
      );
      expect(screen.getByText('Remove cluster prod-eu')).toBeInTheDocument();
      // Preview must NOT have fired the real (non-dry-run) removal.
      expect(mockDeregisterCluster).not.toHaveBeenCalledWith('prod-eu');
    });

    // Surface 7 — Update cluster settings (secret_path) preview.
    it('secret-path: Preview calls updateClusterSettings(dry-run) and renders the diff without saving', async () => {
      mockUpdateClusterSettings.mockImplementation((_name: string, settings: { dry_run?: boolean }) => {
        if (settings?.dry_run) {
          return Promise.resolve({
            pr_title: 'Update secret name for prod-eu',
            files_to_write: [
              { path: 'configuration/managed-clusters.yaml', action: 'update' },
            ],
          });
        }
        return Promise.resolve({ message: 'Secret name updated' });
      });

      renderView('settings');
      await waitFor(() => expect(screen.getByText('Cluster Settings')).toBeInTheDocument());

      // The row is called "Secret name" (the same word Add cluster uses),
      // never "Secret Path" (ep3 review G2).
      expect(screen.getByText('Secret name')).toBeInTheDocument();
      expect(screen.queryByText(/secret path/i)).not.toBeInTheDocument();
      expect(screen.queryByLabelText(/secret path/i)).not.toBeInTheDocument();

      // Enter edit mode on the Secret name (admin-gated pencil).
      fireEvent.click(screen.getByLabelText(/Edit secret name/i));
      const input = await screen.findByPlaceholderText('e.g. k8s-my-cluster');
      fireEvent.change(input, { target: { value: 'k8s-prod-eu' } });

      fireEvent.click(screen.getByRole('button', { name: /preview changes/i }));

      await waitFor(() =>
        expect(mockUpdateClusterSettings).toHaveBeenCalledWith('prod-eu', {
          secret_path: 'k8s-prod-eu',
          dry_run: true,
        }),
      );
      await waitFor(() =>
        expect(screen.getByText('Update secret name for prod-eu')).toBeInTheDocument(),
      );
      // Preview must NOT have saved (no non-dry-run call).
      expect(mockUpdateClusterSettings).not.toHaveBeenCalledWith('prod-eu', {
        secret_path: 'k8s-prod-eu',
      });
    });

    // error review package 2 walk finding: a FAILED secret-path save used to
    // render in teal success styling because the result box only tracked
    // `message`, never whether the save actually failed. Pin that a failed
    // save renders in red (text-red-600), not teal (text-teal-600).
    it('secret-path: a failed Save renders red, not teal success styling', async () => {
      mockUpdateClusterSettings.mockRejectedValueOnce(new Error('cluster not reachable'));

      renderView('settings');
      await waitFor(() => expect(screen.getByText('Cluster Settings')).toBeInTheDocument());

      fireEvent.click(screen.getByLabelText(/Edit secret name/i));
      const input = await screen.findByPlaceholderText('e.g. k8s-my-cluster');
      fireEvent.change(input, { target: { value: 'k8s-prod-eu' } });

      fireEvent.click(screen.getByRole('button', { name: /^Save$/i }));

      const message = await screen.findByText('cluster not reachable');
      expect(message).toHaveClass('text-red-600');
      expect(message).not.toHaveClass('text-teal-600');
    });

    // v4.0.4 review fix: a "failed" reply with HTTP 200 was shown as success.
    it('secret-path: a "failed" reply (HTTP 200) renders red, with the server sentence', async () => {
      mockUpdateClusterSettings.mockResolvedValueOnce({
        status: 'failed',
        message: 'Cluster prod-eu is not registered in managed-clusters.yaml. No change was committed.',
      });

      renderView('settings');
      await waitFor(() => expect(screen.getByText('Cluster Settings')).toBeInTheDocument());

      fireEvent.click(screen.getByLabelText(/Edit secret name/i));
      const input = await screen.findByPlaceholderText('e.g. k8s-my-cluster');
      fireEvent.change(input, { target: { value: 'k8s-prod-eu' } });

      fireEvent.click(screen.getByRole('button', { name: /^Save$/i }));

      const message = await screen.findByText(
        'Cluster prod-eu is not registered in managed-clusters.yaml. No change was committed.',
      );
      expect(message).toHaveClass('text-red-600');
    });
  });

  // V2-cleanup-30: sharko_system row rendering
  describe('V2-cleanup-30: sharko_system comparison row', () => {
    const responseWithCheckApp = {
      ...comparisonResponse,
      addon_comparisons: [
        ...comparisonResponse.addon_comparisons,
        {
          addon_name: 'connectivity-check-prod-eu',
          argocd_deployed: true,
          argocd_application_name: 'connectivity-check-prod-eu',
          argocd_sync_status: 'OutOfSync',
          argocd_health_status: 'Missing',
          argocd_namespace: 'argocd',
          status: 'sharko_system',
          issues: [],
        },
      ],
      total_untracked_in_argocd: 0, // NOT counted in untracked
    };

    beforeEach(() => {
      mockGetClusterComparison.mockResolvedValue(responseWithCheckApp);
    });

    it('renders the row with "Sharko system" badge instead of "Unmanaged"', async () => {
      renderView('addons');

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // The badge says "Sharko system", not "Unmanaged"
      expect(screen.getByText('Sharko system')).toBeInTheDocument();
      expect(screen.queryByText('Unmanaged')).not.toBeInTheDocument();
    });

    it('renders the display name "Connectivity check" (not the raw app name)', async () => {
      renderView('addons');

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // W8 (V3 RW1.4): "Connectivity check" now appears both as the comparison-row
      // display name AND as the InfoBanner title. Assert the row's own cell shows
      // the friendly name, scoped so the banner title doesn't collide.
      const banner = screen.getByRole('alert');
      const rowName = screen
        .getAllByText('Connectivity check')
        .find((el) => !banner.contains(el));
      expect(rowName).toBeTruthy();
      // Raw app name should NOT appear as link text
      expect(screen.queryByText('Connectivity-check-prod-eu')).not.toBeInTheDocument();
    });

    it('W7 (V3 RW1.4): the explanation lives in the InfoBanner, and the Issues cell shows "—" (not the description)', async () => {
      renderView('addons');

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // W7: the connectivity-check explanation now lives in exactly ONE place —
      // the InfoBanner above the addon list (role="alert") — not the Issues cell.
      const banner = screen.getByRole('alert');
      expect(
        within(banner).getByText(/tiny test app Sharko deploys through ArgoCD/i),
      ).toBeInTheDocument();

      // The connectivity-check comparison-table row shows "—" (no real issues,
      // and W8 suppresses the non-applicable version columns) and never renders
      // the description text inside the row. "Connectivity check" appears twice
      // (banner title + row name) — pick the row-name element, not the banner.
      const rowName = screen
        .getAllByText('Connectivity check')
        .find((el) => !banner.contains(el) && el.closest('tr'));
      const checkRow = rowName?.closest('tr');
      expect(checkRow).toBeTruthy();
      const dashes = within(checkRow!).getAllByText('—');
      // Git Version + ArgoCD Version (W8-suppressed) + Issues (W7) → at least the Issues "—".
      expect(dashes.length).toBeGreaterThanOrEqual(1);
      expect(
        within(checkRow!).queryByText(/tiny test app Sharko deploys through ArgoCD/i),
      ).not.toBeInTheDocument();

      // Must NOT show the untracked "not configured in Git" issue text
      expect(
        screen.queryByText(/Application exists in ArgoCD but not configured in Git/),
      ).not.toBeInTheDocument();
    });

    it('does NOT count the check app in total_untracked_in_argocd stat card', async () => {
      renderView('addons');

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // total_untracked_in_argocd is 0 → "Unmanaged" stat card must be hidden
      expect(screen.queryByText('Unmanaged')).not.toBeInTheDocument();
    });
  });

  // V2-cleanup-31: Manage Addons rework — enabled-only list, searchable picker,
  // pending-changes model, connectivity-check system row.
  describe('V2-cleanup-31: Manage Addons rework', () => {
    // Base comparison data: ingress-nginx + cert-manager enabled; prometheus disabled.
    // addonToggles is initialised from addon_comparisons git_enabled values.
    const baseResponse = {
      ...comparisonResponse,
      addon_comparisons: [
        {
          addon_name: 'cert-manager',
          git_configured: true,
          git_version: '1.12.0',
          git_enabled: true,
          has_version_override: false,
          argocd_deployed: true,
          status: 'healthy',
          issues: [],
        },
        {
          addon_name: 'ingress-nginx',
          git_configured: true,
          git_version: '4.7.0',
          git_enabled: true,
          has_version_override: false,
          argocd_deployed: true,
          status: 'healthy',
          issues: [],
        },
        {
          addon_name: 'prometheus',
          git_configured: true,
          git_version: '2.45.0',
          git_enabled: false,
          has_version_override: false,
          argocd_deployed: false,
          status: 'disabled_in_git',
          issues: [],
        },
      ],
    };

    beforeEach(() => {
      mockGetClusterComparison.mockResolvedValue(baseResponse);
    });

    // --- 1. Enabled-only rows ---

    it('V3-AM1: with no pending changes, top strip is absent; enabled addons appear only in comparison table', async () => {
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // V3-AM1: The top strip (manage-addon-row-*) shows ONLY pending changes.
      // With no pending changes, there should be NO manage-addon-row elements.
      expect(screen.queryByTestId('manage-addon-row-cert-manager')).not.toBeInTheDocument();
      expect(screen.queryByTestId('manage-addon-row-ingress-nginx')).not.toBeInTheDocument();

      // Enabled addons appear in the comparison table
      expect(screen.getByText('cert-manager')).toBeInTheDocument();
      expect(screen.getByText('ingress-nginx')).toBeInTheDocument();

      // prometheus is disabled in git → appears in comparison table (which shows
      // ALL addons including disabled) but NOT in the top strip (which is pending-only)
      expect(screen.getByText('prometheus')).toBeInTheDocument();
      expect(screen.queryByTestId('manage-addon-row-prometheus')).not.toBeInTheDocument();
    });

    it('V3-AM1: with no enabled addons and no pending changes, top strip is absent (no "No addons enabled" message)', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...baseResponse,
        addon_comparisons: [
          {
            addon_name: 'prometheus',
            git_configured: true,
            git_version: '2.45.0',
            git_enabled: false,
            has_version_override: false,
            argocd_deployed: false,
            status: 'disabled_in_git',
            issues: [],
          },
        ],
      });
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // V3-AM1: The "No addons enabled..." message was removed. The top strip
      // only shows PENDING changes. With no enabled addons AND no pending changes,
      // the strip is simply absent.
      expect(
        screen.queryByText(/no addons enabled on this cluster yet/i),
      ).not.toBeInTheDocument();
    });

    it('shows "No addons in catalog." when the catalog (addonToggles) is empty', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...baseResponse,
        addon_comparisons: [],
      });
      // V3-BUG-2: the catalog is now fetched eagerly on mount and is the
      // authoritative source for `noCatalog`. Before this fix, `noCatalog`
      // keyed off per-cluster `addonToggles` (seeded from the comparison),
      // so a 0-addon cluster showed "No addons" even when the catalog had
      // addons. Now the catalog is the truth — to genuinely show "No
      // addons", the CATALOG must be empty, not just the cluster.
      mockGetAddonCatalog.mockResolvedValueOnce({ addons: [] });
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      // Wait for the catalog fetch to complete.
      await waitFor(() => expect(mockGetAddonCatalog).toHaveBeenCalledTimes(1));
      expect(screen.getByText('No addons in catalog.')).toBeInTheDocument();
    });

    // --- 2. Enable-addon picker ---

    it('opens the picker when "Add addon" is clicked', async () => {
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      fireEvent.click(screen.getByTestId('manage-addons-enable-btn'));

      await waitFor(() => {
        expect(screen.getByTestId('addon-picker-search')).toBeInTheDocument();
      });

      // prometheus is not enabled → it must appear in the picker
      expect(screen.getByTestId('addon-picker-item-prometheus')).toBeInTheDocument();
      // cert-manager + ingress-nginx are already enabled → NOT in picker
      expect(screen.queryByTestId('addon-picker-item-cert-manager')).not.toBeInTheDocument();
      expect(
        screen.queryByTestId('addon-picker-item-ingress-nginx'),
      ).not.toBeInTheDocument();
    });

    it('picker: typing filters by name', async () => {
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      fireEvent.click(screen.getByTestId('manage-addons-enable-btn'));
      await waitFor(() =>
        expect(screen.getByTestId('addon-picker-search')).toBeInTheDocument(),
      );

      fireEvent.change(screen.getByTestId('addon-picker-search'), {
        target: { value: 'prOM' },
      });
      expect(screen.getByTestId('addon-picker-item-prometheus')).toBeInTheDocument();
    });

    it('picker: clicking an addon stages it as pending-enable and removes it from the picker list', async () => {
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      fireEvent.click(screen.getByTestId('manage-addons-enable-btn'));
      await waitFor(() =>
        expect(screen.getByTestId('addon-picker-item-prometheus')).toBeInTheDocument(),
      );

      // Click prometheus in the picker
      fireEvent.click(screen.getByTestId('addon-picker-item-prometheus'));

      // prometheus is now staged → it must no longer appear as a picker item
      expect(
        screen.queryByTestId('addon-picker-item-prometheus'),
      ).not.toBeInTheDocument();

      // Close picker
      fireEvent.click(screen.getByTestId('addon-picker-done'));

      // The staged row must appear with a "pending" chip
      await waitFor(() => {
        expect(screen.getByTestId('manage-addon-row-prometheus')).toBeInTheDocument();
      });
      expect(screen.getByTestId('manage-addon-row-prometheus')).toHaveTextContent(
        /pending/i,
      );
    });

    // --- 3. Staged removal ---

    it('V3-AM1: clicking Remove on a comparison-table row stages a pending-remove (top strip shows "removing")', async () => {
      const user = userEvent.setup();
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // W10 (V3 RW1.4): Remove moved into the RowActionsMenu kebab. Use userEvent
      // for proper Radix UI dropdown interaction.
      const certManagerKebab = screen.getAllByLabelText(/actions for cert-manager/i)[0];
      await user.click(certManagerKebab);
      const removeItem = await screen.findByRole('menuitem', { name: /remove/i });
      await user.click(removeItem);

      // Now the pending-remove row appears in the top strip
      await waitFor(() => {
        expect(screen.getByTestId('manage-addon-row-cert-manager')).toBeInTheDocument();
      });
      expect(screen.getByTestId('manage-addon-row-cert-manager')).toHaveTextContent(
        /removing/i,
      );
      // W9 (V3 RW1.7): the primary action reads "Review & open PR" before a
      // preview exists (it triggers the dry-run preview, not a blind apply).
      expect(screen.getByRole('button', { name: /review & open pr/i })).toBeInTheDocument();
    });

    // --- 4. Payload identity ---

    // V2-cleanup-32: the payload sent to updateClusterAddons must include ONLY
    // keys that were enabled OR are being changed. Disabled-in-git catalog
    // addons that the operator never touched (prometheus here) must NOT be
    // included — sending them as `false` would add spurious labels to
    // managed-clusters.yaml. The backend guard independently rejects unknown
    // names (422), but the FE must never send junk in the first place.
    it('V3-AM1: Apply Changes sends only enabled/changing keys — never disabled-untouched keys', async () => {
      const user = userEvent.setup();
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // W10 (V3 RW1.4): Remove moved into kebab menu
      const certManagerKebab = screen.getAllByLabelText(/actions for cert-manager/i)[0];
      await user.click(certManagerKebab);
      const removeItem = await screen.findByRole('menuitem', { name: /remove/i });
      await user.click(removeItem);

      // W9 (V3 RW1.7): preview-then-confirm — "Review & open PR" fires the
      // dry-run, then "Open PR" fires the real apply.
      await waitFor(() => {
        expect(screen.getByRole('button', { name: /review & open pr/i })).toBeInTheDocument();
      });
      fireEvent.click(screen.getByRole('button', { name: /review & open pr/i }));
      const applyBtn = await screen.findByRole('button', { name: /^open pr$/i });
      fireEvent.click(applyBtn);

      await waitFor(() => {
        // One dry-run (true) + one real apply — the real apply carries the payload.
        expect(mockUpdateClusterAddons).toHaveBeenCalledWith('prod-eu', {
          'cert-manager': false,
          'ingress-nginx': true,
        });
      });

      // cert-manager: was enabled → include as false (being removed)
      // ingress-nginx: currently enabled → include as true
      // prometheus: disabled in git and never staged → must NOT be in payload.
      // The real (non-dry-run) apply fires exactly once.
      const realApplyCalls = mockUpdateClusterAddons.mock.calls.filter(
        (c) => c[2] !== true,
      );
      expect(realApplyCalls).toHaveLength(1);
      expect(realApplyCalls[0]).toEqual(['prod-eu', {
        'cert-manager': false,
        'ingress-nginx': true,
      }]);
    });

    // Walk day 5 finding: a v3 Apply Changes that opens an enable PR has
    // the exact same "no comparison row yet" gap as the v4 dialog — the
    // fix has to refetch the tracked-PR list right away (not wait for the
    // 10-30s background poll) so the new pending row shows up instantly.
    it('Open PR (v3 Apply Changes) refetches tracked PRs immediately, same as the v4 dialog', async () => {
      const user = userEvent.setup();
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      const callsBeforeApply = mockFetchTrackedPRs.mock.calls.length;

      const certManagerKebab = screen.getAllByLabelText(/actions for cert-manager/i)[0];
      await user.click(certManagerKebab);
      const removeItem = await screen.findByRole('menuitem', { name: /remove/i });
      await user.click(removeItem);

      await waitFor(() => {
        expect(screen.getByRole('button', { name: /review & open pr/i })).toBeInTheDocument();
      });
      fireEvent.click(screen.getByRole('button', { name: /review & open pr/i }));
      const applyBtn = await screen.findByRole('button', { name: /^open pr$/i });
      fireEvent.click(applyBtn);

      await waitFor(() => {
        expect(mockUpdateClusterAddons.mock.calls.filter((c) => c[2] !== true)).toHaveLength(1);
      });

      // The apply's own follow-up refetch (not the next background poll)
      // calls fetchTrackedPRs again for this cluster.
      await waitFor(() => {
        expect(mockFetchTrackedPRs.mock.calls.length).toBeGreaterThan(callsBeforeApply);
      });
      expect(mockFetchTrackedPRs).toHaveBeenLastCalledWith(
        expect.objectContaining({ cluster: 'prod-eu', status: 'open' }),
      );
    });

    // v4.0.4 U1 (demo video): removing an addon on a v4 repo opened a PR,
    // but the screen said "Changes applied successfully." — the v4
    // PATCH /clusters/{name} response nests the PR under `git`, which the
    // old code never read. These pin the real v4 response shape.
    describe('v4.0.4 U1 — Open PR result follows the real v4 PATCH response', () => {
      async function removeCertManagerAndOpenPR() {
        const user = userEvent.setup();
        renderView('addons');
        await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
        const kebab = screen.getAllByLabelText(/actions for cert-manager/i)[0];
        await user.click(kebab);
        await user.click(await screen.findByRole('menuitem', { name: /remove/i }));
        await waitFor(() =>
          expect(screen.getByRole('button', { name: /review & open pr/i })).toBeInTheDocument(),
        );
        fireEvent.click(screen.getByRole('button', { name: /review & open pr/i }));
        fireEvent.click(await screen.findByRole('button', { name: /^open pr$/i }));
      }

      function mockApply(realResult: unknown) {
        mockUpdateClusterAddons.mockImplementation(
          (_n: string, _a: unknown, dryRun?: boolean) =>
            Promise.resolve(dryRun ? {} : realResult),
        );
      }

      it('a PR nested under `git` shows the PR-opened banner with its link, never "applied successfully"', async () => {
        mockApply({
          status: 'success',
          cluster: { name: 'prod-eu' },
          git: {
            pr_url: 'http://gitea.local/sharko/addons/pulls/42',
            pr_id: 42,
            branch: 'sharko/remove-cert-manager-prod-eu',
            merged: false,
          },
        });
        await removeCertManagerAndOpenPR();
        expect(
          await screen.findByText('PR opened — addon changes apply once it merges'),
        ).toBeInTheDocument();
        const link = screen.getByRole('link', { name: /view pr #42/i });
        expect(link).toHaveAttribute('href', 'http://gitea.local/sharko/addons/pulls/42');
        expect(screen.queryByText(/changes applied successfully/i)).not.toBeInTheDocument();
      });

      it('a merged PR nested under `git` shows the merged banner', async () => {
        mockApply({
          status: 'success',
          cluster: { name: 'prod-eu' },
          git: { pr_url: 'http://gitea.local/sharko/addons/pulls/43', pr_id: 43, merged: true },
        });
        await removeCertManagerAndOpenPR();
        expect(await screen.findByText('PR merged — addon changes applied')).toBeInTheDocument();
        expect(screen.queryByText(/changes applied successfully/i)).not.toBeInTheDocument();
      });

      it('a partial result with no PR shows an error, not success', async () => {
        mockApply({
          status: 'partial',
          cluster: { name: 'prod-eu' },
          failed_step: 'git_commit',
          error: 'git push failed',
          message: 'Sharko could not open a pull request updating addons for cluster prod-eu.',
        });
        await removeCertManagerAndOpenPR();
        expect(
          await screen.findByText(
            'Sharko could not open a pull request updating addons for cluster prod-eu.',
          ),
        ).toBeInTheDocument();
        expect(screen.queryByText(/changes applied successfully/i)).not.toBeInTheDocument();
        expect(screen.queryByText(TOGGLE_NOTHING_CHANGED)).not.toBeInTheDocument();
      });

      // v4.0.4 review fix: the v3 path answers HTTP 200 with status
      // "failed" when nothing was committed; that read "Nothing to change".
      it('a failed result (HTTP 200) shows the error, not "nothing to change"', async () => {
        mockApply({
          status: 'failed',
          cluster: { name: 'prod-eu' },
          failed_step: 'update_addon_label',
          message: 'Could not update the addon label for cert-manager on cluster prod-eu; no change was committed.',
        });
        await removeCertManagerAndOpenPR();
        expect(
          await screen.findByText(
            'Could not update the addon label for cert-manager on cluster prod-eu; no change was committed.',
          ),
        ).toBeInTheDocument();
        expect(screen.queryByText(TOGGLE_NOTHING_CHANGED)).not.toBeInTheDocument();
      });

      it('a success with no PR says nothing changed', async () => {
        mockApply({ status: 'success', cluster: { name: 'prod-eu' } });
        await removeCertManagerAndOpenPR();
        expect(
          await screen.findByText('Nothing to change — this cluster already has these addons.'),
        ).toBeInTheDocument();
        expect(screen.queryByText(/changes applied successfully/i)).not.toBeInTheDocument();
      });

      it('pins the fallback sentences by exact text', () => {
        expect(TOGGLE_NOTHING_CHANGED).toBe(
          'Nothing to change — this cluster already has these addons.',
        );
        expect(TOGGLE_NO_PR_ERROR).toBe(
          'Sharko could not open a pull request for these addon changes. Nothing was changed.',
        );
      });
    });

    it('Apply Changes after staging a new enable emits true for the staged addon', async () => {
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // Stage prometheus for enable via the picker
      fireEvent.click(screen.getByTestId('manage-addons-enable-btn'));
      await waitFor(() =>
        expect(screen.getByTestId('addon-picker-item-prometheus')).toBeInTheDocument(),
      );
      fireEvent.click(screen.getByTestId('addon-picker-item-prometheus'));
      fireEvent.click(screen.getByTestId('addon-picker-done'));

      // W9 (V3 RW1.7): preview-then-confirm — "Review & open PR" then "Open PR".
      await waitFor(() =>
        expect(screen.getByRole('button', { name: /review & open pr/i })).toBeInTheDocument(),
      );
      fireEvent.click(screen.getByRole('button', { name: /review & open pr/i }));
      const applyBtn = await screen.findByRole('button', { name: /^open pr$/i });
      fireEvent.click(applyBtn);

      await waitFor(() => {
        expect(mockUpdateClusterAddons).toHaveBeenCalledWith('prod-eu', {
          'cert-manager': true,
          'ingress-nginx': true,
          prometheus: true,
        });
      });

      // The real (non-dry-run) apply fires exactly once with the staged payload.
      const realApplyCalls = mockUpdateClusterAddons.mock.calls.filter(
        (c) => c[2] !== true,
      );
      expect(realApplyCalls).toHaveLength(1);
      expect(realApplyCalls[0]).toEqual(['prod-eu', {
        'cert-manager': true,
        'ingress-nginx': true,
        prometheus: true,
      }]);
    });

    // --- 4b. V3-TX-A3: Preview changes (Surface 6) ---

    it('Preview changes calls updateClusterAddons(dry-run) and renders the diff without applying', async () => {
      mockUpdateClusterAddons.mockImplementation(
        (_name: string, _addons: unknown, dryRun?: boolean) => {
          if (dryRun) {
            return Promise.resolve({
              pr_title: 'Update addons on prod-eu',
              files_to_write: [
                { path: 'configuration/managed-clusters.yaml', action: 'update' },
              ],
              secrets_to_create: ['prod-eu-cert-manager-creds'],
            });
          }
          return Promise.resolve({ git: { merged: false, pr_id: 2 } });
        },
      );

      const user = userEvent.setup();
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // W10 (V3 RW1.4): Remove moved into kebab menu
      const certManagerKebab = screen.getAllByLabelText(/actions for cert-manager/i)[0];
      await user.click(certManagerKebab);
      const removeItem = await screen.findByRole('menuitem', { name: /remove/i });
      await user.click(removeItem);

      // W9 (V3 RW1.7): "Review & open PR" is the preview trigger; it fires the
      // dry-run and renders the diff. The real apply only fires on a follow-up
      // "Open PR" click, which this test intentionally does NOT do.
      await waitFor(() => {
        expect(screen.getByRole('button', { name: /review & open pr/i })).toBeInTheDocument();
      });
      fireEvent.click(screen.getByRole('button', { name: /review & open pr/i }));

      // Dry-run call carries the diff-only payload + dryRun: true.
      await waitFor(() =>
        expect(mockUpdateClusterAddons).toHaveBeenCalledWith(
          'prod-eu',
          { 'cert-manager': false, 'ingress-nginx': true },
          true,
        ),
      );
      await waitFor(() =>
        expect(screen.getByText('Update addons on prod-eu')).toBeInTheDocument(),
      );
      // Secret NAMES are surfaced (never values).
      expect(screen.getByText(/prod-eu-cert-manager-creds/)).toBeInTheDocument();
      // Preview must NOT have applied the change (no non-dry-run call).
      expect(mockUpdateClusterAddons).not.toHaveBeenCalledWith('prod-eu', {
        'cert-manager': false,
        'ingress-nginx': true,
      });
    });

    // --- 5. Discard resets state ---

    it('V3-AM1: Discard resets staged changes (pending row disappears)', async () => {
      const user = userEvent.setup();
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // W10 (V3 RW1.4): Remove moved into kebab menu
      const certManagerKebab = screen.getAllByLabelText(/actions for cert-manager/i)[0];
      await user.click(certManagerKebab);
      const removeItem = await screen.findByRole('menuitem', { name: /remove/i });
      await user.click(removeItem);

      await waitFor(() => {
        expect(screen.getByTestId('manage-addon-row-cert-manager')).toBeInTheDocument();
      });
      expect(screen.getByTestId('manage-addon-row-cert-manager')).toHaveTextContent(
        /removing/i,
      );

      // Discard
      fireEvent.click(screen.getByRole('button', { name: /discard/i }));

      // V3-AM1: The pending row disappears entirely (top strip only shows pending changes)
      await waitFor(() => {
        expect(screen.queryByTestId('manage-addon-row-cert-manager')).not.toBeInTheDocument();
      });
      // W9 (V3 RW1.7): footer's primary button ("Review & open PR") is gone.
      expect(
        screen.queryByRole('button', { name: /review & open pr/i }),
      ).not.toBeInTheDocument();
    });

    // --- 6. Connectivity-check system row ---

    it.each([
      ['verified_check'],
      ['check_pending'],
      ['check_failed'],
    ] as const)(
      'renders the connectivity-check row for connectivity_status=%s',
      async (connStatus) => {
        mockGetClusterComparison.mockResolvedValueOnce({
          ...baseResponse,
          cluster: { ...baseResponse.cluster, connectivity_status: connStatus },
        });
        renderView('addons');
        await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
        // W8 (V3 RW1.4): Connectivity check now appears in BOTH an InfoBanner
        // (above the table) AND the old system row (opacity-80, inside the table).
        expect(screen.getByTestId('connectivity-check-row')).toBeInTheDocument();
        expect(screen.getAllByText('Connectivity check')).toHaveLength(2); // InfoBanner title + row name
        expect(screen.getByText(/Sharko system — automatic/i)).toBeInTheDocument();
        // The description moved from the Issues column to the InfoBanner body
        expect(
          screen.getByText(/tiny test app Sharko deploys through ArgoCD/i),
        ).toBeInTheDocument();
      },
    );

    it.each([
      ['verified_argocd'],
      [''],
      [undefined],
    ] as const)(
      'does NOT render the connectivity-check row for connectivity_status=%s',
      async (connStatus) => {
        mockGetClusterComparison.mockResolvedValueOnce({
          ...baseResponse,
          cluster: { ...baseResponse.cluster, connectivity_status: connStatus },
        });
        renderView('addons');
        await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
        expect(screen.queryByTestId('connectivity-check-row')).not.toBeInTheDocument();
      },
    );

    it('connectivity-check row has no remove/toggle affordance', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...baseResponse,
        cluster: { ...baseResponse.cluster, connectivity_status: 'verified_check' },
      });
      renderView('addons');
      await waitFor(() => expect(screen.getByTestId('connectivity-check-row')).toBeInTheDocument());

      const row = screen.getByTestId('connectivity-check-row');
      // No button inside the row (no X/remove)
      expect(row.querySelectorAll('button')).toHaveLength(0);
    });

    it('connectivity-check row is excluded from enabled-count in the card (not counted)', async () => {
      // The card doesn't display an explicit count today, but the check row
      // must not inject a manage-addon-row-* entry into the enabled list.
      mockGetClusterComparison.mockResolvedValueOnce({
        ...baseResponse,
        cluster: { ...baseResponse.cluster, connectivity_status: 'check_pending' },
      });
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // Connectivity check has its own testid, not a manage-addon-row-*
      expect(
        screen.queryByTestId('manage-addon-row-connectivity-check'),
      ).not.toBeInTheDocument();
    });

    it('connectivity-check row does not appear in the enable picker', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...baseResponse,
        cluster: { ...baseResponse.cluster, connectivity_status: 'check_pending' },
      });
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      fireEvent.click(screen.getByTestId('manage-addons-enable-btn'));
      await waitFor(() =>
        expect(screen.getByTestId('addon-picker-search')).toBeInTheDocument(),
      );

      // The picker dialog lists catalog addons from addonToggles only —
      // "Connectivity check" must not appear as a picker item.
      expect(
        screen.queryByTestId('addon-picker-item-connectivity-check'),
      ).not.toBeInTheDocument();
      // The picker list itself must contain no connectivity-check item.
      const pickerList = screen.getByTestId('addon-picker-list');
      expect(pickerList).not.toHaveTextContent('Connectivity check');
    });

    // --- 7. RoleGuard behavior unchanged ---

    it('enabled-addons list and "Add addon" button are hidden for non-admin users', async () => {
      const viewerAuth = {
        token: 'viewer-token',
        username: 'viewer',
        role: 'viewer',
        login: vi.fn(),
        logout: vi.fn(),
        isAuthenticated: true,
        isAdmin: false,
        loading: false,
        error: null,
      };
      const { MemoryRouter, Route, Routes } = await import('react-router-dom');
      const { ClusterDetail } = await import('@/views/ClusterDetail');
      const { AuthContext } = await import('@/hooks/useAuth');
      const { render: r, screen: s, waitFor: w } = await import('@testing-library/react');

      r(
        <AuthContext.Provider value={viewerAuth}>
          <MemoryRouter initialEntries={['/clusters/prod-eu?section=addons']}>
            <Routes>
              <Route path="/clusters/:name" element={<ClusterDetail />} />
            </Routes>
          </MemoryRouter>
        </AuthContext.Provider>,
      );

      await w(() => expect(s.getByText('prod-eu')).toBeInTheDocument());
      expect(s.queryByTestId('manage-addons-enable-btn')).not.toBeInTheDocument();
      expect(s.queryByTestId('manage-addon-row-cert-manager')).not.toBeInTheDocument();
    });
  });

  // V2-cleanup-32: enable-addon picker must source the real catalog; junk rows
  // (untracked_in_argocd, sharko_system) from the comparison response must
  // never appear in the toggle map, picker list, enable counts, or PATCH payload.
  describe('V2-cleanup-32: picker sources catalog; junk rows excluded', () => {
    // Comparison response that mirrors a real cluster: two enabled catalog
    // addons, one disabled catalog addon, one untracked ArgoCD app (third-
    // party), and Sharko's connectivity-check system app.
    const responseWithJunk = {
      ...comparisonResponse,
      addon_comparisons: [
        {
          addon_name: 'cert-manager',
          git_configured: true,
          git_version: '1.12.0',
          git_enabled: true,
          has_version_override: false,
          argocd_deployed: true,
          status: 'healthy',
          issues: [],
        },
        {
          addon_name: 'ingress-nginx',
          git_configured: true,
          git_version: '4.7.0',
          git_enabled: true,
          has_version_override: false,
          argocd_deployed: true,
          status: 'healthy',
          issues: [],
        },
        {
          addon_name: 'prometheus',
          git_configured: true,
          git_version: '2.45.0',
          git_enabled: false,
          has_version_override: false,
          argocd_deployed: false,
          status: 'disabled_in_git',
          issues: [],
        },
        // Untracked ArgoCD app — NOT in catalog, must never enter toggle map.
        {
          addon_name: 'some-manual-app',
          git_configured: false,
          git_enabled: false,
          has_version_override: false,
          argocd_deployed: true,
          status: 'untracked_in_argocd',
          issues: [],
        },
        // Sharko system row (connectivity check) — must never enter toggle map.
        {
          addon_name: 'connectivity-check-cluster-1',
          git_configured: false,
          git_enabled: false,
          has_version_override: false,
          argocd_deployed: true,
          status: 'sharko_system',
          issues: [],
        },
      ],
    };

    beforeEach(() => {
      mockGetClusterComparison.mockResolvedValue(responseWithJunk);
      // Picker catalog: cert-manager + ingress-nginx + prometheus (three real addons).
      // velero is in the catalog but absent from comparisons — it's the
      // "never-enabled catalog addon" case.
      mockGetAddonCatalog.mockResolvedValue({
        addons: [
          { addon_name: 'cert-manager', chart: 'cert-manager', repo_url: 'https://charts.jetstack.io', version: '1.12.0', total_clusters: 1, enabled_clusters: 1, healthy_applications: 1, degraded_applications: 0, missing_applications: 0, applications: [] },
          { addon_name: 'ingress-nginx', chart: 'ingress-nginx', repo_url: 'https://example.com', version: '4.7.0', total_clusters: 1, enabled_clusters: 1, healthy_applications: 1, degraded_applications: 0, missing_applications: 0, applications: [] },
          { addon_name: 'prometheus', chart: 'kube-prometheus-stack', repo_url: 'https://example.com', version: '2.45.0', total_clusters: 1, enabled_clusters: 0, healthy_applications: 0, degraded_applications: 0, missing_applications: 0, applications: [] },
          { addon_name: 'velero', chart: 'velero', repo_url: 'https://example.com', version: '5.0.0', total_clusters: 0, enabled_clusters: 0, healthy_applications: 0, degraded_applications: 0, missing_applications: 0, applications: [] },
        ],
        total_addons: 4,
        total_clusters: 1,
        addons_only_in_git: 0,
      });
    });

    it('V3-AM1: junk rows (untracked/sharko_system) never enter toggle map, never removable', async () => {
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // W10 (V3 RW1.4): Remove moved into kebab menu. Verify that only catalog-
      // enabled addons (cert-manager, ingress-nginx) have kebab menus with Remove
      // actions. Junk addons (untracked/sharko_system) were excluded from toggle
      // map seeding and have NO kebab menus.
      const certManagerKebab = screen.queryByLabelText(/actions for cert-manager/i);
      const ingressKebab = screen.queryByLabelText(/actions for ingress-nginx/i);
      expect(certManagerKebab).toBeInTheDocument();
      expect(ingressKebab).toBeInTheDocument();

      // Junk addons must NOT have kebab menus
      expect(screen.queryByLabelText(/actions for some-manual-app/i)).not.toBeInTheDocument();
      expect(screen.queryByLabelText(/actions for connectivity-check-cluster-1/i)).not.toBeInTheDocument();
    });

    it('junk rows never appear in the enable picker — not as items, not via search', async () => {
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      fireEvent.click(screen.getByTestId('manage-addons-enable-btn'));
      await waitFor(() =>
        expect(screen.getByTestId('addon-picker-search')).toBeInTheDocument(),
      );

      // Junk names must not appear in the picker at all.
      expect(screen.queryByTestId('addon-picker-item-some-manual-app')).not.toBeInTheDocument();
      expect(screen.queryByTestId('addon-picker-item-connectivity-check-cluster-1')).not.toBeInTheDocument();
    });

    it('catalog addon absent from comparisons (velero) appears in the picker after catalog fetch', async () => {
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      fireEvent.click(screen.getByTestId('manage-addons-enable-btn'));
      await waitFor(() =>
        expect(screen.getByTestId('addon-picker-search')).toBeInTheDocument(),
      );

      // velero is in the catalog but has no comparison row → it must appear
      // in the picker as available to enable.
      expect(screen.getByTestId('addon-picker-item-velero')).toBeInTheDocument();
    });

    it('V3-AM1: Apply payload never includes junk names, only catalog enabled/staged keys', async () => {
      const user = userEvent.setup();
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // W10 (V3 RW1.4): Remove moved into kebab menu
      const certManagerKebab = screen.getAllByLabelText(/actions for cert-manager/i)[0];
      await user.click(certManagerKebab);
      const removeItem = await screen.findByRole('menuitem', { name: /remove/i });
      await user.click(removeItem);

      // W9 (V3 RW1.7): preview-then-confirm — "Review & open PR" then "Open PR".
      await waitFor(() => {
        expect(screen.getByRole('button', { name: /review & open pr/i })).toBeInTheDocument();
      });
      fireEvent.click(screen.getByRole('button', { name: /review & open pr/i }));
      const applyBtn = await screen.findByRole('button', { name: /^open pr$/i });
      fireEvent.click(applyBtn);
      await waitFor(() => {
        expect(mockUpdateClusterAddons.mock.calls.filter((c) => c[2] !== true)).toHaveLength(1);
      });

      // Inspect the real (non-dry-run) apply payload. The dry-run preview
      // carries the identical payload, so this also proves the two paths agree.
      const realApplyCall = mockUpdateClusterAddons.mock.calls.find((c) => c[2] !== true);
      const payload = realApplyCall![1] as Record<string, boolean>;
      // cert-manager: was enabled → include as false
      expect(payload['cert-manager']).toBe(false);
      // ingress-nginx: currently enabled → include as true
      expect(payload['ingress-nginx']).toBe(true);
      // Junk names must NEVER appear in the payload.
      expect('some-manual-app' in payload).toBe(false);
      expect('connectivity-check-cluster-1' in payload).toBe(false);
      // prometheus: disabled in git and not staged → must NOT be in payload
      expect('prometheus' in payload).toBe(false);
    });

    it('staging a catalog addon from the picker adds it to the payload as true', async () => {
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      fireEvent.click(screen.getByTestId('manage-addons-enable-btn'));
      await waitFor(() =>
        expect(screen.getByTestId('addon-picker-item-velero')).toBeInTheDocument(),
      );
      fireEvent.click(screen.getByTestId('addon-picker-item-velero'));
      fireEvent.click(screen.getByTestId('addon-picker-done'));

      // W9 (V3 RW1.7): preview-then-confirm — "Review & open PR" then "Open PR".
      await waitFor(() =>
        expect(screen.getByRole('button', { name: /review & open pr/i })).toBeInTheDocument(),
      );
      fireEvent.click(screen.getByRole('button', { name: /review & open pr/i }));
      const applyBtn = await screen.findByRole('button', { name: /^open pr$/i });
      fireEvent.click(applyBtn);
      await waitFor(() => {
        expect(mockUpdateClusterAddons.mock.calls.filter((c) => c[2] !== true)).toHaveLength(1);
      });

      const realApplyCall = mockUpdateClusterAddons.mock.calls.find((c) => c[2] !== true);
      const payload = realApplyCall![1] as Record<string, boolean>;
      // velero: newly staged → true
      expect(payload['velero']).toBe(true);
      // Junk must still not appear.
      expect('some-manual-app' in payload).toBe(false);
      expect('connectivity-check-cluster-1' in payload).toBe(false);
    });
  });

  /**
   * V2-cleanup-37: "Restart sync" button.
   *
   * The button must appear ONLY on rows with status=sync_failing and must
   * call api.restartAddonSync when clicked.
   */
  describe('V2-cleanup-37: Restart sync button', () => {
    const syncFailingResponse = {
      ...comparisonResponse,
      addon_comparisons: [
        {
          addon_name: 'keda',
          git_configured: true,
          git_version: '2.13.0',
          git_enabled: true,
          has_version_override: false,
          argocd_deployed: true,
          argocd_health_status: 'Healthy',
          status: 'sync_failing',
          issues: ['one or more synchronization tasks completed unsuccessfully, reason: CRD too long'],
        },
        {
          addon_name: 'cert-manager',
          git_configured: true,
          git_version: '1.12.0',
          git_enabled: true,
          has_version_override: false,
          argocd_deployed: true,
          argocd_health_status: 'Healthy',
          status: 'healthy',
          issues: [],
        },
      ],
      total_healthy: 1,
      total_with_issues: 1,
      total_missing_in_argocd: 0,
    };

    it('LW-20: renders Restart sync button only on sync_failing rows (inside issues popover)', async () => {
      const user = userEvent.setup();
      mockGetClusterComparison.mockResolvedValue(syncFailingResponse);
      mockRestartAddonSync.mockResolvedValue({ terminated: true, synced: true });

      renderView('addons');
      await screen.findByText('prod-eu', {}, { timeout: 5000 });

      // LW-20: keda with issues shows error chip
      const errorChip = screen.getByText('1 error');
      expect(errorChip).toBeInTheDocument();

      // Open the popover to see the restart button
      await user.click(errorChip);

      // Wait for popover and find restart button inside it
      await waitFor(() => {
        expect(screen.getByTestId('restart-sync-btn')).toBeInTheDocument();
      });
    });

    it('LW-20: calls api.restartAddonSync when Restart sync is clicked (inside popover)', async () => {
      const user = userEvent.setup();
      mockGetClusterComparison.mockResolvedValue(syncFailingResponse);
      mockRestartAddonSync.mockResolvedValue({ terminated: true, synced: true });

      renderView('addons');
      await screen.findByText('prod-eu', {}, { timeout: 5000 });

      // Open the issues popover
      const errorChip = screen.getByText('1 error');
      await user.click(errorChip);

      // Find and click the restart button inside the popover
      await waitFor(() => {
        const btn = screen.getByTestId('restart-sync-btn');
        fireEvent.click(btn);
      });

      await waitFor(() => {
        expect(mockRestartAddonSync).toHaveBeenCalledWith('prod-eu', 'keda');
      });
    });

    it('LW-20: shows success toast after successful restart (popover)', async () => {
      const user = userEvent.setup();
      mockGetClusterComparison.mockResolvedValue(syncFailingResponse);
      mockRestartAddonSync.mockResolvedValue({ terminated: true, synced: true });

      renderView('addons');
      await screen.findByText('prod-eu', {}, { timeout: 5000 });

      // Open popover and click restart
      const errorChip = screen.getByText('1 error');
      await user.click(errorChip);

      await waitFor(() => {
        const btn = screen.getByTestId('restart-sync-btn');
        fireEvent.click(btn);
      });

      await waitFor(() => {
        expect(mockShowToast).toHaveBeenCalledWith(
          expect.stringContaining('Sync restarted'),
          'success',
        );
      });
    });

    it('LW-20: shows error toast when restart fails (popover)', async () => {
      const user = userEvent.setup();
      mockGetClusterComparison.mockResolvedValue(syncFailingResponse);
      mockRestartAddonSync.mockRejectedValue(new Error('ArgoCD unavailable'));

      renderView('addons');
      await screen.findByText('prod-eu', {}, { timeout: 5000 });

      // Open popover and click restart
      const errorChip = screen.getByText('1 error');
      await user.click(errorChip);

      await waitFor(() => {
        const btn = screen.getByTestId('restart-sync-btn');
        fireEvent.click(btn);
      });

      await waitFor(() => {
        expect(mockShowToast).toHaveBeenCalledWith(
          expect.stringContaining('Failed to restart sync'),
          'error',
        );
      });
    });
  });

  /**
   * V2-cleanup-36: with_issues filter includes sync_failing.
   *
   * Tests the status filter logic: sync_failing IS in the with_issues set;
   * deploying is NOT. These are unit-level assertions against the filter
   * constants rather than full rendering assertions, because the badge
   * rendering is covered in StatusBadge.test.tsx and the AddonCatalog tests.
   */
  describe('V2-cleanup-36: with_issues filter contract', () => {
    // The filter set is defined inline in ClusterDetail — test that the
    // comparison renders all three statuses correctly via the mock.
    it('renders keda addon with status sync_failing after V2-cleanup-36 changes', async () => {
      const v36Response = {
        ...comparisonResponse,
        addon_comparisons: [
          {
            addon_name: 'keda',
            git_configured: true,
            git_version: '2.13.0',
            git_enabled: true,
            has_version_override: false,
            argocd_deployed: true,
            argocd_health_status: 'Healthy',
            argocd_sync_status: 'OutOfSync',
            argocd_operation_state: 'Running',
            argocd_operation_message:
              'one or more synchronization tasks completed unsuccessfully, reason: CRD too long',
            status: 'sync_failing',
            issues: [
              'one or more synchronization tasks completed unsuccessfully, reason: CRD too long',
            ],
          },
          {
            addon_name: 'velero',
            git_configured: true,
            git_version: '5.1.0',
            git_enabled: true,
            has_version_override: false,
            argocd_deployed: true,
            argocd_health_status: 'Healthy',
            argocd_sync_status: 'OutOfSync',
            argocd_operation_state: 'Running',
            status: 'deploying',
            issues: [],
          },
          ...comparisonResponse.addon_comparisons,
        ],
        total_healthy: 1,
        total_with_issues: 1,
        total_missing_in_argocd: 0,
      };
      mockGetClusterComparison.mockResolvedValue(v36Response);

      // Render in the 'addons' section so the addon comparison table is visible.
      renderView('addons');

      // Wait for the cluster name to appear (comparison loaded).
      await screen.findByText('prod-eu', {}, { timeout: 5000 });

      // V2-cleanup-61.1 (E3c): addon names render as-is (no more
      // capitalize-mangling of canonical names like "keda"/"velero").
      // Both keda (sync_failing) and velero (deploying) must appear in the table.
      expect(screen.getAllByText('keda').length).toBeGreaterThan(0);
      expect(screen.getAllByText('velero').length).toBeGreaterThan(0);
    });
  });

  /**
   * V2-cleanup-38.2: full operation message in expanded row.
   *
   * Collapsed row shows the short issues[] text. Expanded row shows the full
   * argocd_operation_message in a scrollable monospace block.
   */
  describe('V2-cleanup-38.2: full sync-error text in expanded row', () => {
    // B8: these two fixtures are what the SERVER sends now. They used to be
    // ArgoCD's own operationState.message — the short first line in issues[]
    // and the full 4000-char text here — which quotes the repository ArgoCD was
    // syncing from, access token and all. The server no longer passes that text
    // through, so a fixture that still held it would be testing a contract that
    // no longer exists. The short/long split the row relies on is unchanged.
    const shortIssue = 'ArgoCD could not finish syncing this addon — open it in ArgoCD for the full error.';
    const fullMessage =
      "ArgoCD could not finish syncing this addon. Sharko does not repeat ArgoCD's own message here: " +
      'that message quotes whatever ArgoCD was working on, which includes the repository address ' +
      'with its access token inside it. Open this application in ArgoCD to read the full error. ' +
      '(phase=Failed sync=OutOfSync health=Degraded repo=https://github.example/sharko-org/addons.git)';

    const responseWithFullMsg = {
      ...comparisonResponse,
      addon_comparisons: [
        {
          addon_name: 'keda',
          git_configured: true,
          git_version: '2.13.0',
          git_enabled: true,
          has_version_override: false,
          argocd_deployed: true,
          argocd_health_status: 'Healthy',
          argocd_sync_status: 'OutOfSync',
          argocd_operation_state: 'Running',
          // Full message in argocd_operation_message; short version in issues[].
          argocd_operation_message: fullMessage,
          status: 'sync_failing',
          issues: [shortIssue],
        },
      ],
      total_healthy: 0,
      total_with_issues: 1,
      total_missing_in_argocd: 0,
    };

    it('LW-20: popover closed by default, full message not visible', async () => {
      mockGetClusterComparison.mockResolvedValue(responseWithFullMsg);
      renderView('addons');
      await screen.findByText('prod-eu', {}, { timeout: 5000 });

      // Error chip should be visible, but not the full message
      expect(screen.getByText('1 error')).toBeInTheDocument();
      expect(screen.queryByTestId('full-operation-message')).not.toBeInTheDocument();
    });

    it('LW-20: opening popover shows full-message block with complete text', async () => {
      const user = userEvent.setup();
      mockGetClusterComparison.mockResolvedValue(responseWithFullMsg);
      renderView('addons');
      await screen.findByText('prod-eu', {}, { timeout: 5000 });

      // Open the popover by clicking the error chip
      const errorChip = screen.getByText('1 error');
      await user.click(errorChip);

      // The full-message block should now be visible in the popover
      const block = await screen.findByTestId('full-operation-message');
      expect(block).toBeInTheDocument();
      // B8 inversion. This assertion used to read
      //   expect(block.textContent).toContain('field not declared in schema')
      // — it demanded that ArgoCD's own operationState.message reach the
      // browser untruncated. That message quotes the repository ArgoCD was
      // syncing from, access token and all, so the assertion was holding a
      // credential leak in place on an ordinary 200 response. It is inverted,
      // not deleted: the block is still rendered, still in the popover, and
      // still carries what the server sent — but ArgoCD's words must be gone.
      expect(block.textContent).not.toContain('field not declared in schema');
      expect(block.textContent).toContain(fullMessage);
    });
  });

  /**
   * V2-cleanup-38.4: adaptive polling and refetch after restart-sync.
   */
  describe('V2-cleanup-38.4: restart-sync triggers immediate refetch', () => {
    it('LW-20: calls getClusterComparison again after a successful restart-sync (popover)', async () => {
      const user = userEvent.setup();
      const syncFailingResponse = {
        ...comparisonResponse,
        addon_comparisons: [
          {
            addon_name: 'keda',
            git_configured: true,
            git_version: '2.13.0',
            git_enabled: true,
            has_version_override: false,
            argocd_deployed: true,
            argocd_health_status: 'Healthy',
            status: 'sync_failing',
            issues: ['sync operation failed'],
          },
        ],
        total_healthy: 0,
        total_with_issues: 1,
        total_missing_in_argocd: 0,
      };

      mockGetClusterComparison.mockResolvedValue(syncFailingResponse);
      mockRestartAddonSync.mockResolvedValue({ terminated: true, synced: true });
      renderView('addons');
      await screen.findByText('prod-eu', {}, { timeout: 5000 });

      const initialCallCount = mockGetClusterComparison.mock.calls.length;

      // Open popover to access restart-sync button
      const errorChip = screen.getByText('1 error');
      await user.click(errorChip);

      // Click restart-sync inside popover
      const btn = await screen.findByTestId('restart-sync-btn');
      fireEvent.click(btn);

      // Wait for the success toast, which fires after the API call resolves.
      await waitFor(() => {
        expect(mockShowToast).toHaveBeenCalledWith(
          expect.stringContaining('Sync restarted'),
          'success',
        );
      });

      // An extra getClusterComparison call must have fired (the immediate refetch).
      await waitFor(() => {
        expect(mockGetClusterComparison.mock.calls.length).toBeGreaterThan(initialCallCount);
      });
    });
  });

  /**
   * V2-cleanup-38.4: timer tests for adaptive polling interval.
   * Uses vi.useFakeTimers to control time precisely.
   */
  describe('V2-cleanup-38.4: adaptive polling interval', () => {
    it('uses 10s interval when a deploying addon is present', async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      try {
        const deployingResponse = {
          ...comparisonResponse,
          addon_comparisons: [
            {
              addon_name: 'keda',
              git_configured: true,
              git_version: '2.13.0',
              git_enabled: true,
              has_version_override: false,
              argocd_deployed: true,
              status: 'deploying',
              issues: [],
            },
          ],
        };
        mockGetClusterComparison.mockResolvedValue(deployingResponse);

        renderView('addons');

        // Let the initial fetch + state settle.
        await act(async () => {
          await Promise.resolve();
        });
        const afterInit = mockGetClusterComparison.mock.calls.length;

        // Advance 10s — should trigger one more poll (active interval = 10s).
        await act(async () => {
          vi.advanceTimersByTime(10_000);
          await Promise.resolve();
        });

        expect(mockGetClusterComparison.mock.calls.length).toBeGreaterThan(afterInit);
      } finally {
        vi.useRealTimers();
      }
    }, 15_000);

    it('uses 30s interval when no active addons are present', async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      try {
        // All addons healthy — no deploying or sync_failing.
        mockGetClusterComparison.mockResolvedValue(comparisonResponse);

        renderView('addons');

        // Let the initial fetch settle.
        await act(async () => {
          await Promise.resolve();
        });
        const afterInit = mockGetClusterComparison.mock.calls.length;

        // Advance only 10s — must NOT trigger a poll (30s interval).
        await act(async () => {
          vi.advanceTimersByTime(10_000);
          await Promise.resolve();
        });
        expect(mockGetClusterComparison.mock.calls.length).toBe(afterInit);

        // Advance another 20s (total = 30s) — now should trigger.
        await act(async () => {
          vi.advanceTimersByTime(20_000);
          await Promise.resolve();
        });
        expect(mockGetClusterComparison.mock.calls.length).toBeGreaterThan(afterInit);
      } finally {
        vi.useRealTimers();
      }
    }, 15_000);
  });

  // V2-cleanup-81.1 / V2-cleanup-84.2: every cluster change is a PR, so the
  // standalone "Pull Requests" tab was folded into the unified "Changes"
  // tab. Open PRs render at the top as "Pending changes"; completed
  // (merged/closed) PRs render below as "Completed changes".
  describe('V2-cleanup-84.2: Changes tab unifies pending + completed PRs', () => {
    const openPR = {
      pr_id: 555,
      pr_url: 'https://github.com/example/repo/pull/555',
      pr_branch: 'sharko/addon-upgrade-ingress-nginx-prod-eu',
      pr_title: 'Upgrade ingress-nginx to 4.8.0 on prod-eu',
      cluster: 'prod-eu',
      addon: 'ingress-nginx',
      operation: 'addon-upgrade',
      user: 'admin',
      source: 'sharko',
      created_at: '2026-05-20T10:00:00Z',
      last_status: 'open',
      last_polled_at: '2026-05-20T10:01:00Z',
    };

    const completedChange = {
      operation: 'addon enable',
      addon: 'cert-manager',
      cluster: 'prod-eu',
      pr_id: 42,
      pr_url: 'https://github.com/example/repo/pull/42',
      opened_at: '2026-07-08T10:00:00Z',
      completed_at: '2026-07-08T10:05:00Z',
      status: 'merged',
      deploy_outcome: 'healthy',
    };

    it('shows a "Pending changes" group above the completed changes list', async () => {
      mockFetchTrackedPRs.mockResolvedValue({ prs: [openPR] });

      renderView('history');

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // Pending-changes group heading + the PendingPRsPanel content
      // (cluster-scoped panel renders "Cluster PRs" as its own internal
      // heading).
      await waitFor(() => {
        expect(screen.getByText('Pending changes')).toBeInTheDocument();
      });
      expect(screen.getByText('Cluster PRs')).toBeInTheDocument();
      expect(screen.getByText(/Upgrade ingress-nginx to 4\.8\.0 on prod-eu/)).toBeInTheDocument();

      // Completed changes list still renders below (empty here — default mock).
      await waitFor(() => {
        expect(screen.getByText('No completed changes yet')).toBeInTheDocument();
      });
    });

    it('shows a single friendly empty state when there are no pending or completed changes', async () => {
      mockFetchTrackedPRs.mockResolvedValue({ prs: [] });
      mockGetClusterChanges.mockResolvedValue({ changes: [] });

      renderView('history');

      await waitFor(() => {
        expect(screen.getByText('No changes yet')).toBeInTheDocument();
      });
      // UI copy pass: the empty state stays short and actionable — the
      // pull-request model is already explained elsewhere on this page
      // (the connection panel and the overrides editor), so it doesn't
      // need to be repeated here too.
      expect(
        screen.getByText('Enable, disable, or edit an addon on this cluster to see it here.'),
      ).toBeInTheDocument();

      // The individual per-panel empty states are collapsed away in favor
      // of the combined message.
      expect(screen.queryByText('No tracked PRs')).not.toBeInTheDocument();
      expect(screen.queryByText('No completed changes yet')).not.toBeInTheDocument();
    });

    it('renders completed changes with a status pill and deploy-outcome badge', async () => {
      mockGetClusterChanges.mockResolvedValue({ changes: [completedChange] });

      renderView('history');

      await waitFor(() => {
        expect(screen.getByText('addon enable')).toBeInTheDocument();
      });
      expect(screen.getByText('— cert-manager')).toBeInTheDocument();
      expect(screen.getByText('Merged')).toBeInTheDocument();
      expect(screen.getByText('Deployed & healthy')).toBeInTheDocument();
    });

    it('expands a completed change row to show details and a link to the PR', async () => {
      mockGetClusterChanges.mockResolvedValue({ changes: [completedChange] });

      renderView('history');

      await waitFor(() => {
        expect(screen.getByText('addon enable')).toBeInTheDocument();
      });

      // Details aren't shown until the row is expanded.
      expect(screen.queryByText('View pull request')).not.toBeInTheDocument();

      const rowToggle = screen.getByRole('button', { name: /addon enable/i });
      fireEvent.click(rowToggle);

      await waitFor(() => {
        expect(screen.getByText('View pull request')).toBeInTheDocument();
      });
      const link = screen.getByText('View pull request').closest('a');
      expect(link).toHaveAttribute('href', 'https://github.com/example/repo/pull/42');
      expect(link).toHaveAttribute('target', '_blank');
      expect(link).toHaveAttribute('rel', 'noopener noreferrer');

      // Collapsing hides the details again.
      fireEvent.click(rowToggle);
      await waitFor(() => {
        expect(screen.queryByText('View pull request')).not.toBeInTheDocument();
      });
    });

    it('does not render the old standalone Pull Requests tab or route', async () => {
      renderView('prs');

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // ?section=prs is no longer a recognized section — the addons/config/
      // history/settings sections all check activeSection === 'prs', which
      // never matches, so nothing PR-specific renders. Confirm the page
      // doesn't blow up and simply shows no section content tied to 'prs'.
      expect(screen.queryByText('Cluster PRs')).not.toBeInTheDocument();
      expect(screen.queryByText('Pending changes')).not.toBeInTheDocument();
    });

    it('surfaces the merge toast, refetches cluster data, and refetches completed changes when an open PR merges', async () => {
      mockFetchTrackedPRs.mockResolvedValue({ prs: [openPR] });

      renderView('history');

      await waitFor(() => {
        expect(screen.getByText(/Upgrade ingress-nginx to 4\.8\.0 on prod-eu/)).toBeInTheDocument();
      });

      const callsBeforeMerge = mockGetClusterComparison.mock.calls.length;
      const changesCallsBeforeMerge = mockGetClusterChanges.mock.calls.length;

      // Next PR fetch reports the same PR as merged — PendingPRsPanel's
      // own open→merged transition detection should fire onMergeDetected.
      mockFetchTrackedPRs.mockResolvedValueOnce({
        prs: [{ ...openPR, last_status: 'merged' }],
      });
      fireEvent.click(screen.getByRole('button', { name: /refresh prs/i }));

      await waitFor(() => {
        expect(mockShowToast).toHaveBeenCalledWith(
          expect.stringContaining('Merged PR #555: addon upgrade on prod-eu'),
        );
      });

      // The merge-detected callback also triggers fetchData() so the
      // cluster comparison (and thus addon state) is refreshed.
      await waitFor(() => {
        expect(mockGetClusterComparison.mock.calls.length).toBeGreaterThan(callsBeforeMerge);
      });

      // ...and it bumps CompletedChangesPanel's refreshKey so the
      // just-merged change shows up without a manual reload.
      await waitFor(() => {
        expect(mockGetClusterChanges.mock.calls.length).toBeGreaterThan(changesCallsBeforeMerge);
      });
    });
  });

  // V3-BUG-2: managed cluster with 0 addons enabled + non-empty catalog →
  // "Add addon" button visible on load; "No addons in catalog." NOT shown.
  describe('V3-BUG-2: enable-addon button visibility with 0 enabled addons', () => {
    it('shows "Add addon" button when cluster has 0 enabled addons but catalog is non-empty', async () => {
      // Cluster with 0 catalog addons enabled (git_configured rows) — only
      // junk rows (untracked/sharko_system) that don't seed addonToggles.
      mockGetClusterComparison.mockResolvedValue({
        ...comparisonResponse,
        addon_comparisons: [
          {
            addon_name: 'connectivity-check',
            git_configured: false,
            git_enabled: false,
            status: 'sharko_system',
            issues: [],
          },
        ],
        total_healthy: 0,
        total_with_issues: 0,
        total_missing_in_argocd: 0,
        total_untracked_in_argocd: 0,
        total_disabled_in_git: 0,
      });
      // Catalog has 3 addons available (fetched eagerly on mount).
      mockGetAddonCatalog.mockResolvedValue({
        addons: [
          { addon_name: 'ingress-nginx', version: '4.7.0' },
          { addon_name: 'cert-manager', version: '1.12.0' },
          { addon_name: 'prometheus', version: '2.45.0' },
        ],
      });

      renderView('addons');

      // Wait for the page to load (cluster name appears).
      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // V3-BUG-2 fix: the "Add addon" button is visible even though
      // this cluster has 0 enabled addons — catalog was fetched eagerly,
      // so `noCatalog` is false (catalog has 3 addons).
      await waitFor(() => {
        expect(screen.getByTestId('manage-addons-enable-btn')).toBeInTheDocument();
      });

      // "No addons in catalog." is NOT shown (catalog is non-empty).
      expect(screen.queryByText('No addons in catalog.')).not.toBeInTheDocument();

      // Catalog fetch was called eagerly on mount.
      expect(mockGetAddonCatalog).toHaveBeenCalledTimes(1);
    });

    it('hides "Add addon" button and shows "No addons in catalog." when catalog is genuinely empty', async () => {
      // Cluster with 0 enabled addons.
      mockGetClusterComparison.mockResolvedValue({
        ...comparisonResponse,
        addon_comparisons: [],
        total_healthy: 0,
        total_with_issues: 0,
        total_missing_in_argocd: 0,
        total_untracked_in_argocd: 0,
        total_disabled_in_git: 0,
      });
      // Catalog is genuinely empty (0 addons available).
      mockGetAddonCatalog.mockResolvedValue({ addons: [] });

      renderView('addons');

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // Wait for catalog fetch to resolve.
      await waitFor(() => {
        expect(mockGetAddonCatalog).toHaveBeenCalledTimes(1);
      });

      // "Add addon" button is hidden (catalog is empty).
      expect(screen.queryByTestId('manage-addons-enable-btn')).not.toBeInTheDocument();

      // "No addons in catalog." is shown (honest empty-state).
      expect(screen.getByText('No addons in catalog.')).toBeInTheDocument();
    });

    it('V3-AM1: does not regress: cluster with enabled addons shows "Add addon" button', async () => {
      // Default comparisonResponse has 3 enabled addons.
      mockGetAddonCatalog.mockResolvedValue({
        addons: [
          { addon_name: 'ingress-nginx', version: '4.7.0' },
          { addon_name: 'cert-manager', version: '1.12.0' },
          { addon_name: 'prometheus', version: '2.45.0' },
        ],
      });

      renderView('addons');

      await waitFor(() => {
        expect(screen.getByText('prod-eu')).toBeInTheDocument();
      });

      // LW-22: Button is visible and reads "Add addon" (single plus from icon).
      await waitFor(() => {
        const button = screen.getByTestId('manage-addons-enable-btn');
        expect(button).toBeInTheDocument();
        expect(button).toHaveTextContent('Add addon');
      });

      // V3-AM1: Enabled addons appear in the comparison table (not the top strip).
      // The top strip is pending-only, so with no pending changes, no manage-addon-row elements.
      expect(screen.queryByTestId('manage-addon-row-ingress-nginx')).not.toBeInTheDocument();
      expect(screen.queryByTestId('manage-addon-row-cert-manager')).not.toBeInTheDocument();
      expect(screen.queryByTestId('manage-addon-row-prometheus')).not.toBeInTheDocument();

      // Enabled addons are in the comparison table instead
      expect(screen.getByText('ingress-nginx')).toBeInTheDocument();
      expect(screen.getByText('cert-manager')).toBeInTheDocument();

      // "No addons in catalog." is NOT shown.
      expect(screen.queryByText('No addons in catalog.')).not.toBeInTheDocument();
    });
  });

  // V3-AP1: addon preview always carries Apply/Discard; background poll can't
  // strand a pending toggle edit. Before this fix: enable an addon → Preview →
  // while preview is shown, background poll fires → reseeds addonToggles/
  // originalToggles from git → hasToggleChanges flips false → footer (Apply/
  // Discard) unmounts → but togglePreview state survives → dead-end preview.
  describe('V3-AP1: addon preview gate', () => {
    it('footer renders when preview is shown', async () => {
      // The fix: footer gate is `hasToggleChanges || togglePreview` instead of
      // just `hasToggleChanges`. Render the page, manually set togglePreview
      // state (simulating a "Preview changes" click), and assert "Apply Changes"
      // + "Discard" buttons are visible even when hasToggleChanges is false.
      mockUpdateClusterAddons.mockImplementation((_name: string, _payload: unknown, dryRun?: boolean) => {
        if (dryRun) {
          return Promise.resolve({
            pr_title: 'Remove prometheus from prod-eu',
            files_to_write: [{ path: 'configuration/managed-clusters.yaml', action: 'update' }],
          });
        }
        return Promise.resolve({ git: { merged: false, pr_id: 42 } });
      });

      const user = userEvent.setup();
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // W10 (V3 RW1.4): Remove moved into kebab menu
      const prometheusKebab = screen.getByLabelText(/actions for prometheus/i);
      await user.click(prometheusKebab);
      const removeItem = await screen.findByRole('menuitem', { name: /remove/i });
      await user.click(removeItem);

      // W9 (V3 RW1.7): "Review & open PR" visible after staging the removal.
      await waitFor(() => expect(screen.getByRole('button', { name: /review & open pr/i })).toBeInTheDocument());

      // Preview — clicking "Review & open PR" fires the dry-run.
      const previewBtn = screen.getByRole('button', { name: /review & open pr/i });
      fireEvent.click(previewBtn);

      // Wait for preview to render.
      await waitFor(() => expect(mockUpdateClusterAddons).toHaveBeenCalledWith('prod-eu', expect.anything(), true));
      await waitFor(() => expect(screen.getByText(/Remove prometheus from prod-eu/i)).toBeInTheDocument());

      // W9 (V3 RW1.7): once the preview is shown the primary button becomes
      // "Open PR" (the confirm); "Discard" is STILL visible with the preview.
      expect(screen.getByRole('button', { name: /^open pr$/i })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /Discard/i })).toBeInTheDocument();
    });

    it('Discard clears both the pending delta and the preview', async () => {
      mockUpdateClusterAddons.mockImplementation((_name: string, _payload: unknown, dryRun?: boolean) => {
        if (dryRun) {
          return Promise.resolve({
            pr_title: 'Remove prometheus from prod-eu',
            files_to_write: [{ path: 'configuration/managed-clusters.yaml', action: 'update' }],
          });
        }
        return Promise.resolve({ git: { merged: false, pr_id: 42 } });
      });

      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // W10 (V3 RW1.4): Remove moved into kebab menu
      const user = userEvent.setup();
      const prometheusKebab = screen.getByLabelText(/actions for prometheus/i);
      await user.click(prometheusKebab);
      const removeItem = await screen.findByRole('menuitem', { name: /remove/i });
      await user.click(removeItem);

      // W9 (V3 RW1.7): "Review & open PR" is the preview trigger.
      const previewBtn = await screen.findByRole('button', { name: /review & open pr/i });
      fireEvent.click(previewBtn);
      await waitFor(() => expect(screen.getByText(/Remove prometheus from prod-eu/i)).toBeInTheDocument());

      // Discard.
      const discardBtn = screen.getByRole('button', { name: /Discard/i });
      fireEvent.click(discardBtn);

      // Footer is gone (no pending changes, no preview) — neither the confirm
      // ("Open PR") nor the pre-preview trigger ("Review & open PR") remains.
      await waitFor(() => {
        expect(screen.queryByRole('button', { name: /open pr/i })).not.toBeInTheDocument();
      });
      expect(screen.queryByRole('button', { name: /review & open pr/i })).not.toBeInTheDocument();

      // Preview is gone.
      expect(screen.queryByText(/Remove prometheus from prod-eu/i)).not.toBeInTheDocument();
    });

    it('clean page (no changes, no preview) → no Apply/Discard footer', async () => {
      renderView('addons');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // W9 (V3 RW1.7): no pending changes, no preview → footer is not rendered.
      expect(screen.queryByRole('button', { name: /open pr/i })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /Discard/i })).not.toBeInTheDocument();
    });
  });

  // V3 U2: Diagnostics plain-English overview
  describe('V3 U2: Diagnostics section overview', () => {
    it('shows plain-English overview stating Sharko-own-connection + ArgoCD caveat', async () => {
      renderView('diagnostics');
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      // Overview text must state:
      // 1. Tests Sharko's own connection (using registered credentials)
      // 2. NOT testing ArgoCD's connection
      expect(screen.getByText(/Sharko itself/i)).toBeInTheDocument();
      expect(screen.getByText(/using the credentials you registered/i)).toBeInTheDocument();
      expect(screen.getByText(/not testing ArgoCD's connection/i)).toBeInTheDocument();

      // 3. Honest caveat: some checks read ArgoCD-side state — now behind
      // an InfoHint rather than always-visible prose (UI copy pass).
      fireEvent.click(screen.getByLabelText('What exactly do these checks look at?'));
      expect(screen.getByText(/read ArgoCD-side state/i)).toBeInTheDocument();
    });
  });

  // Walk day 4 locks, S1 — the "Managed cluster secret" panel rebuild:
  // real secret name in the title, ArgoCD-vocabulary Refresh/Sync/Diff
  // toolbar, Sync disabled with nothing to apply, Diff in plain words.
  describe('walk day 4 / S1: Managed cluster secret panel', () => {
    it('shows the real secret name (dimmer style) in the panel title and the Refresh / Sync / Diff toolbar', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        cluster: { ...comparisonResponse.cluster, managed_secret_name: 'argocd/prod-eu' },
      });
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      expect(screen.getByText('ArgoCD cluster connection')).toBeInTheDocument();
      expect(screen.getByText('— argocd/prod-eu')).toBeInTheDocument();
      expect(
        screen.getByText(
          "Shows connection health and whether this cluster’s addon selection matches Git.",
        ),
      ).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /^Refresh$/ })).toBeInTheDocument();
      // HL-1: the action is named for what it does — re-apply Sharko's own
      // addon labels — not "Sync". Round 3 ruling (2026-08-16) renamed it
      // again, from "Re-apply addon labels" to "Sync addon labels".
      expect(screen.getByRole('button', { name: /^Sync addon labels$/ })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /^Diff$/ })).toBeInTheDocument();
    });

    it('falls back to the generic title when no managed_secret_name is available', async () => {
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      expect(screen.getByText('ArgoCD cluster connection')).toBeInTheDocument();
      expect(screen.queryByText(/—\s*argocd\//)).not.toBeInTheDocument();
    });

    it('disables Sync addon labels when there is nothing to apply (no drift)', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        cluster: {
          ...comparisonResponse.cluster,
          last_reconcile: { time: '2026-08-01T12:00:00Z', outcome: 'succeeded' },
        },
      });
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      expect(screen.getByRole('button', { name: /^Sync addon labels$/ })).toBeDisabled();
      expect(screen.getByText('Synced')).toBeInTheDocument();
    });

    it('enables Sync addon labels and shows the "Out of sync — N addon differences" status once the secret has drifted from git', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        cluster: {
          ...comparisonResponse.cluster,
          last_reconcile: {
            time: '2026-08-01T12:00:00Z',
            outcome: 'succeeded',
            label_drift: { added: ['addons.sharko.dev/foo'], changed: ['env'] },
          },
        },
      });
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      expect(screen.getByRole('button', { name: /^Sync addon labels$/ })).toBeEnabled();
      expect(screen.getByText('Out of sync — 2 addon differences')).toBeInTheDocument();
    });

    it('Diff shows a plain-words summary of what differs, never the raw status vocabulary', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        cluster: {
          ...comparisonResponse.cluster,
          last_reconcile: {
            time: '2026-08-01T12:00:00Z',
            outcome: 'succeeded',
            label_drift: { added: ['addons.sharko.dev/foo'], removed: ['env'] },
          },
        },
      });
      const user = userEvent.setup();
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      await user.click(screen.getByRole('button', { name: /^Diff$/ }));

      expect(screen.getByText(/This secret is missing 1 addon label that Git expects/)).toBeInTheDocument();
      expect(screen.getByText(/This secret has 1 addon label that Git doesn't expect/)).toBeInTheDocument();
      // The raw ArgoCD/reconciler vocabulary must never appear as visible text.
      expect(screen.queryByText('OutOfSync')).not.toBeInTheDocument();
      expect(screen.queryByText('Label Drift Detected')).not.toBeInTheDocument();
      expect(screen.queryByText('Git vs Live Label Diff')).not.toBeInTheDocument();
    });

    it('Diff reports no differences when the secret already matches git', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        cluster: {
          ...comparisonResponse.cluster,
          last_reconcile: { time: '2026-08-01T12:00:00Z', outcome: 'succeeded' },
        },
      });
      const user = userEvent.setup();
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());

      await user.click(screen.getByRole('button', { name: /^Diff$/ }));
      expect(screen.getByText("No differences found at the last check — this secret's addon labels matched Git.")).toBeInTheDocument();
    });
  });

  // Walk day 4 locks, S2 + S3 — "Take ownership" gating and rename.
  describe('walk day 4 / S2 + S3: take ownership gating and rename', () => {
    it('shows the "Take ownership" button for a cluster Sharko does not already manage', async () => {
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      expect(screen.getByTestId('open-takeover')).toBeInTheDocument();
      expect(screen.getByText('Take ownership')).toBeInTheDocument();
    });

    it('hides "Take ownership" once the cluster is already Sharko-managed', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        cluster: { ...comparisonResponse.cluster, already_managed_by_sharko: true },
      });
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      expect(screen.queryByTestId('open-takeover')).not.toBeInTheDocument();
      expect(screen.queryByText('Take ownership')).not.toBeInTheDocument();
    });

    // Fix 19: a person who is not an admin used to see nothing at all where
    // the two buttons are, with no hint why.
    const ADMIN_ONLY_HINT = 'Only an admin can take ownership of this cluster or remove its old labels.';

    it('tells a non-admin why the ownership buttons are missing', async () => {
      const operatorAuth = {
        token: 't', username: 'op', role: 'operator', login: vi.fn(), logout: vi.fn(),
        isAuthenticated: true, isAdmin: false, loading: false, error: null,
      };
      const { MemoryRouter, Route, Routes } = await import('react-router-dom');
      const { ClusterDetail } = await import('@/views/ClusterDetail');
      const { AuthContext } = await import('@/hooks/useAuth');
      const { render: r, screen: s, waitFor: w } = await import('@testing-library/react');
      r(
        <AuthContext.Provider value={operatorAuth}>
          <MemoryRouter initialEntries={['/clusters/prod-eu']}>
            <Routes>
              <Route path="/clusters/:name" element={<ClusterDetail />} />
            </Routes>
          </MemoryRouter>
        </AuthContext.Provider>,
      );
      await w(() => expect(s.getByText('prod-eu')).toBeInTheDocument());
      expect(s.getByText(ADMIN_ONLY_HINT)).toBeInTheDocument();
      expect(s.queryByTestId('open-takeover')).not.toBeInTheDocument();
      expect(s.queryByTestId('open-drop-labels')).not.toBeInTheDocument();
    });

    it('once Sharko already owns the cluster, the non-admin line only talks about the labels (ep3 review G4)', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        cluster: { ...comparisonResponse.cluster, already_managed_by_sharko: true },
      });
      const operatorAuth = {
        token: 't', username: 'op', role: 'operator', login: vi.fn(), logout: vi.fn(),
        isAuthenticated: true, isAdmin: false, loading: false, error: null,
      };
      const { MemoryRouter, Route, Routes } = await import('react-router-dom');
      const { ClusterDetail } = await import('@/views/ClusterDetail');
      const { AuthContext } = await import('@/hooks/useAuth');
      const { render: r, screen: s, waitFor: w } = await import('@testing-library/react');
      r(
        <AuthContext.Provider value={operatorAuth}>
          <MemoryRouter initialEntries={['/clusters/prod-eu']}>
            <Routes>
              <Route path="/clusters/:name" element={<ClusterDetail />} />
            </Routes>
          </MemoryRouter>
        </AuthContext.Provider>,
      );
      await w(() => expect(s.getByText('prod-eu')).toBeInTheDocument());
      expect(s.getByText("Only an admin can remove this cluster's old labels.")).toBeInTheDocument();
      expect(s.queryByText(ADMIN_ONLY_HINT)).not.toBeInTheDocument();
      expect(s.queryByText(/take ownership/i)).not.toBeInTheDocument();
    });

    it('does not show the admin-only line to an admin', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        cluster: { ...comparisonResponse.cluster, adopted: true },
      });
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      expect(screen.queryByText(ADMIN_ONLY_HINT)).not.toBeInTheDocument();
      expect(screen.getByTestId('open-drop-labels')).toBeInTheDocument();
    });

    // Ep3 dry run, finding 18: a cluster Sharko registered itself has no old
    // labels, so the button only opened a dialog that said "nothing to remove".
    it('hides "Remove the old labels" on a cluster Sharko registered itself', async () => {
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      expect(screen.queryByTestId('open-drop-labels')).not.toBeInTheDocument();
      expect(screen.queryByText('Remove the old labels')).not.toBeInTheDocument();
    });

    it('shows "Remove the old labels" on a cluster that was taken over', async () => {
      mockGetClusterComparison.mockResolvedValueOnce({
        ...comparisonResponse,
        cluster: { ...comparisonResponse.cluster, taken_over: true },
      });
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      expect(screen.getByTestId('open-drop-labels')).toBeInTheDocument();
    });
  });

  // Walk day 4 locks, S4 — the status badge remembers Sharko's last test
  // across a remount instead of reverting to "Unknown". This is the exact
  // regression: testResult (tab-local React state) resets to null on
  // remount, so the fix must come from a value that survives that —
  // data.cluster.sharko_status, persisted server-side.
  describe('walk day 4 / S4: status badge remembers the persisted test result', () => {
    it('reads Sharko\'s persisted sharko_status, not just the in-session test result, and keeps reading it after a remount', async () => {
      const persistedResponse = {
        ...comparisonResponse,
        cluster: {
          ...comparisonResponse.cluster,
          // A known server_url keeps `notConnected` false so the badge
          // actually renders — see V2-cleanup-85.1's "not connected yet"
          // collapse, which hides the badge entirely when Sharko has no
          // ArgoCD signal of any kind.
          server_url: 'https://prod-eu.eks.amazonaws.com',
          sharko_status: 'Connected',
          last_test_at: '2026-08-01T12:00:00Z',
        },
        argocd_connection_status: 'Successful',
        total_healthy: 0,
      };
      mockGetClusterComparison.mockResolvedValue(persistedResponse);

      const { unmount } = renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      expect(screen.getByText('Connected')).toBeInTheDocument();

      // Simulate leaving the page and coming back: a brand new component
      // instance, so any tab-local React state (testResult) starts back at
      // null. Before the fix, this is exactly when the badge fell through
      // past testResult to ArgoCD's own signal and read "Unknown" even
      // though Sharko's own test had genuinely passed.
      unmount();
      renderView();
      await waitFor(() => expect(screen.getByText('prod-eu')).toBeInTheDocument());
      expect(screen.getByText('Connected')).toBeInTheDocument();
    });
  });
});

// ─────────────────────────────────────────────────────────────────────────────
// R2-5: the "cluster not found" screen is chosen by the STATUS CODE.
//
// This page used to pick between the not-found empty state and the ordinary
// error state by lower-casing the server's error sentence and looking in it
// for "not found", "404" and "cluster not found" — its own comment admitted it
// was guessing. The producer is `writeError(w, 404, "cluster not found")` in
// four handlers, so rewording that one sentence, or a 404 arriving phrased any
// other way, silently rendered the wrong screen.
//
// NOTHING COVERED THE BRANCH AT ALL before these tests: the empty state had no
// test, so the substring version was not "safe code with a stale guard", it was
// unguarded. Both directions are asserted here, and each fixture deliberately
// carries the sentence the OTHER outcome's search would have wanted, so
// neither can pass while the page is still reading words.
// ─────────────────────────────────────────────────────────────────────────────
describe('ClusterDetail — the not-found screen follows the status code', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockFetchTrackedPRs.mockResolvedValue({ prs: [] });
    mockGetAddonCatalog.mockResolvedValue({ addons: [] });
  });

  it('shows the not-found empty state on a 404, whatever the sentence says', async () => {
    mockGetClusterComparison.mockRejectedValue(
      // A 404 whose wording carries none of the three phrases the old search
      // hunted for. This is the case that used to render the ordinary error
      // screen — no link back to the clusters list, no mention of a pending
      // registration — for a cluster that simply is not there.
      new ApiError(404, { error: 'no such cluster in this repository' }, 'failed'),
    );
    renderView();

    expect(await screen.findByText(/Cluster "prod-eu" not found/i)).toBeInTheDocument();
    // The text names no file, and says "managed clusters" in plain words.
    expect(
      screen.getByText(/This cluster is not in your list of managed clusters\. /),
    ).toBeInTheDocument();
    expect(screen.queryByText(/managed-clusters\.yaml/)).not.toBeInTheDocument();
  });

  it('does NOT show it on a non-404, however much the sentence reads like one', async () => {
    mockGetClusterComparison.mockRejectedValue(
      // Every phrase the old search looked for, on a status that means
      // something else entirely. Under the old code this rendered the
      // "this cluster does not exist" screen for a cluster that does.
      new ApiError(502, { error: 'cluster not found in ArgoCD (404 from upstream): not found' }, 'failed'),
    );
    renderView();

    await waitFor(() =>
      expect(screen.getByText(/cluster not found in ArgoCD/i)).toBeInTheDocument(),
    );
    expect(screen.queryByText(/Cluster "prod-eu" not found/i)).not.toBeInTheDocument();
  });

  it('does NOT show it when the request never reached the server at all', async () => {
    // A dropped connection is not a 404. There is no status, so there is no
    // grounds for saying the cluster does not exist.
    mockGetClusterComparison.mockRejectedValue(new TypeError('Failed to fetch'));
    renderView();

    await waitFor(() =>
      expect(screen.queryByText(/Cluster "prod-eu" not found/i)).not.toBeInTheDocument(),
    );
  });
});

// Ep3 dry run, finding 7: a cluster ArgoCD knows but Sharko does not manage
// opens as "Sharko doesn't manage this cluster yet", with Adopt and Take
// ownership, not as "not found". Chosen by the typed code in the body.
describe('ClusterDetail — a cluster ArgoCD knows but Sharko does not manage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockFetchTrackedPRs.mockResolvedValue({ prs: [] });
    mockGetAddonCatalog.mockResolvedValue({ addons: [] });
  });

  it('shows "Sharko doesn\'t manage this cluster yet" with Adopt and Take ownership', async () => {
    mockGetClusterComparison.mockRejectedValue(
      new ApiError(404, { error: 'cluster not found', code: 'not_managed', argocd_known: true }, 'failed'),
    );
    renderView();

    expect(await screen.findByText("Sharko doesn't manage this cluster yet")).toBeInTheDocument();
    expect(screen.getByTestId('not-managed-adopt')).toBeInTheDocument();
    expect(screen.getByTestId('not-managed-takeover')).toHaveTextContent('Take ownership');
    expect(screen.queryByText(/Cluster "prod-eu" not found/i)).not.toBeInTheDocument();
  });

  it('keeps "not found" for a plain 404 and for a code that is not not_managed', async () => {
    mockGetClusterComparison.mockRejectedValue(
      new ApiError(404, { error: 'Sharko doesn\'t manage this cluster yet', code: 'something_else', argocd_known: true }, 'failed'),
    );
    renderView();
    expect(await screen.findByText(/Cluster "prod-eu" not found/i)).toBeInTheDocument();
    expect(screen.queryByTestId('not-managed-adopt')).not.toBeInTheDocument();
  });

  it('keeps "not found" when ArgoCD does not know the cluster either', async () => {
    mockGetClusterComparison.mockRejectedValue(
      new ApiError(404, { error: 'cluster not found', code: 'not_managed', argocd_known: false }, 'failed'),
    );
    renderView();
    expect(await screen.findByText(/Cluster "prod-eu" not found/i)).toBeInTheDocument();
  });

  it('Adopt opens the adopt dialog for this cluster', async () => {
    mockGetClusterComparison.mockRejectedValue(
      new ApiError(404, { error: 'cluster not found', code: 'not_managed', argocd_known: true }, 'failed'),
    );
    const user = userEvent.setup();
    renderView();
    await user.click(await screen.findByTestId('not-managed-adopt'));
    expect(await screen.findByText('Adopt Clusters')).toBeInTheDocument();
    expect(screen.getAllByText('prod-eu').length).toBeGreaterThan(0);
  });
});
