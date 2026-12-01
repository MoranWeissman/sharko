import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent, within } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import {
  ClusterDetail,
  SYNC_SKIPPED_LABEL,
  LAST_CHECK_SKIPPED_NO_REASON,
  SYNC_FRESH_WINDOW_MS,
  isSyncCheckFresh,
} from '@/views/ClusterDetail';
import { AuthContext } from '@/hooks/useAuth';
import { resyncToastType, syncAddonLabelsConfirmText } from '@/components/ClusterActionHints';

// LO L1. A check recorded as `skipped` compared nothing and wrote nothing —
// for example Sharko could not read the cluster's addon file in Git, so it
// left the labels as they were. The cluster page still showed it as a green
// "Synced" pill and "Last checked … — OK". That is a false screen.
//
// These tests pin what the page shows now, by exact text, and ban the two
// old words for this case.

// The server's own sentence for this case
// (clusterreconciler.AssignmentFileUnreadableTickMessage). The page shows it
// exactly as sent; TestSkippedRecordSentencesExact pins the same words in Go.
const UNREADABLE_FILE_SENTENCE =
  "Sharko couldn't read this cluster's addon assignment file in Git on the last check, so it left the addon labels on your ArgoCD cluster secret as they were.";

const adminAuth = {
  token: 't', username: 'admin', role: 'admin', login: vi.fn(), logout: vi.fn(),
  isAuthenticated: true, isAdmin: true, loading: false, error: null,
};

const mockGetClusterComparison = vi.fn();
const mockResyncClusterLabels = vi.fn();
const mockShowToast = vi.fn();

vi.mock('@/components/ToastNotification', async () => {
  const actual = await vi.importActual<typeof import('@/components/ToastNotification')>('@/components/ToastNotification');
  return { ...actual, showToast: (...a: unknown[]) => mockShowToast(...a) };
});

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
    },
    fetchTrackedPRs: vi.fn().mockResolvedValue({ prs: [] }),
    resyncClusterLabels: (...a: unknown[]) => mockResyncClusterLabels(...a),
  };
});

function comparison(lastReconcile: {
  time: string;
  outcome: 'succeeded' | 'failed' | 'skipped';
  message?: string;
  label_drift?: { added?: string[]; removed?: string[]; changed?: string[] };
}) {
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
    addon_comparisons: [],
    total_healthy: 1,
    total_with_issues: 0,
    total_missing_in_argocd: 0,
    total_untracked_in_argocd: 0,
    total_disabled_in_git: 0,
  };
}

const fiveMinutesAgo = () => new Date(Date.now() - 5 * 60 * 1000).toISOString();

function renderPage() {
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

describe('ClusterDetail — a check that was skipped (LO L1)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('pins the two words the page owns', () => {
    expect(SYNC_SKIPPED_LABEL).toBe('Skipped');
    expect(LAST_CHECK_SKIPPED_NO_REASON).toBe('skipped, nothing was compared');
  });

  it('shows "Skipped" and the reason when Sharko could not read the addon file — never "Synced" or "OK"', async () => {
    mockGetClusterComparison.mockResolvedValue(
      comparison({ time: fiveMinutesAgo(), outcome: 'skipped', message: UNREADABLE_FILE_SENTENCE }),
    );
    renderPage();
    await screen.findByText('prod-eu');

    const pill = screen.getByTestId('addon-choice-pill');
    expect(pill.textContent).toBe('Skipped');
    // Neutral, never the green "good" colour.
    expect(pill.className).not.toMatch(/green/);

    const lastChecked = screen.getByTestId('last-checked-value');
    expect(lastChecked.textContent).toBe(`5m ago — ${UNREADABLE_FILE_SENTENCE}`);

    // The two old words for this case are gone from the page.
    expect(lastChecked.textContent).not.toContain('— OK');
    expect(screen.queryByText(/— OK/)).toBeNull();
    expect(screen.queryByText('Synced')).toBeNull();
  });

  // MF review 2, finding 24. The page only paints a pill green while the
  // check is fresh (SYNC_FRESH_WINDOW_MS). A check older than that is neutral
  // anyway, so the stamp here must be inside the window, or this test would
  // pass for the wrong reason.
  const justNow = () => new Date(Date.now() - 1000).toISOString();

  it('a skipped check that just happened is still not green', async () => {
    const time = justNow();
    expect(SYNC_FRESH_WINDOW_MS).toBeGreaterThan(1000);
    expect(isSyncCheckFresh(time)).toBe(true);
    mockGetClusterComparison.mockResolvedValue(
      comparison({ time, outcome: 'skipped', message: UNREADABLE_FILE_SENTENCE }),
    );
    renderPage();
    await screen.findByText('prod-eu');
    const pill = screen.getByTestId('addon-choice-pill');
    expect(pill.textContent).toBe('Skipped');
    expect(pill.className).not.toMatch(/green/);
  });

  it('a check that worked just now is green, so the test above can see green', async () => {
    mockGetClusterComparison.mockResolvedValue(comparison({ time: justNow(), outcome: 'succeeded' }));
    renderPage();
    await screen.findByText('prod-eu');
    const pill = screen.getByTestId('addon-choice-pill');
    expect(pill.textContent).toBe('Synced');
    expect(pill.className).toMatch(/bg-green-50/);
  });

  it('a skipped check with no reason says so in plain words', async () => {
    mockGetClusterComparison.mockResolvedValue(comparison({ time: fiveMinutesAgo(), outcome: 'skipped' }));
    renderPage();
    await screen.findByText('prod-eu');
    expect(screen.getByTestId('last-checked-value').textContent).toBe('5m ago — skipped, nothing was compared');
    expect(screen.queryByText(/— OK/)).toBeNull();
    expect(screen.queryByText('Synced')).toBeNull();
  });

  it('a check that worked still shows "Synced" and "OK"', async () => {
    mockGetClusterComparison.mockResolvedValue(comparison({ time: fiveMinutesAgo(), outcome: 'succeeded' }));
    renderPage();
    await screen.findByText('prod-eu');
    expect(screen.getByTestId('addon-choice-pill').textContent).toBe('Synced');
    expect(screen.getByTestId('last-checked-value').textContent).toBe('5m ago — OK');
  });
});

describe('Sync addon labels — the toast says what happened (LO L1)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('is green only when the sync worked', () => {
    expect(resyncToastType('succeeded')).toBe('success');
    expect(resyncToastType('skipped')).toBe('info');
    expect(resyncToastType('failed')).toBe('error');
    expect(resyncToastType('')).toBe('error');
  });

  for (const c of [
    { outcome: 'skipped', want: 'info' },
    { outcome: 'failed', want: 'error' },
    { outcome: 'succeeded', want: 'success' },
  ] as const) {
    it(`a ${c.outcome} sync shows the server's message as ${c.want}`, async () => {
      const message = `cluster "prod-eu" sync answer for ${c.outcome}`;
      mockResyncClusterLabels.mockResolvedValue({
        status: 'resynced', cluster: 'prod-eu', outcome: c.outcome, message,
        label_diff: { added: [], removed: [], changed: [], unchanged: [] },
      });
      mockGetClusterComparison.mockResolvedValue(
        comparison({ time: fiveMinutesAgo(), outcome: 'succeeded', label_drift: { added: ['addon-foo'] } }),
      );
      renderPage();
      await waitFor(() => {
        expect(screen.getByRole('button', { name: /^Sync addon labels$/ })).toBeEnabled();
      });
      fireEvent.click(screen.getByRole('button', { name: /^Sync addon labels$/ }));
      await screen.findByText(syncAddonLabelsConfirmText('prod-eu'));
      fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: /^Sync addon labels$/ }));
      await waitFor(() => {
        expect(mockShowToast).toHaveBeenCalledWith(message, c.want);
      });
      if (c.outcome !== 'succeeded') {
        expect(mockShowToast).not.toHaveBeenCalledWith(message, 'success');
      }
    });
  }
});
