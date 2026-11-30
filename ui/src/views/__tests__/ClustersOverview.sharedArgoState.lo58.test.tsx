import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { ClustersOverview } from '@/views/ClustersOverview';
import { AuthContext } from '@/hooks/useAuth';
import { ArgoCDAccessProvider, ARGOCD_TOKEN_REFUSED_NOTE } from '@/hooks/useArgoCDAccess';

// LO-58: the top banner and the cluster rows used to disagree for up to 30 s,
// because each asked ArgoCD on its own clock. Now the rows follow the one
// shared state: when it flips, the page reloads at once; when the page's own
// answer disagrees with it, the page asks the app to look again.

const adminAuth = {
  token: 't', username: 'admin', role: 'admin', login: vi.fn(), logout: vi.fn(),
  isAuthenticated: true, isAdmin: true, loading: false, error: null,
};

const mockGetClusters = vi.fn();

vi.mock('@/services/api', async () => {
  const actual = await vi.importActual<typeof import('@/services/api')>('@/services/api');
  return {
    ...actual,
    api: {
      getClusters: (...a: unknown[]) => mockGetClusters(...a),
      getAddonCatalog: () => Promise.resolve({ addons: [] }),
      health: () => Promise.resolve({ status: 'healthy', version: 't', cluster_test_available: true }),
      getAllowInlineCredentials: () => Promise.resolve({ allow_inline_credentials: true }),
      getAvailableClusters: () => Promise.resolve([]),
    },
  };
});

const inGit = { name: 'prod-eu', labels: {}, managed: true, connection_status: 'unknown' };

function response(extra: Record<string, unknown> = {}) {
  return {
    clusters: [inGit],
    health_stats: { total_in_git: 1, connected: 0, failed: 0, missing_from_argocd: 0, not_in_git: 0 },
    pending_registrations: [],
    orphan_registrations: [],
    ...extra,
  };
}

function view(tokenRefused: boolean, recheck: () => void) {
  return (
    <ArgoCDAccessProvider value={{ tokenRefused, recheck }}>
      <AuthContext.Provider value={adminAuth}>
        <MemoryRouter>
          <ClustersOverview />
        </MemoryRouter>
      </AuthContext.Provider>
    </ArgoCDAccessProvider>
  );
}

describe('ClustersOverview follows the shared refused-token state (LO-58)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('reloads the rows the moment the shared state flips, not 30 s later', async () => {
    mockGetClusters.mockResolvedValue(response());
    const recheck = vi.fn();
    const { rerender } = render(view(false, recheck));
    await screen.findByText('prod-eu');
    await waitFor(() => expect(mockGetClusters).toHaveBeenCalledTimes(1));
    expect(screen.queryByTestId('argocd-status-unknown')).toBeNull();

    // The banner's poll now sees the refused token; the next /clusters answer agrees.
    mockGetClusters.mockResolvedValue(response({ argocd_unavailable_reason: 'auth_refused' }));
    rerender(view(true, recheck));

    await waitFor(() => expect(mockGetClusters).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.getAllByTestId('argocd-status-unknown').length).toBeGreaterThan(0));
    expect(screen.getByTestId('argocd-status-unknown-note').textContent).toBe(ARGOCD_TOKEN_REFUSED_NOTE);

    // And back again when the token is replaced.
    mockGetClusters.mockResolvedValue(response());
    rerender(view(false, recheck));
    await waitFor(() => expect(mockGetClusters).toHaveBeenCalledTimes(3));
    await waitFor(() => expect(screen.queryByTestId('argocd-status-unknown')).toBeNull());
  });

  it('asks the app to look again when its own answer says refused but the shared state does not', async () => {
    mockGetClusters.mockResolvedValue(response({ argocd_unavailable_reason: 'auth_refused' }));
    const recheck = vi.fn();
    render(view(false, recheck));
    await screen.findByText('prod-eu');
    await waitFor(() => expect(recheck).toHaveBeenCalledTimes(1));
  });

  it('asks the app to look again when the shared state says refused but its own answer does not', async () => {
    mockGetClusters.mockResolvedValue(response());
    const recheck = vi.fn();
    render(view(true, recheck));
    await screen.findByText('prod-eu');
    await waitFor(() => expect(recheck).toHaveBeenCalledTimes(1));
  });

  it('does not ask again when both agree', async () => {
    mockGetClusters.mockResolvedValue(response({ argocd_unavailable_reason: 'auth_refused' }));
    const recheck = vi.fn();
    render(view(true, recheck));
    await screen.findByText('prod-eu');
    await waitFor(() => expect(mockGetClusters).toHaveBeenCalledTimes(1));
    expect(recheck).not.toHaveBeenCalled();
    // No second copy of the sentence: the page's own note already says it.
    expect(screen.queryByTestId('argocd-token-refused-note')).toBeNull();
  });
});
