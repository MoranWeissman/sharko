import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { Dashboard } from '@/views/Dashboard';
import { api } from '@/services/api';
import { AddonStatesProvider } from '@/hooks/useAddonStates';
import { clearAllCached } from '@/lib/viewCache';

vi.mock('recharts', () => {
  const C = ({ children }: { children?: React.ReactNode }) => <div>{children}</div>;
  return { ResponsiveContainer: C, PieChart: C, Pie: () => <div />, Cell: () => null, Legend: () => null, Tooltip: () => null };
});

vi.mock('@/services/api', () => ({
  fetchTrackedPRs: vi.fn().mockResolvedValue({ prs: [] }),
  fetchMergedPRs: vi.fn().mockResolvedValue({ prs: [], limit: 20 }),
  refreshPR: vi.fn().mockResolvedValue({ status: 'ok' }),
  fetchAuditLog: vi.fn().mockResolvedValue({ entries: [] }),
  api: {
    getObservability: vi.fn().mockResolvedValue(null),
    getVersionMatrix: vi.fn().mockResolvedValue(null),
    getAttentionItems: vi.fn().mockResolvedValue([]),
    getClusters: vi.fn().mockResolvedValue({ clusters: [] }),
    getDashboardStats: vi.fn(),
    getMigrationStatus: vi.fn().mockResolvedValue({ format: 'empty', migration_available: false, message: '' }),
  },
}));

const base = {
  connections: { total: 1, active: 'dev' },
  clusters: { total: 2, connected: 2, pending: 0, untested: 0, missing: 0, failed: 0 },
  applications: {
    total: 1,
    by_sync_status: { synced: 0, out_of_sync: 0, unknown: 1 },
    by_health_status: { healthy: 0, progressing: 0, degraded: 0, unknown: 1 },
  },
  addons: { total_available: 3, enabled_deployments: 1 },
};

function renderDashboard() {
  return render(
    <MemoryRouter>
      <AddonStatesProvider>
        <Dashboard />
      </AddonStatesProvider>
    </MemoryRouter>,
  );
}

describe('Dashboard: screens that must not say false things', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    clearAllCached();
    (api.getDashboardStats as ReturnType<typeof vi.fn>).mockResolvedValue(base);
    (api.getAttentionItems as ReturnType<typeof vi.fn>).mockResolvedValue([]);
  });

  // LO-39
  it('an add-on ArgoCD cannot load counts as an open issue, not "No open issues"', async () => {
    (api.getAttentionItems as ReturnType<typeof vi.fn>).mockResolvedValue([
      {
        app_name: 'podinfo-prod', addon_name: 'podinfo', cluster: 'prod',
        health: 'Unknown', sync: 'Unknown', error: 'x', error_type: 'ComparisonError',
      },
    ]);
    renderDashboard();
    expect(await screen.findByText(/1 app unhealthy/i)).toBeInTheDocument();
    expect(screen.queryByText('No open issues')).not.toBeInTheDocument();
  });

  it('the version tile does not say "all on version" while a version cannot be loaded', async () => {
    (api.getAttentionItems as ReturnType<typeof vi.fn>).mockResolvedValue([
      {
        app_name: 'podinfo-prod', addon_name: 'podinfo', cluster: 'prod',
        health: 'Unknown', sync: 'Unknown', error_type: 'ComparisonError',
      },
    ]);
    renderDashboard();
    const tile = await screen.findByTestId('fleet-strip-upgrades');
    await waitFor(() => expect(tile.textContent).toContain('1 could not load'));
    expect(tile.textContent).not.toContain('all on version');
  });

  it('keeps "No open issues" and "all on version" when nothing is wrong', async () => {
    renderDashboard();
    expect(await screen.findByText('No open issues')).toBeInTheDocument();
    expect(screen.getByTestId('fleet-strip-upgrades').textContent).toContain('all on version');
  });

  // LO-40
  it('shows the clusters as "status unknown", not total 0, when ArgoCD could not be asked', async () => {
    (api.getDashboardStats as ReturnType<typeof vi.fn>).mockResolvedValue({
      ...base,
      clusters: { total: 3, connected: 0, pending: 0, untested: 0, missing: 0, failed: 0, unknown: 3 },
    });
    renderDashboard();
    const tile = await screen.findByTestId('fleet-strip-clusters');
    expect(tile.textContent).toContain('status unknown');
    expect(tile.textContent).toContain('total3');
    expect(tile.textContent).not.toContain('total0');
  });

  it('says ArgoCD already knows clusters when Sharko manages none yet', async () => {
    (api.getDashboardStats as ReturnType<typeof vi.fn>).mockResolvedValue({
      ...base,
      clusters: { total: 0, connected: 0, pending: 0, untested: 0, missing: 0, failed: 0, unknown: 0, argocd_only: 2 },
    });
    renderDashboard();
    expect((await screen.findByTestId('dashboard-empty-title')).textContent).toBe('Sharko does not manage any cluster yet');
    expect(screen.getByTestId('dashboard-empty-body').textContent).toContain('ArgoCD already knows 2 clusters.');
    expect(screen.queryByText('Nothing connected yet')).not.toBeInTheDocument();
  });

  // LO-126
  it('the add-on applications caption says Sharko\'s own connection checks are not counted', async () => {
    renderDashboard();
    const caption = await screen.findByTestId('fleet-strip-applications-title');
    expect(caption.getAttribute('title')).toBe(
      "Counts the add-on applications on your clusters. Sharko's own connection checks are not counted.",
    );
  });
});
