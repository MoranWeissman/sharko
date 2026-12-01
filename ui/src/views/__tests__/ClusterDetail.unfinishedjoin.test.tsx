import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import {
  ClusterDetail,
  ADOPT_UNFINISHED_TITLE,
  TAKEOVER_UNFINISHED_TITLE,
  TAKEOVER_UNFINISHED_TEXT,
  TAKEOVER_FINISH_LABEL,
  CONNECTION_NOT_OWNED_TITLE,
  CONNECTION_NOT_OWNED_TEXT,
  CONNECTION_NOT_OWNED_ACTION_LABEL,
} from '@/views/ClusterDetail';
import { AuthContext } from '@/hooks/useAuth';

// LO-110: a take over cut off after its pull request merged leaves the cluster
// in Git while its ArgoCD connection is not Sharko's yet, the same as an adopt.
// Taking it over again finishes it. The page said nothing about it.
//
// LO-99: an adopt or take over cut off in an older version of Sharko left an
// entry that running it again cannot finish (it reads as a name clash). The
// page now says so and gives the way out: remove the cluster from Sharko,
// keep its ArgoCD connection, then adopt it again.

const NAME = 'old';
const COMPARISON_URL = `/api/v1/clusters/${NAME}/comparison`;
const CLUSTER_URL = `/api/v1/clusters/${NAME}`;
const PREFLIGHT_URL = `/api/v1/clusters/${NAME}/takeover/preflight`;
// The server's own sentence for an entry from a take over that did not
// finish (internal/takeover/preflight.go, checkNameCollision).
const JOINED_DETAIL = `Sharko already has "${NAME}" in its list, from an earlier adopt or take over that did not finish.`;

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
  cluster: { name: NAME, labels: {}, connection_status: 'connected', server_url: 'https://old.example.com', ...extra },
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
const calls: Array<{ path: string; method: string; body?: string }> = [];

function installFetch() {
  calls.length = 0;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      const path = url.split('?')[0];
      const method = (init?.method ?? 'GET').toUpperCase();
      calls.push({ path, method, body: typeof init?.body === 'string' ? init.body : undefined });
      if (path === COMPARISON_URL) return comparison();
      if (path === `/api/v1/clusters/${NAME}/test`) {
        return jsonResponse(200, { success: true, reachable: true, server_version: 'v1.31.0' });
      }
      if (path === PREFLIGHT_URL) {
        return jsonResponse(200, {
          cluster: NAME,
          ready: true,
          needs_acknowledgement: false,
          summary: 'Ready to take over.',
          findings: [{
            id: 'name-collision',
            title: 'Whether the name is already taken',
            status: 'ok',
            detail: JOINED_DETAIL,
            what_it_means: 'This is the same cluster, not a different one with the same name.',
            what_to_do: 'Nothing to do. Go ahead and take it over again to finish.',
          }],
        });
      }
      if (path === `/api/v1/clusters/${NAME}/unregister/consequences`) {
        return jsonResponse(200, {
          cluster: NAME,
          summary: 'Nothing worth flagging.',
          confirmation_required: 'Nothing here has happened yet.',
          consequences: [],
        });
      }
      if (path === CLUSTER_URL && method === 'DELETE') {
        return jsonResponse(200, {
          dry_run: { effective_addons: [], files_to_write: [], pr_title: 'Remove cluster old', secrets_to_create: [] },
        });
      }
      if (path === '/api/v1/addons/catalog') return jsonResponse(200, { addons: [] });
      if (path === '/api/v1/prs') return jsonResponse(200, { prs: [] });
      if (path === '/api/v1/connections/') return jsonResponse(200, { connections: [], active_connection: '' });
      return jsonResponse(200, {});
    }),
  );
}

function renderPage(role: 'admin' | 'operator' | 'viewer') {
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

// Info text in the user's words: no file names, labels or field names.
const INTERNALS = /managed-by|managed-clusters|addedBy|credsSource|secretPath|label|Secret|--cleanup/;

describe('ClusterDetail — a take over that did not finish (LO-110)', () => {
  beforeEach(() => {
    localStorage.setItem('sharko-auth-token', 'test-token');
    comparison = () => jsonResponse(200, comparisonBody({ takeover_unfinished: true }));
    installFetch();
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
  });

  it('the words, exactly', () => {
    expect(TAKEOVER_UNFINISHED_TITLE).toBe('Taking ownership of this cluster did not finish');
    expect(TAKEOVER_UNFINISHED_TEXT).toBe(
      "Its pull request merged, but Sharko does not own the cluster's ArgoCD connection yet. " +
        'Finish taking ownership to do that. No new pull request is opened.',
    );
    expect(TAKEOVER_FINISH_LABEL).toBe('Finish taking ownership');
    // UI-4: the page calls this action "Take ownership" everywhere. The old
    // "take over" words are gone.
    for (const words of [TAKEOVER_UNFINISHED_TITLE, TAKEOVER_UNFINISHED_TEXT, TAKEOVER_FINISH_LABEL]) {
      expect(words).not.toMatch(/take over|taken over|takes over|Finish take over/i);
    }
    expect(TAKEOVER_UNFINISHED_TEXT).not.toMatch(INTERNALS);
    // The adopt banner's words are not borrowed for a take over.
    expect(TAKEOVER_UNFINISHED_TEXT).not.toMatch(/adopt/i);
  });

  it('says taking ownership did not finish, and Finish taking ownership opens the checks', async () => {
    const user = userEvent.setup();
    renderPage('admin');
    const banner = await screen.findByTestId('takeover-unfinished-banner');
    expect(banner).toHaveTextContent(TAKEOVER_UNFINISHED_TITLE);
    expect(banner).toHaveTextContent(TAKEOVER_UNFINISHED_TEXT);
    expect(screen.queryByTestId('adopt-unfinished-banner')).not.toBeInTheDocument();
    expect(screen.queryByText(ADOPT_UNFINISHED_TITLE)).not.toBeInTheDocument();

    await user.click(screen.getByTestId('finish-takeover'));
    expect(await screen.findByTestId('takeover-dialog')).toBeInTheDocument();
    await waitFor(() => expect(calls.some((c) => c.path === PREFLIGHT_URL)).toBe(true));
    // The checks see the same cluster, not a name clash.
    expect(await screen.findByTestId('takeover-finding-name-collision')).toHaveTextContent(JOINED_DETAIL);
    // I2-B: a green check that still asks something shows its "What to do".
    expect(screen.getByTestId('takeover-todo-name-collision')).toHaveTextContent(
      'What to do: Nothing to do. Go ahead and take it over again to finish.',
    );
  });

  it('an operator or a viewer sees why, but not the button (take over is admin only)', async () => {
    for (const role of ['operator', 'viewer'] as const) {
      const { unmount } = renderPage(role);
      expect(await screen.findByTestId('takeover-unfinished-banner')).toHaveTextContent(TAKEOVER_UNFINISHED_TEXT);
      expect(screen.queryByTestId('finish-takeover')).not.toBeInTheDocument();
      unmount();
    }
  });

  it('no banner for a cluster whose take over finished', async () => {
    comparison = () => jsonResponse(200, comparisonBody({ taken_over: true, already_managed_by_sharko: true }));
    renderPage('admin');
    await screen.findAllByText(NAME);
    expect(screen.queryByTestId('takeover-unfinished-banner')).not.toBeInTheDocument();
  });
});

describe('ClusterDetail — a connection Sharko does not own, from an older version (LO-99)', () => {
  beforeEach(() => {
    localStorage.setItem('sharko-auth-token', 'test-token');
    comparison = () => jsonResponse(200, comparisonBody({ connection_not_owned: true }));
    installFetch();
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
  });

  it('the words, exactly', () => {
    expect(CONNECTION_NOT_OWNED_TITLE).toBe("Sharko does not own this cluster's ArgoCD connection");
    expect(CONNECTION_NOT_OWNED_TEXT).toBe(
      "This cluster is in Sharko's list, but its ArgoCD connection is not Sharko's. " +
        'This happens when an older version of Sharko was cut off while adopting it or taking ownership of it. ' +
        'To finish it, remove the cluster from Sharko and keep its ArgoCD connection. ' +
        'Once that pull request is merged, adopt it again.',
    );
    expect(CONNECTION_NOT_OWNED_ACTION_LABEL).toBe('Remove from Sharko, keep the connection');
    expect(CONNECTION_NOT_OWNED_TEXT).not.toMatch(INTERNALS);
    // It is not one Sharko can finish by running it again.
    expect(CONNECTION_NOT_OWNED_TEXT).not.toContain('No new pull request is opened');
    // UI-4: "Take ownership" words, not "take over".
    expect(CONNECTION_NOT_OWNED_TEXT).not.toMatch(/take over/i);
  });

  it('the button opens the remove dialog with the connection kept, and the preview asks to keep it', async () => {
    const user = userEvent.setup();
    renderPage('admin');
    const banner = await screen.findByTestId('connection-not-owned-banner');
    expect(banner).toHaveTextContent(CONNECTION_NOT_OWNED_TITLE);
    expect(banner).toHaveTextContent(CONNECTION_NOT_OWNED_TEXT);

    await user.click(screen.getByTestId('remove-keep-connection'));
    expect(await screen.findByText(`Remove cluster "${NAME}"?`)).toBeInTheDocument();
    expect(screen.getByTestId('keep-argo-connection')).toBeChecked();

    // Nothing is removed until the dialog's own confirm.
    expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
    await user.click(screen.getByRole('button', { name: /preview changes/i }));
    await waitFor(() => expect(calls.some((c) => c.path === CLUSTER_URL && c.method === 'DELETE')).toBe(true));
    const del = calls.find((c) => c.path === CLUSTER_URL && c.method === 'DELETE');
    expect(JSON.parse(del?.body ?? '{}')).toEqual({ yes: true, cleanup: 'git', dry_run: true });
  });

  it('an operator or a viewer sees why, but not the button (removing is admin only)', async () => {
    for (const role of ['operator', 'viewer'] as const) {
      const { unmount } = renderPage(role);
      expect(await screen.findByTestId('connection-not-owned-banner')).toHaveTextContent(CONNECTION_NOT_OWNED_TEXT);
      expect(screen.queryByTestId('remove-keep-connection')).not.toBeInTheDocument();
      unmount();
    }
  });

  it('no banner for a cluster Sharko owns', async () => {
    comparison = () => jsonResponse(200, comparisonBody({ already_managed_by_sharko: true }));
    renderPage('admin');
    await screen.findAllByText(NAME);
    expect(screen.queryByTestId('connection-not-owned-banner')).not.toBeInTheDocument();
    expect(screen.queryByText(CONNECTION_NOT_OWNED_TITLE)).not.toBeInTheDocument();
  });
});
