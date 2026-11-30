import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, waitFor, act } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import {
  ClusterDetail,
  ADOPT_UNFINISHED_TITLE,
  ADOPT_UNFINISHED_TEXT,
  ADOPT_FINISH_LABEL,
} from '@/views/ClusterDetail';
import { AuthContext } from '@/hooks/useAuth';

// LO-110: an adopt cut off after its pull request merged leaves the cluster in
// Git while its ArgoCD connection is not Sharko's yet. Adopting again finishes
// it, with no new pull request. The cluster page said nothing about it and had
// no button for a cluster already in Git. Now it says so and offers "Finish
// adopt". These tests stub `fetch` and answer the real URLs the page calls.

const NAME = 'half';
const COMPARISON_URL = `/api/v1/clusters/${NAME}/comparison`;
const ADOPT_URL = '/api/v1/clusters/adopt';

// The server's own sentences (internal/orchestrator/adopt_v4.go).
const FINISHES_MESSAGE =
  'Sharko already has half in its list, from an earlier adopt that did not finish. ' +
  'Adopting it again makes Sharko start managing its ArgoCD connection. No pull request is opened.';
const FINISHED_MESSAGE =
  'Sharko already had half in its list, from an earlier adopt that did not finish. ' +
  'It now manages the ArgoCD connection and has marked the cluster adopted. No pull request was needed.';

function auth(role: 'admin' | 'operator' | 'viewer') {
  return {
    token: 'test-token',
    username: role,
    role,
    login: vi.fn(),
    logout: vi.fn(),
    isAuthenticated: true,
    isAdmin: role === 'admin',
    loading: false,
    error: null,
  };
}

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const comparisonBody = (extra: Record<string, unknown> = {}) => ({
  cluster: { name: NAME, labels: {}, connection_status: 'connected', server_url: 'https://half.example.com', ...extra },
  git_total_addons: 0,
  git_enabled_addons: 0,
  git_disabled_addons: 0,
  argocd_total_applications: 0,
  argocd_healthy_applications: 0,
  argocd_synced_applications: 0,
  argocd_degraded_applications: 0,
  argocd_out_of_sync_applications: 0,
  addon_comparisons: [],
  total_healthy: 0,
  total_with_issues: 0,
  total_missing_in_argocd: 0,
  total_untracked_in_argocd: 0,
  total_disabled_in_git: 0,
});

let comparison: () => Response;
const calls: Array<{ path: string; body?: string }> = [];

function installFetch() {
  calls.length = 0;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      const path = url.split('?')[0];
      calls.push({ path, body: typeof init?.body === 'string' ? init.body : undefined });
      if (path === COMPARISON_URL) return comparison();
      if (path === `/api/v1/clusters/${NAME}/test`) {
        return jsonResponse(200, { success: true, reachable: true, server_version: 'v1.31.0' });
      }
      if (path === ADOPT_URL) {
        const req = JSON.parse(typeof init?.body === 'string' ? init.body : '{}') as { dry_run?: boolean };
        if (req.dry_run) {
          return jsonResponse(200, {
            results: [{
              name: NAME,
              status: 'success',
              message: FINISHES_MESSAGE,
              dry_run: { effective_addons: [], files_to_write: [], pr_title: '', secrets_to_create: [] },
            }],
          });
        }
        return jsonResponse(200, { results: [{ name: NAME, status: 'success', merged: true, message: FINISHED_MESSAGE }] });
      }
      if (path === '/api/v1/addons/catalog') return jsonResponse(200, { addons: [] });
      if (path === '/api/v1/prs') return jsonResponse(200, { prs: [] });
      if (path === '/api/v1/connections/') return jsonResponse(200, { connections: [], active_connection: '' });
      return jsonResponse(200, {});
    }),
  );
}

function renderPage(role: 'admin' | 'operator' | 'viewer' = 'operator') {
  return render(
    <AuthContext.Provider value={auth(role)}>
      <MemoryRouter initialEntries={[`/clusters/${NAME}`]}>
        <Routes>
          <Route path="/clusters/:name" element={<ClusterDetail />} />
        </Routes>
      </MemoryRouter>
    </AuthContext.Provider>,
  );
}

const comparisonCalls = () => calls.filter((c) => c.path === COMPARISON_URL).length;
const adoptCalls = () => calls.filter((c) => c.path === ADOPT_URL);

describe('ClusterDetail — an adopt that did not finish (LO-110)', () => {
  beforeEach(() => {
    localStorage.setItem('sharko-auth-token', 'test-token');
    comparison = () => jsonResponse(200, comparisonBody({ adopt_unfinished: true }));
    installFetch();
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    localStorage.clear();
  });

  it('the words, exactly', () => {
    expect(ADOPT_UNFINISHED_TITLE).toBe('The adopt of this cluster did not finish');
    expect(ADOPT_UNFINISHED_TEXT).toBe(
      "Its pull request merged, but Sharko has not started managing the cluster's ArgoCD connection yet. " +
        'Finishing the adopt does that. No new pull request is opened.',
    );
    expect(ADOPT_FINISH_LABEL).toBe('Finish adopt');
    // UI-7: an adopt does not take anything over. The old words are gone.
    for (const words of [ADOPT_UNFINISHED_TITLE, ADOPT_UNFINISHED_TEXT, ADOPT_FINISH_LABEL]) {
      expect(words).not.toMatch(/take over|taken over|takes over|taking over/i);
    }
    // Info text in the user's words: no file names, labels or field names.
    expect(ADOPT_UNFINISHED_TEXT).not.toMatch(/managed-by|managed-clusters|addedBy|label|Secret/);
  });

  it('says the adopt did not finish and offers Finish adopt', async () => {
    renderPage();
    const banner = await screen.findByTestId('adopt-unfinished-banner');
    expect(banner).toHaveTextContent(ADOPT_UNFINISHED_TITLE);
    expect(banner).toHaveTextContent(ADOPT_UNFINISHED_TEXT);
    expect(screen.getByTestId('finish-adopt')).toHaveTextContent(ADOPT_FINISH_LABEL);
  });

  it('a viewer sees why, but not the button', async () => {
    renderPage('viewer');
    expect(await screen.findByTestId('adopt-unfinished-banner')).toHaveTextContent(ADOPT_UNFINISHED_TEXT);
    expect(screen.queryByTestId('finish-adopt')).not.toBeInTheDocument();
  });

  it('no banner for a cluster whose adopt finished', async () => {
    comparison = () => jsonResponse(200, comparisonBody({ adopted: true }));
    renderPage();
    await screen.findAllByText(NAME);
    expect(screen.queryByTestId('adopt-unfinished-banner')).not.toBeInTheDocument();
    expect(screen.queryByText(ADOPT_UNFINISHED_TITLE)).not.toBeInTheDocument();
  });

  it('Finish adopt runs adopt again: the preview says no pull request is opened, then the page reloads', async () => {
    const user = userEvent.setup();
    renderPage();
    await user.click(await screen.findByTestId('finish-adopt'));
    expect(await screen.findByText('Adopt Clusters')).toBeInTheDocument();
    expect(await screen.findByText('https://half.example.com')).toBeInTheDocument();

    await user.click(await screen.findByRole('button', { name: /preview changes/i }));
    // The preview shows the server's sentence, not an empty "PR Title:" line.
    expect(await screen.findByTestId('adopt-preview-note')).toHaveTextContent(FINISHES_MESSAGE);
    expect(screen.queryByText('PR Title:')).not.toBeInTheDocument();
    expect(adoptCalls()).toHaveLength(1);
    expect(JSON.parse(adoptCalls()[0].body ?? '{}')).toEqual({ clusters: [NAME], dry_run: true });

    await user.click(screen.getByRole('button', { name: /confirm adoption/i }));
    expect(await screen.findByText('Adoption complete.')).toBeInTheDocument();
    expect(screen.getByText(FINISHED_MESSAGE)).toBeInTheDocument();
    expect(adoptCalls()).toHaveLength(2);
    expect(JSON.parse(adoptCalls()[1].body ?? '{}').clusters).toEqual([NAME]);

    // The server now has the connection: closing the dialog reloads the page
    // and the banner goes.
    comparison = () => jsonResponse(200, comparisonBody({ adopted: true }));
    const before = comparisonCalls();
    const closeButtons = screen.getAllByRole('button', { name: /^close$/i });
    await user.click(closeButtons[closeButtons.length - 1]);
    await waitFor(() => expect(comparisonCalls()).toBeGreaterThan(before));
    await waitFor(() => expect(screen.queryByTestId('adopt-unfinished-banner')).not.toBeInTheDocument());
  });

  it('no background reload while the Finish adopt dialog is open', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    renderPage();
    await user.click(await screen.findByTestId('finish-adopt'));
    expect(await screen.findByText('Adopt Clusters')).toBeInTheDocument();
    const before = comparisonCalls();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(65_000);
    });
    expect(comparisonCalls()).toBe(before);
    expect(screen.getByText('Adopt Clusters')).toBeInTheDocument();
  });
});
