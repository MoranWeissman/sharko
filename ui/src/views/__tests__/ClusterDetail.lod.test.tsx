import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { ClusterDetail } from '@/views/ClusterDetail';
import { AuthContext } from '@/hooks/useAuth';

// LO-d story: pins for ClusterDetail sentences.
// (Header copied from the checked-now test.) Walk 2, serious 2: the cluster page said "Synced" and "No differences" with
// full confidence while the labels were different right now, because it showed
// the last background check without saying so. Now the pill says it is the
// last check's answer, the Diff starts a fresh check, and the words say when.

function authFor(role: 'admin' | 'operator' | 'viewer') {
  return {
    token: 't', username: role, role, login: vi.fn(), logout: vi.fn(),
    isAuthenticated: true, isAdmin: role === 'admin', loading: false, error: null,
  };
}

const mockGetClusterComparison = vi.fn();
const mockReconcile = vi.fn();
const mockTestConnection = vi.fn();
const mockTestProvider = vi.fn();

vi.mock('@/services/api', async () => {
  const actual = await vi.importActual<typeof import('@/services/api')>('@/services/api');
  return {
    ...actual,
    api: {
      getClusterComparison: (...a: unknown[]) => mockGetClusterComparison(...a),
      getConnections: vi.fn().mockResolvedValue({ connections: [], active_connection: '' }),
      getAddonCatalog: vi.fn().mockResolvedValue({ addons: [] }),
      getAIStatus: vi.fn().mockResolvedValue({ enabled: false }),
      getClusterHistory: vi.fn().mockResolvedValue({ history: [] }),
      getClusterChanges: vi.fn().mockResolvedValue({ changes: [] }),
      testConnection: (...a: unknown[]) => mockTestConnection(...a),
      testProvider: (...a: unknown[]) => mockTestProvider(...a),
    },
    fetchTrackedPRs: vi.fn().mockResolvedValue({ prs: [] }),
    reconcileCluster: (...a: unknown[]) => mockReconcile(...a),
  };
});

function baseComparisonResponse(overrides?: {
  label_drift?: {
    added?: string[];
    removed?: string[];
    changed?: string[];
  };
}) {
  const lastReconcile: {
    time: string;
    outcome: 'succeeded' | 'failed' | 'skipped';
    message?: string;
    label_drift?: {
      added?: string[];
      removed?: string[];
      changed?: string[];
    };
  } = {
    time: new Date(Date.now() - 5 * 60 * 1000).toISOString(),
    outcome: 'succeeded',
  };

  if (overrides?.label_drift) {
    lastReconcile.label_drift = overrides.label_drift;
  }

  return {
    cluster: {
      name: 'prod-eu',
      labels: { env: 'prod' },
      server_version: '1.28',
      connection_status: 'connected',
      addon_secrets_ready: true,
      last_reconcile: lastReconcile,
    },
    git_total_addons: 1,
    git_enabled_addons: 1,
    git_disabled_addons: 0,
    argocd_total_applications: 1,
    argocd_healthy_applications: 1,
    argocd_synced_applications: 1,
    argocd_degraded_applications: 0,
    argocd_out_of_sync_applications: 0,
    addon_comparisons: [
      {
        addon_name: 'ingress-nginx',
        git_configured: true,
        git_version: '4.7.0',
        git_enabled: true,
        environment_version: '4.7.0',
        has_version_override: false,
        argocd_deployed: true,
        argocd_deployed_version: '4.7.0',
        argocd_namespace: 'ingress',
        argocd_health_status: 'Healthy',
        status: 'healthy',
        issues: [],
      },
    ],
    total_healthy: 1,
    total_with_issues: 0,
    total_missing_in_argocd: 0,
    total_untracked_in_argocd: 0,
    total_disabled_in_git: 0,
  };
}


function renderAs(role: 'admin' | 'operator' | 'viewer', url = '/clusters/prod-eu') {
  return render(
    <AuthContext.Provider value={authFor(role)}>
      <MemoryRouter initialEntries={[url]}>
        <Routes>
          <Route path="/clusters/:name" element={<ClusterDetail />} />
        </Routes>
      </MemoryRouter>
    </AuthContext.Provider>,
  );
}

describe('ClusterDetail — LO-41 a green Synced needs a fresh check', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockReconcile.mockResolvedValue({ status: 'accepted', message: 'ok' });
  });

  it('an old check shows a neutral Synced pill, not a green one', async () => {
    mockGetClusterComparison.mockResolvedValue(baseComparisonResponse()); // checked 5 minutes ago
    renderAs('viewer');
    await screen.findByText('prod-eu');
    const pill = screen.getByText('Synced');
    expect(pill.className).not.toContain('text-green-700');
    fireEvent.click(screen.getByRole('button', { name: /^Diff$/ }));
    expect(screen.getByTestId('diff-no-differences-text').className).not.toContain('text-green-700');
    expect(screen.getByTestId('diff-no-differences-icon').getAttribute('class')).not.toContain('text-green-600');
  });

  it('a check from a few seconds ago keeps the green Synced pill', async () => {
    const base = baseComparisonResponse();
    base.cluster.last_reconcile.time = new Date(Date.now() - 2000).toISOString();
    mockGetClusterComparison.mockResolvedValue(base);
    renderAs('viewer');
    await screen.findByText('prod-eu');
    expect(screen.getByText('Synced').className).toContain('text-green-700');
    fireEvent.click(screen.getByRole('button', { name: /^Diff$/ }));
    expect(screen.getByTestId('diff-no-differences-text').className).toContain('text-green-700');
  });
});

describe('ClusterDetail - LO-59 the label says what the pill is about', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('the pill is named "Add-on choice", not "Sync status", so it cannot read as a clash with the connection page', async () => {
    mockGetClusterComparison.mockResolvedValue(baseComparisonResponse());
    renderAs('viewer');
    await screen.findByText('prod-eu');
    expect(screen.getByTestId('addon-choice-label').textContent).toBe('Add-on choice');
    expect(screen.queryByText(/^Sync status$/i)).toBeNull();
  });
});
