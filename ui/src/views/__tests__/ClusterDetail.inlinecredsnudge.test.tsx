import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { ClusterDetail } from '@/views/ClusterDetail';
import { AuthContext } from '@/hooks/useAuth';

// V2-cleanup-89.6 — migrate nudge on ClusterDetail. When a cluster's
// managed-clusters.yaml entry records creds_source: inline-kubeconfig
// (mirrored onto the read model as Cluster.creds_source), Sharko shows a
// light nudge toward migrating to a secret-store pointer. Clusters
// registered any other way (or predating the field) show nothing.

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

const mockGetClusterComparison = vi.fn();
const mockFetchTrackedPRs = vi.fn();

vi.mock('@/services/api', async () => {
  const actual = await vi.importActual<typeof import('@/services/api')>('@/services/api');
  return {
    ...actual,
    api: {
      getClusterComparison: (...args: unknown[]) => mockGetClusterComparison(...args),
      getConnections: vi.fn().mockResolvedValue({ connections: [], active_connection: '' }),
      getAddonCatalog: vi.fn().mockResolvedValue({ addons: [] }),
      getAIStatus: vi.fn().mockResolvedValue({ enabled: false }),
      getClusterHistory: vi.fn().mockResolvedValue({ history: [] }),
      getClusterChanges: vi.fn().mockResolvedValue({ changes: [] }),
    },
    fetchTrackedPRs: (...args: unknown[]) => mockFetchTrackedPRs(...args),
  };
});

function baseComparisonResponse(credsSource?: string) {
  return {
    cluster: {
      name: 'prod-eu',
      labels: { env: 'prod' },
      server_version: '1.28',
      connection_status: 'connected',
      addon_secrets_ready: true,
      ...(credsSource ? { creds_source: credsSource } : {}),
    },
    git_total_addons: 1,
    git_enabled_addons: 1,
    git_disabled_addons: 0,
    argocd_total_applications: 1,
    argocd_healthy_applications: 1,
    argocd_synced_applications: 1,
    argocd_degraded_applications: 0,
    argocd_out_of_sync_applications: 0,
    addon_comparisons: [],
    total_healthy: 0,
    total_with_issues: 0,
    total_missing_in_argocd: 0,
    total_untracked_in_argocd: 0,
    total_disabled_in_git: 0,
  };
}

function renderView() {
  return render(
    <AuthContext.Provider value={adminAuth}>
      <MemoryRouter initialEntries={['/clusters/prod-eu']}>
        <Routes>
          <Route path="/clusters/:name" element={<ClusterDetail />} />
        </Routes>
      </MemoryRouter>
    </AuthContext.Provider>,
  );
}

describe('ClusterDetail — inline-credentials migrate nudge (V2-cleanup-89.6)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockFetchTrackedPRs.mockResolvedValue({ prs: [] });
  });

  it('shows the migrate nudge when creds_source is inline-kubeconfig', async () => {
    mockGetClusterComparison.mockResolvedValue(baseComparisonResponse('inline-kubeconfig'));
    renderView();

    await waitFor(() => {
      expect(screen.getByText('prod-eu')).toBeInTheDocument();
    });

    // LO-47: the note says where the login lives and links the real steps.
    const note = screen.getByTestId('inline-creds-note');
    expect(note.textContent).toBe(
      'This cluster uses a pasted kubeconfig that is kept only in ArgoCD. If that ArgoCD Secret is lost, so is the login. Move it to a secrets store',
    );
    expect(within(note).getByRole('link', { name: 'Move it to a secrets store' })).toHaveAttribute(
      'href',
      'https://sharko.readthedocs.io/en/latest/operator/migrate-inline-credentials/',
    );
    expect(document.body.textContent).not.toContain('consider migrating');
  });

  it('Settings shows no editable Secret name for a pasted kubeconfig, and links the steps', async () => {
    mockGetClusterComparison.mockResolvedValue(baseComparisonResponse('inline-kubeconfig'));
    render(
      <AuthContext.Provider value={adminAuth}>
        <MemoryRouter initialEntries={['/clusters/prod-eu?section=settings']}>
          <Routes>
            <Route path="/clusters/:name" element={<ClusterDetail />} />
          </Routes>
        </MemoryRouter>
      </AuthContext.Provider>,
    );
    const row = await screen.findByTestId('inline-settings-row');
    expect(row.textContent).toContain('Cluster login');
    expect(row.textContent).toContain('Pasted kubeconfig, kept only in ArgoCD. It has no secret name.');
    expect(screen.queryByText('Secret name')).toBeNull();
    expect(screen.queryByLabelText('Edit secret name')).toBeNull();
    expect(within(row).getByRole('link', { name: 'Move it to a secrets store' })).toBeInTheDocument();
  });

  it('Settings still shows the Secret name for a secret-store cluster', async () => {
    mockGetClusterComparison.mockResolvedValue(baseComparisonResponse('secret-kubeconfig'));
    render(
      <AuthContext.Provider value={adminAuth}>
        <MemoryRouter initialEntries={['/clusters/prod-eu?section=settings']}>
          <Routes>
            <Route path="/clusters/:name" element={<ClusterDetail />} />
          </Routes>
        </MemoryRouter>
      </AuthContext.Provider>,
    );
    expect(await screen.findByText('Secret name')).toBeInTheDocument();
    expect(screen.queryByTestId('inline-settings-row')).toBeNull();
  });

  it('does not show the nudge for a secret-kubeconfig cluster', async () => {
    mockGetClusterComparison.mockResolvedValue(baseComparisonResponse('secret-kubeconfig'));
    renderView();

    await waitFor(() => {
      expect(screen.getByText('prod-eu')).toBeInTheDocument();
    });

    expect(screen.queryByText(/kept only in ArgoCD/)).not.toBeInTheDocument();
  });

  it('does not show the nudge when creds_source is absent (record predates the field)', async () => {
    mockGetClusterComparison.mockResolvedValue(baseComparisonResponse());
    renderView();

    await waitFor(() => {
      expect(screen.getByText('prod-eu')).toBeInTheDocument();
    });

    expect(screen.queryByText(/kept only in ArgoCD/)).not.toBeInTheDocument();
  });
});
