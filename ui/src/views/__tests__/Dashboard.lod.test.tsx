import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { Dashboard, issuesMayHaveAProblemText } from '@/views/Dashboard';
import { api } from '@/services/api';
import { AddonStatesProvider } from '@/hooks/useAddonStates';
import { ArgoCDAccessProvider } from '@/hooks/useArgoCDAccess';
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
    getVersionMatrix: vi.fn(),
    getAttentionItems: vi.fn().mockResolvedValue([]),
    getClusters: vi.fn().mockResolvedValue({ clusters: [] }),
    getDashboardStats: vi.fn(),
    getMigrationStatus: vi.fn().mockResolvedValue({ format: 'empty', migration_available: false, message: '' }),
  },
}));

// A clean estate: one healthy, synced app, and a version matrix that was
// really read with that app on its catalog version. (The old base had an app
// with unknown health and a matrix that came back empty, which is not clean.)
const base = {
  connections: { total: 1, active: 'dev' },
  clusters: { total: 2, connected: 2, pending: 0, untested: 0, missing: 0, failed: 0 },
  applications: {
    total: 1,
    by_sync_status: { synced: 1, out_of_sync: 0, unknown: 0 },
    by_health_status: { healthy: 1, progressing: 0, degraded: 0, unknown: 0 },
  },
  addons: { total_available: 3, enabled_deployments: 1 },
};

const cleanMatrix = {
  clusters: ['prod'],
  addons: [
    {
      addon_name: 'podinfo', catalog_version: '6.5.0', chart: 'podinfo',
      cells: { prod: { version: '6.5.0', health: 'Healthy', drift_from_catalog: false } },
    },
  ],
};

const NEVER = new Promise<never>(() => {});
const mock = (fn: unknown) => fn as ReturnType<typeof vi.fn>;

function attentionItem(health: string, errorType?: string) {
  return {
    app_name: 'podinfo-prod', addon_name: 'podinfo', cluster: 'prod',
    health, sync: 'Unknown', error: errorType ? 'x' : undefined, error_type: errorType,
  };
}

function renderDashboard(tokenRefused = false) {
  return render(
    <MemoryRouter>
      <ArgoCDAccessProvider value={{ tokenRefused, recheck: () => {} }}>
        <AddonStatesProvider>
          <Dashboard />
        </AddonStatesProvider>
      </ArgoCDAccessProvider>
    </MemoryRouter>,
  );
}

describe('Dashboard: screens that must not say false things', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    clearAllCached();
    (api.getDashboardStats as ReturnType<typeof vi.fn>).mockResolvedValue(base);
    (api.getAttentionItems as ReturnType<typeof vi.fn>).mockResolvedValue([]);
    mock(api.getVersionMatrix).mockResolvedValue(cleanMatrix);
    mock(api.getClusters).mockResolvedValue({ clusters: [] });
  });

  // LO-39, UI-2, PRE-UI-4: one rule feeds the issue count and the "could not
  // load" tile, whatever health ArgoCD reports next to the error.
  it.each([
    ['Unknown', 'needs a look'],
    ['Healthy', 'needs a look'],
    ['Degraded', 'unhealthy'],
    ['Missing', 'unhealthy'],
    ['Error', 'unhealthy'],
  ])('an add-on with health %s that ArgoCD cannot load the version of is an open issue at once, never "No open issues"', async (health, word) => {
    mock(api.getAttentionItems).mockResolvedValue([attentionItem(health, 'ComparisonError')]);
    renderDashboard();
    const issueLine = await screen.findByText(new RegExp(`^1 app (is )?${word}$`));
    expect(issueLine).toBeInTheDocument();
    const tile = screen.getByTestId('fleet-strip-upgrades');
    await waitFor(() => expect(tile.textContent).toContain('1 could not load'));
    expect(tile.textContent).not.toContain('all on version');
    expect(screen.queryByText('No open issues')).not.toBeInTheDocument();
    expect(screen.queryByText('Sharko cannot check for issues right now.')).not.toBeInTheDocument();
  });

  // PRE-UI-4: the old line called an app whose version could not load "unhealthy".
  it('says "need a look", not "unhealthy", for apps whose health is fine but whose version could not load', async () => {
    mock(api.getAttentionItems).mockResolvedValue([
      attentionItem('Healthy', 'ComparisonError'),
      { ...attentionItem('Unknown', 'ComparisonError'), app_name: 'b-prod', addon_name: 'b' },
    ]);
    renderDashboard();
    expect(await screen.findByText('2 apps need a look')).toBeInTheDocument();
    expect(screen.queryByText(/unhealthy/)).not.toBeInTheDocument();
  });

  it('the version tile does not say "all on version" while a version cannot be loaded', async () => {
    mock(api.getAttentionItems).mockResolvedValue([attentionItem('Unknown', 'ComparisonError')]);
    renderDashboard();
    const tile = await screen.findByTestId('fleet-strip-upgrades');
    await waitFor(() => expect(tile.textContent).toContain('1 could not load'));
    expect(tile.textContent).not.toContain('all on version');
  });

  it('keeps "No open issues" and "all on version" when the estate really is clean', async () => {
    renderDashboard();
    expect(await screen.findByText('No open issues')).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByTestId('fleet-strip-upgrades').textContent).toContain('all on version'),
    );
    expect(screen.queryByText('Sharko cannot check for issues right now.')).not.toBeInTheDocument();
  });

  // UI-1: nobody looked, so the page must not say "nothing is wrong".
  it('says it cannot check, never "No open issues", when the issue list failed to load', async () => {
    mock(api.getAttentionItems).mockRejectedValue(new Error('boom'));
    renderDashboard();
    expect((await screen.findByTestId('issues-not-checked')).textContent).toBe(
      'Sharko cannot check for issues right now.',
    );
    expect(screen.queryByText('No open issues')).not.toBeInTheDocument();
  });

  it('says it is checking, never "No open issues", before the issue list has answered', async () => {
    mock(api.getAttentionItems).mockReturnValue(NEVER);
    renderDashboard();
    expect((await screen.findByTestId('issues-checking')).textContent).toBe('Checking for issues...');
    expect(screen.queryByText('No open issues')).not.toBeInTheDocument();
  });

  it('while ArgoCD refuses the token: says it cannot check, shows the shared note, and the app pie says "status unknown"', async () => {
    mock(api.getAttentionItems).mockRejectedValue(new Error('refused'));
    mock(api.getClusters).mockResolvedValue({ clusters: [], argocd_unavailable_reason: 'auth_refused' });
    mock(api.getDashboardStats).mockResolvedValue({
      ...base,
      applications: { total: 0, by_sync_status: { synced: 0, out_of_sync: 0, unknown: 0 }, by_health_status: { healthy: 0, progressing: 0, degraded: 0, unknown: 0 } },
    });
    renderDashboard(true);
    expect((await screen.findByTestId('issues-not-checked')).textContent).toBe(
      'Sharko cannot check for issues right now.',
    );
    expect(screen.getByTestId('argocd-token-refused-note')).toBeInTheDocument();
    expect(screen.getByTestId('fleet-strip-applications-unknown').textContent).toBe('status unknown');
    expect(screen.getByTestId('fleet-strip-applications').textContent).not.toContain('total0');
    expect(screen.queryByText('No open issues')).not.toBeInTheDocument();
    // A refused token has its own note; "temporarily unreachable" would be wrong.
    expect(screen.queryByText(/temporarily unreachable/)).not.toBeInTheDocument();
  });

  // PRE-UI-2: /clusters answers 200 with the reason, it does not fail.
  it.each(['unreachable', 'answered_with_error'])('shows the ArgoCD banner when /clusters answers 200 with reason %s', async (reason) => {
    mock(api.getClusters).mockResolvedValue({ clusters: [], argocd_unavailable_reason: reason });
    renderDashboard();
    expect(await screen.findByText(/ArgoCD temporarily unreachable/)).toBeInTheDocument();
    expect((await screen.findByTestId('issues-not-checked')).textContent).toBe(
      'Sharko cannot check for issues right now.',
    );
    expect(screen.queryByText('No open issues')).not.toBeInTheDocument();
  });

  it('shows the ArgoCD banner when /clusters itself fails', async () => {
    mock(api.getClusters).mockRejectedValue(new Error('down'));
    renderDashboard();
    expect(await screen.findByText(/ArgoCD temporarily unreachable/)).toBeInTheDocument();
  });

  it('shows no ArgoCD banner when ArgoCD answered', async () => {
    renderDashboard();
    await screen.findByText('No open issues');
    expect(screen.queryByText(/temporarily unreachable/)).not.toBeInTheDocument();
  });

  // UI-1 / P6: a version matrix that could not be read is not "all on version".
  it('the version tile says it could not check when the version matrix failed to load', async () => {
    mock(api.getVersionMatrix).mockRejectedValue(new Error('boom'));
    renderDashboard();
    const tile = await screen.findByTestId('fleet-strip-upgrades');
    await waitFor(() => expect(tile.textContent).toContain('could not check'));
    expect(tile.textContent).not.toContain('all on version');
  });

  it('the version tile says it is checking, not "all on version", before the matrix has answered', async () => {
    mock(api.getVersionMatrix).mockReturnValue(NEVER);
    renderDashboard();
    const tile = await screen.findByTestId('fleet-strip-upgrades');
    expect(tile.textContent).toContain('checking...');
    expect(tile.textContent).not.toContain('all on version');
  });

  // PRE-UI-1: an app that went bad only minutes ago is named, not hidden
  // behind "No open issues". The word "settling" is locked out of the screen.
  it('names an app that went bad a few minutes ago instead of saying "No open issues"', async () => {
    mock(api.getAttentionItems).mockResolvedValue([
      { app_name: 'podinfo-prod', addon_name: 'podinfo', cluster: 'prod', health: 'Degraded', sync: 'Synced' },
    ]);
    renderDashboard();
    expect((await screen.findByTestId('issues-may-have-a-problem')).textContent).toBe(
      '1 app may have a problem, Sharko checks again in a few minutes',
    );
    expect(screen.queryByText('No open issues')).not.toBeInTheDocument();
    expect(document.body.textContent).not.toMatch(/settling/i);
  });

  it('names more than one such app in the plural', async () => {
    mock(api.getAttentionItems).mockResolvedValue([
      { app_name: 'podinfo-prod', addon_name: 'podinfo', cluster: 'prod', health: 'Degraded', sync: 'Synced' },
      { app_name: 'keda-prod', addon_name: 'keda', cluster: 'prod', health: 'Missing', sync: 'OutOfSync' },
    ]);
    renderDashboard();
    expect((await screen.findByTestId('issues-may-have-a-problem')).textContent).toBe(
      '2 apps may have a problem, Sharko checks again in a few minutes',
    );
    expect(document.body.textContent).not.toMatch(/settling/i);
  });

  it('the line for apps that went bad a few minutes ago has one sentence for one app and one for many', () => {
    expect(issuesMayHaveAProblemText(1)).toBe('1 app may have a problem, Sharko checks again in a few minutes');
    expect(issuesMayHaveAProblemText(3)).toBe('3 apps may have a problem, Sharko checks again in a few minutes');
    expect(issuesMayHaveAProblemText(1)).not.toMatch(/settling/i);
    expect(issuesMayHaveAProblemText(3)).not.toMatch(/settling/i);
  });

  it('names apps with no status reported instead of saying "No open issues"', async () => {
    mock(api.getAttentionItems).mockResolvedValue([attentionItem('Unknown')]);
    renderDashboard();
    expect((await screen.findByTestId('issues-no-status')).textContent).toBe('1 app with no status reported');
    expect(screen.queryByText('No open issues')).not.toBeInTheDocument();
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

  // LO-126, UI-5: the sentence must be reachable without a mouse.
  it('the add-on applications caption says Sharko\'s own connection checks are not counted, in a hint anyone can open', async () => {
    renderDashboard();
    const caption = await screen.findByTestId('fleet-strip-applications-title');
    const sentence = "Counts the add-on applications on your clusters. Sharko's own connection checks are not counted.";
    expect(caption.getAttribute('title')).toBe(sentence);
    expect(screen.queryByText(sentence)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'What does this count?' }));
    expect(await screen.findByText(sentence)).toBeInTheDocument();
  });
});
