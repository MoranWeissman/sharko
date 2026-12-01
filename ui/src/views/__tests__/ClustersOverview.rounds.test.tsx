import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent, act } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { ClustersOverview, AVAILABLE_CHECK_FAILED, AVAILABLE_TOKEN_REFUSED, availableFailureKind, notePageRunServerTime } from '@/views/ClustersOverview';
import { ApiError } from '@/services/api';
import { AuthContext } from '@/hooks/useAuth';

// EP3 round S (S27, S29, S36): the Clusters page and the list of clusters
// ArgoCD already knows. Each test fails without its fix.

const adminAuth = {
  token: 't', username: 'admin', role: 'admin', login: vi.fn(), logout: vi.fn(),
  isAuthenticated: true, isAdmin: true, loading: false, error: null,
};

const mockGetClusters = vi.fn();
const mockGetAvailable = vi.fn();
const mockTest = vi.fn();
const mockAdopt = vi.fn();

vi.mock('@/services/api', async () => {
  const actual = await vi.importActual<typeof import('@/services/api')>('@/services/api');
  return {
    ...actual,
    testClusterConnection: (...a: unknown[]) => mockTest(...a),
    adoptClusters: (...a: unknown[]) => mockAdopt(...a),
    // The Take ownership window waits on its checks for the whole test.
    takeoverPreflight: () => new Promise(() => {}),
    api: {
      getClusters: (...a: unknown[]) => mockGetClusters(...a),
      getAddonCatalog: () => Promise.resolve({ addons: [] }),
      health: () => Promise.resolve({ status: 'healthy', version: 't', cluster_test_available: true }),
      getAllowInlineCredentials: () => Promise.resolve({ allow_inline_credentials: true }),
      getAvailableClusters: (...a: unknown[]) => mockGetAvailable(...a),
    },
  };
});

const managed = {
  name: 'sharko-managed', labels: {}, managed: true,
  connection_status: 'connected', server_version: '1.29',
};
const fiveManaged = [1, 2, 3, 4, 5].map((n) => ({ ...managed, name: `sharko-${n}` }));
const fiveStats = { total_in_git: 5, connected: 5, failed: 0, missing_from_argocd: 0, not_in_git: 0 };

function response(extra: Partial<Record<string, unknown>> = {}) {
  return {
    clusters: [managed],
    health_stats: { total_in_git: 1, connected: 1, failed: 0, missing_from_argocd: 0, not_in_git: 0 },
    pending_registrations: [],
    orphan_registrations: [],
    ...extra,
  };
}

function renderView() {
  return render(
    <AuthContext.Provider value={adminAuth}>
      <MemoryRouter>
        <ClustersOverview />
      </MemoryRouter>
    </AuthContext.Provider>,
  );
}

const hint = () => screen.queryByTestId('argocd-known-hint');
const failedLine = () => screen.queryByTestId('argocd-known-failed');

async function openAddClusterAsUser() {
  fireEvent.click(screen.getByRole('button', { name: /add cluster/i }));
  await screen.findByText('Register New Cluster');
  fireEvent.change(screen.getAllByRole('combobox')[0], { target: { value: 'user' } });
}

const NO_GIT =
  'Sharko has no usable Git connection. Open Settings and check the active connection: the Git provider, the repository it points at, and the access token.';
const NO_ARGOCD =
  'Sharko has no usable ArgoCD connection. Open Settings and check the active connection: the ArgoCD server address and the ArgoCD token.';

describe('ClustersOverview - round S', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    sessionStorage.clear();
    mockGetAvailable.mockResolvedValue([]);
  });

  // S27
  it('a 403 from /clusters/available (a viewer) says nothing', async () => {
    mockGetClusters.mockResolvedValue(response());
    mockGetAvailable.mockRejectedValue(new ApiError(403, { error: 'forbidden' }, 'forbidden'));
    renderView();
    await screen.findByText('sharko-managed');
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    expect(failedLine()).toBeNull();
    expect(screen.queryByText(AVAILABLE_CHECK_FAILED)).toBeNull();
  });

  it('no usable Git connection says nothing about refreshing', async () => {
    mockGetClusters.mockResolvedValue(response());
    mockGetAvailable.mockRejectedValue(new ApiError(502, { error: NO_GIT }, NO_GIT));
    renderView();
    await screen.findByText('sharko-managed');
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    expect(failedLine()).toBeNull();
  });

  it('a real failure (ArgoCD not answering) still says it could not check', async () => {
    mockGetClusters.mockResolvedValue(response());
    mockGetAvailable.mockRejectedValue(new ApiError(502, { error: 'Sharko could not read ArgoCD' }, 'x'));
    renderView();
    expect(await screen.findByTestId('argocd-known-failed')).toHaveTextContent(AVAILABLE_CHECK_FAILED);
  });

  // LO-58: a refused token cannot be fixed by a refresh, so the page must not say so.
  it('LO-58: a refused ArgoCD token says what to change, never "Refresh to try again"', async () => {
    const refused = "ArgoCD refused Sharko's token while listing the clusters it knows. The token may be expired or wrong — replace it on the ArgoCD connection in Settings and try again.";
    mockGetClusters.mockResolvedValue(response());
    mockGetAvailable.mockRejectedValue(new ApiError(502, { error: refused }, refused));
    renderView();
    const line = await screen.findByTestId('argocd-known-failed');
    expect(line.textContent).toBe(
      "ArgoCD refused Sharko's token, so Sharko could not check which other clusters it knows. Replace the ArgoCD token in Settings → Connection. Refreshing will not fix this.",
    );
    expect(AVAILABLE_TOKEN_REFUSED).toBe(line.textContent);
    expect(line.textContent).not.toMatch(/Refresh to try again/);
    expect(line.textContent).not.toMatch(/Connections/);
  });

  it('LO-58: a missing ArgoCD permission sorts as refused too', () => {
    const m = "Sharko's ArgoCD account is not allowed to list the clusters it knows. Grant that account permission and try again.";
    expect(availableFailureKind(new ApiError(502, { error: m }, m))).toBe('refused');
  });

  it('sorts each failure the right way', () => {
    expect(availableFailureKind(new ApiError(403, { error: 'no' }, 'no'))).toBe('skipped');
    expect(availableFailureKind(new ApiError(401, { error: 'no' }, 'no'))).toBe('skipped');
    expect(availableFailureKind(new ApiError(502, { error: NO_GIT }, NO_GIT))).toBe('skipped');
    expect(availableFailureKind(new ApiError(503, { error: NO_ARGOCD }, NO_ARGOCD))).toBe('skipped');
    expect(availableFailureKind(new ApiError(502, { error: 'upstream' }, 'upstream'))).toBe('failed');
    expect(availableFailureKind(new ApiError(500, { error: 'boom' }, 'boom'))).toBe('failed');
    expect(availableFailureKind(new TypeError('Failed to fetch'))).toBe('failed');
  });

  // S29
  it('the page search does not hide clusters from the Add Cluster picker, its count or its one-cluster pick', async () => {
    mockGetClusters.mockResolvedValue(response({ clusters: fiveManaged, health_stats: fiveStats }));
    mockGetAvailable.mockResolvedValue([{ name: 'stage-1', server_url: 'https://stage-1:6443' }]);
    renderView();
    await waitFor(() => expect(hint()).not.toBeNull());
    fireEvent.change(screen.getByPlaceholderText('Search clusters by name...'), { target: { value: 'sharko' } });
    // The hint follows the page filter.
    await waitFor(() => expect(hint()).toBeNull());
    await openAddClusterAsUser();
    expect(
      await screen.findByText(
        "ArgoCD already knows about 1 cluster Sharko doesn't manage yet. Pick one to adopt it instead of typing its coordinates by hand.",
      ),
    ).toBeInTheDocument();
    expect(await screen.findByRole('button', { name: 'Adopt stage-1' })).not.toBeDisabled();
    expect(screen.queryByTestId('discovered-empty')).toBeNull();
  });

  it('the page status filter does not hide a cluster /clusters lists from the picker', async () => {
    mockGetClusters.mockResolvedValue(response({
      clusters: [...fiveManaged, { name: 'argo-known', labels: {}, managed: false, connection_status: 'not_in_git', server_url: 'https://k:6443' }],
      health_stats: { ...fiveStats, not_in_git: 1 },
    }));
    renderView();
    await waitFor(() => expect(hint()).toHaveTextContent('1 cluster'));
    fireEvent.change(document.getElementById('managed-status-filter')!, { target: { value: 'connected' } });
    await waitFor(() => expect(hint()).toBeNull());
    await openAddClusterAsUser();
    expect(await screen.findByRole('button', { name: 'Adopt argo-known' })).not.toBeDisabled();
  });

  // S36
  it('a failed check never says "no other clusters there to adopt"', async () => {
    mockGetClusters.mockResolvedValue(response());
    mockGetAvailable.mockRejectedValue(new Error('network down'));
    renderView();
    await screen.findByTestId('argocd-known-failed');
    await openAddClusterAsUser();
    expect(await screen.findByTestId('discovered-check-failed')).toHaveTextContent(AVAILABLE_CHECK_FAILED);
    expect(screen.queryByTestId('discovered-empty')).toBeNull();
    expect(screen.queryByText('Sharko checked ArgoCD — no other clusters there to adopt.')).toBeNull();
  });

  it('a check that was not allowed never says "Sharko checked ArgoCD" either', async () => {
    mockGetClusters.mockResolvedValue(response());
    mockGetAvailable.mockRejectedValue(new ApiError(502, { error: NO_GIT }, NO_GIT));
    renderView();
    await screen.findByText('sharko-managed');
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    await openAddClusterAsUser();
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    expect(screen.queryByTestId('discovered-empty')).toBeNull();
  });

  it('a check that worked and found nothing says so', async () => {
    mockGetClusters.mockResolvedValue(response());
    mockGetAvailable.mockResolvedValue([]);
    renderView();
    await screen.findByText('sharko-managed');
    await openAddClusterAsUser();
    expect(await screen.findByTestId('discovered-empty')).toHaveTextContent(
      'Sharko checked ArgoCD — no other clusters there to adopt.',
    );
  });

  // S34
  it('no 30 s reload while Take ownership is open, and the window stays on screen', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      mockGetClusters.mockResolvedValue(response({ clusters: [], health_stats: { total_in_git: 0, connected: 0, failed: 0, missing_from_argocd: 0, not_in_git: 0 } }));
      mockGetAvailable.mockResolvedValue([{ name: 'stage-1', server_url: 'https://stage-1:6443' }]);
      renderView();
      await waitFor(() => expect(hint()).not.toBeNull());
      await openAddClusterAsUser();
      fireEvent.click(await screen.findByRole('button', { name: 'Take ownership of stage-1' }));
      expect(await screen.findByText('Take ownership of this cluster')).toBeInTheDocument();
      // Any reload from now on fails. With no rows on the page, a failed
      // reload used to bring up the error screen and take the window away.
      mockGetClusters.mockRejectedValue(new Error('ArgoCD is not answering'));
      const before = mockGetClusters.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(65_000);
      });
      expect(mockGetClusters.mock.calls.length).toBe(before);
      expect(screen.getByText('Take ownership of this cluster')).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('a reload that fails after an adopt, with no rows on the page, keeps the Adopt window and its result', async () => {
    const empty = { total_in_git: 0, connected: 0, failed: 0, missing_from_argocd: 0, not_in_git: 0 };
    mockGetClusters.mockResolvedValueOnce(response({ clusters: [], health_stats: empty }));
    mockGetAvailable.mockResolvedValue([{ name: 'stage-1', server_url: 'https://stage-1:6443' }]);
    mockTest.mockResolvedValue({ success: true, stage: 'connectivity', duration_ms: 5, reachable: true, server_version: '1.29.0' });
    mockAdopt.mockResolvedValue({
      results: [{ name: 'stage-1', status: 'success', merged: false, git: { pr_url: 'https://github.com/o/r/pull/9' } }],
    });
    renderView();
    await waitFor(() => expect(hint()).not.toBeNull());
    await openAddClusterAsUser();
    fireEvent.click(await screen.findByRole('button', { name: 'Adopt stage-1' }));
    // Confirm opens after a preview of the changes (LO-94).
    mockAdopt.mockResolvedValueOnce({
      results: [{ name: 'stage-1', status: 'success', dry_run: { effective_addons: [], files_to_write: [], pr_title: 't', secrets_to_create: [] } }],
    });
    fireEvent.click(await screen.findByRole('button', { name: /Preview changes/i }));
    await screen.findByText('Review the changes that will be made.');
    const confirm = await screen.findByRole('button', { name: /Confirm Adoption/i });
    mockGetClusters.mockRejectedValue(new Error('ArgoCD is not answering'));
    fireEvent.click(confirm);
    expect(await screen.findByRole('link', { name: /view pull request/i })).toBeInTheDocument();
    await act(async () => { await new Promise((r) => setTimeout(r, 30)); });
    expect(screen.getByRole('link', { name: /view pull request/i })).toBeInTheDocument();
    expect(screen.queryByText('ArgoCD is not answering')).toBeNull();
  });

  // S35: the page's own test is told from a newer server test by the
  // server's clock only. The browser clock here is years ahead of the server.
  it('a newer server test wins even when the browser clock is far ahead', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(new Date('2031-01-01T00:00:00Z'));
    try {
      const row = (at: string, failing: boolean) =>
        response({ clusters: [{ ...managed, sharko_status: 'Connected', last_test_at: at, test_failing: failing, test_error_code: failing ? 'ERR_NETWORK' : undefined }] });
      mockGetClusters.mockResolvedValue(row('2026-10-23T09:00:00Z', false));
      mockTest.mockResolvedValue({ success: true, stage: 'connectivity', duration_ms: 5, reachable: true });
      renderView();
      await screen.findByText('sharko-managed');
      fireEvent.click(screen.getAllByRole('button', { name: 'Test connection' })[0]);
      await waitFor(() => expect(mockTest).toHaveBeenCalled());
      await act(async () => { await vi.advanceTimersByTimeAsync(10); });
      const pill = () => screen.getAllByTestId('cluster-status-pill')[0];
      expect(pill()).toHaveTextContent('Connected');
      // Reload 1: the server now shows the page's own run (its own time).
      mockGetClusters.mockResolvedValue(row('2026-10-23T10:00:00Z', false));
      fireEvent.click(screen.getByTitle('Refresh'));
      await waitFor(() => expect(mockGetClusters.mock.calls.length).toBeGreaterThanOrEqual(2));
      await act(async () => { await vi.advanceTimersByTimeAsync(10); });
      // Reload 2: a test from somewhere else, later on the server's clock, failed.
      mockGetClusters.mockResolvedValue(row('2026-10-23T10:05:00Z', true));
      fireEvent.click(screen.getByTitle('Refresh'));
      await waitFor(() => expect(pill()).toHaveTextContent('Test failing'));
    } finally {
      vi.useRealTimers();
    }
  });

  it('S35: the first new server time after a page run is that run\'s own time', () => {
    expect(notePageRunServerTime(undefined, 'x')).toBeUndefined();
    expect(notePageRunServerTime({ before: 'a' }, 'a')).toEqual({ before: 'a' });
    expect(notePageRunServerTime({ before: 'a' }, undefined)).toEqual({ before: 'a' });
    expect(notePageRunServerTime({ before: 'a' }, 'b')).toEqual({ before: 'a', own: 'b' });
    expect(notePageRunServerTime({ before: 'a', own: 'b' }, 'c')).toEqual({ before: 'a', own: 'b' });
  });
});
