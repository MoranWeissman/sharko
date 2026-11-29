import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { ClustersOverview } from '@/views/ClustersOverview';
import { AuthProvider } from '@/hooks/useAuth';

// creds-reframe-2 — the Register New Cluster dialog now asks "How should
// Sharko get this cluster's credentials?" first (creds_source), and that
// choice drives which inputs appear. These tests exercise:
//
//   1. The creds-source <select> offers the 3 plain-English options.
//   2. Form re-shaping: choosing "Paste a kubeconfig" SHOWS the kubeconfig
//      textarea with the bearer-token helper text and HIDES the AWS fields.
//   3. Form re-shaping: choosing "Use a stored kubeconfig" SHOWS a
//      first-class "Secret name" input.
//   4. Submit payload (inline): sends creds_source='inline-kubeconfig' +
//      provider='kubeconfig' + kubeconfig, and NO AWS-only fields.
//   5. Submit payload (stored): sends creds_source='secret-kubeconfig' +
//      secret_path, and NO kubeconfig blob.

const mockGetClusters = vi.fn();
const mockGetAddonCatalog = vi.fn();
const mockRegisterCluster = vi.fn();
const mockGetAllowInlineCredentials = vi.fn();

vi.mock('@/services/api', () => ({
  api: {
    getClusters: (...args: unknown[]) => mockGetClusters(...args),
    getAddonCatalog: (...args: unknown[]) => mockGetAddonCatalog(...args),
    // BUG-041: ClustersOverview reads cluster_test_available on mount.
    health: () => Promise.resolve({ status: 'healthy', cluster_test_available: true }),
    // V2-cleanup-89.6 — admin kill switch for inline credential paste.
    getAllowInlineCredentials: (...args: unknown[]) => mockGetAllowInlineCredentials(...args),
  },
  registerCluster: (...args: unknown[]) => mockRegisterCluster(...args),
  // V3-CC1: auto-test after register needs these mocked
  testClusterConnection: vi.fn(() => Promise.resolve({ reachable: true, success: true })),
  unadoptCluster: vi.fn(),
  deleteOrphanCluster: vi.fn(),
  isTestClusterUnavailable: vi.fn(() => false),
  getSystemCapabilities: vi.fn(() => Promise.resolve({ aws: { detected: false, method: 'none' }, hub_platform: 'unknown' })),
}));

const baseClusters = {
  clusters: [],
  health_stats: { total_in_git: 0, connected: 0, failed: 0, missing_from_argocd: 0, not_in_git: 0 },
};

function renderView() {
  // The Add Cluster button is admin-gated via RoleGuard. Seed localStorage
  // (the auth session lives there — see ui/src/lib/authStorage.ts) with an
  // admin token+role before mounting AuthProvider so the button renders and
  // the dialog can be opened.
  localStorage.setItem('sharko-auth-token', 'test-token');
  localStorage.setItem('sharko-auth-user', 'tester');
  localStorage.setItem('sharko-auth-role', 'admin');
  return render(
    <MemoryRouter>
      <AuthProvider>
        <ClustersOverview />
      </AuthProvider>
    </MemoryRouter>,
  );
}

async function openAddDialog() {
  // Wait for the page to render, then click "Add Cluster" in the header.
  await waitFor(() => {
    expect(screen.getByText('Clusters')).toBeInTheDocument();
  });
  const addButton = screen.getByRole('button', { name: /add cluster/i });
  fireEvent.click(addButton);
  await waitFor(() => {
    expect(screen.getByText('Register New Cluster')).toBeInTheDocument();
  });
}

// The creds-source <select> is identified by its current display value. The
// dialog opens with NO choice made (V2-cleanup-60.4 un-trap) — the select
// shows a non-selectable placeholder until the user picks explicitly.
function credsSourceSelect(): HTMLSelectElement {
  return screen.getByDisplayValue(/Choose where this cluster's credentials come from/i) as HTMLSelectElement;
}

describe('ClustersOverview — creds-reframe-2 credential source', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    sessionStorage.clear();
    localStorage.clear();
    mockGetClusters.mockResolvedValue(baseClusters);
    mockGetAddonCatalog.mockResolvedValue({ addons: [] });
    // Default: inline credential paste is allowed (today's behavior) unless
    // a test overrides this to exercise the V2-cleanup-89.6 kill switch.
    mockGetAllowInlineCredentials.mockResolvedValue({ allow_inline_credentials: true });
    // The AuthProvider verifies its token by hitting /api/v1/health on mount.
    // Stub fetch globally so the verification is a no-op success.
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ ok: true } as Response)));
  });

  it('offers the three plain-English credential-source options behind a required placeholder', async () => {
    renderView();
    await openAddDialog();

    const select = credsSourceSelect();
    const values = Array.from(select.options).map((o) => o.value);
    expect(values).toEqual([
      '',
      'inline-kubeconfig',
      'secret-kubeconfig',
      'eks-token',
    ]);
    // V2-cleanup-60.4: NO silent default — the dialog opens on the
    // placeholder and the placeholder itself is not selectable.
    expect(select.value).toBe('');
    expect(select.options[0].disabled).toBe(true);
  });

  it('blocks Register and Preview until a credential source is explicitly chosen', async () => {
    renderView();
    await openAddDialog();

    // Name alone is not enough — the creds-source choice is required.
    fireEvent.change(screen.getByPlaceholderText(/prod-us-east-1/i), {
      target: { value: 'trap-check' },
    });

    const registerButtons = screen.getAllByRole('button', { name: /^register/i });
    expect(registerButtons.every((b) => b.hasAttribute('disabled'))).toBe(true);
    const previewButton = screen.getByRole('button', { name: /preview/i });
    expect(previewButton).toHaveAttribute('disabled');

    // Picking the EKS token path explicitly unblocks (it has no extra
    // required fields).
    fireEvent.change(credsSourceSelect(), { target: { value: 'eks-token' } });
    const registerAfter = screen.getAllByRole('button', { name: /^register/i });
    expect(registerAfter.some((b) => !b.hasAttribute('disabled'))).toBe(true);
  });

  it('choosing "Paste a kubeconfig" shows the textarea + helper text and hides AWS fields', async () => {
    renderView();
    await openAddDialog();

    // Choose the EKS token path: the AWS-shaped fields appear (shown right under the choice).
    const select = credsSourceSelect();
    fireEvent.change(select, { target: { value: 'eks-token' } });
    expect(screen.getByPlaceholderText(/arn:aws:iam/i)).toBeInTheDocument();
    expect(screen.getByPlaceholderText(/^e\.g\. k8s-my-cluster$/i)).toBeInTheDocument();
    // The EKS source names the field "Secret name" too, not "Secret Path".
    expect(screen.getByText(/Secret name/)).toBeInTheDocument();
    expect(screen.queryByText(/Secret Path/)).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /advanced settings/i })).not.toBeInTheDocument();

    fireEvent.change(select, { target: { value: 'inline-kubeconfig' } });

    // AWS fields gone.
    expect(screen.queryByPlaceholderText(/arn:aws:iam/i)).not.toBeInTheDocument();
    expect(screen.queryByPlaceholderText(/^e\.g\. k8s-my-cluster$/i)).not.toBeInTheDocument();

    // Kubeconfig textarea + sign-in helper text present (shown right under the choice).
    const textarea = screen.getByPlaceholderText(/apiVersion: v1/i) as HTMLTextAreaElement;
    expect(textarea).toBeInTheDocument();
    expect(textarea.tagName).toBe('TEXTAREA');
    expect(screen.getByText(/a bearer token or an inline client certificate both work/i)).toBeInTheDocument();
    // The old wording said only a bearer token works, which stopped being true.
    expect(screen.queryByText(/only bearer-token auth/i)).not.toBeInTheDocument();
    expect(screen.getByText(/kubectl create token/i)).toBeInTheDocument();
  });

  it('choosing "Use a stored kubeconfig" shows a first-class Secret name input', async () => {
    renderView();
    await openAddDialog();

    fireEvent.change(credsSourceSelect(), { target: { value: 'secret-kubeconfig' } });

    expect(screen.getByText(/Secret name/i)).toBeInTheDocument();
    // Nothing is hidden behind "Advanced settings" and the old names are gone.
    expect(screen.queryByRole('button', { name: /advanced settings/i })).not.toBeInTheDocument();
    expect(screen.queryByText(/Secret name \/ path/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Secret Path/)).not.toBeInTheDocument();
    expect(
      screen.getByPlaceholderText(/k8s-my-cluster or secret\/data\/clusters/i),
    ).toBeInTheDocument();
    expect(screen.getByText(/holds this cluster's kubeconfig/i)).toBeInTheDocument();
    // No inline kubeconfig textarea on this path.
    expect(screen.queryByPlaceholderText(/apiVersion: v1/i)).not.toBeInTheDocument();
  });

  it('submits an inline-kubeconfig payload (no region/secret_path/role_arn)', async () => {
    mockRegisterCluster.mockResolvedValue({ status: 'success', git: { merged: true } });
    renderView();
    await openAddDialog();

    fireEvent.change(credsSourceSelect(), { target: { value: 'inline-kubeconfig' } });

    fireEvent.change(screen.getByPlaceholderText(/prod-us-east-1/i), {
      target: { value: 'kind-test' },
    });
    fireEvent.change(screen.getByPlaceholderText(/apiVersion: v1/i), {
      target: { value: 'apiVersion: v1\nkind: Config\nusers:\n- name: u\n  user:\n    token: abc' },
    });

    const submitButtons = screen.getAllByRole('button', { name: /^register/i });
    const submit = submitButtons.find((b) => !b.hasAttribute('disabled'));
    expect(submit).toBeTruthy();
    fireEvent.click(submit!);

    await waitFor(() => {
      expect(mockRegisterCluster).toHaveBeenCalledTimes(1);
    });

    const payload = mockRegisterCluster.mock.calls[0][0];
    expect(payload.creds_source).toBe('inline-kubeconfig');
    expect(payload.provider).toBe('kubeconfig');
    expect(payload.name).toBe('kind-test');
    expect(payload.kubeconfig).toContain('apiVersion: v1');
    // Cross-field exclusion — must NOT smuggle AWS-shaped fields into an
    // inline-kubeconfig request (the server would 400 if it did).
    expect(payload.region).toBeUndefined();
    expect(payload.secret_path).toBeUndefined();
    expect(payload.role_arn).toBeUndefined();
  });

  it('submits a secret-kubeconfig payload (secret_path, no kubeconfig blob)', async () => {
    mockRegisterCluster.mockResolvedValue({ status: 'success', git: { merged: true } });
    renderView();
    await openAddDialog();

    fireEvent.change(credsSourceSelect(), { target: { value: 'secret-kubeconfig' } });

    fireEvent.change(screen.getByPlaceholderText(/prod-us-east-1/i), {
      target: { value: 'stored-cluster' },
    });
    // LO-111: the placeholder is a plain name; the Vault-style path is banned.
    expect(screen.queryByPlaceholderText(/secret\/data\/clusters/i)).toBeNull();
    fireEvent.change(screen.getByPlaceholderText('e.g. k8s-my-cluster'), {
      target: { value: 'secret/data/clusters/stored-cluster' },
    });

    const submitButtons = screen.getAllByRole('button', { name: /^register/i });
    const submit = submitButtons.find((b) => !b.hasAttribute('disabled'));
    expect(submit).toBeTruthy();
    fireEvent.click(submit!);

    await waitFor(() => {
      expect(mockRegisterCluster).toHaveBeenCalledTimes(1);
    });

    const payload = mockRegisterCluster.mock.calls[0][0];
    expect(payload.creds_source).toBe('secret-kubeconfig');
    expect(payload.name).toBe('stored-cluster');
    expect(payload.secret_path).toBe('secret/data/clusters/stored-cluster');
    // The stored path carries no inline kubeconfig blob.
    expect(payload.kubeconfig).toBeUndefined();
  });

  // V2-cleanup-88.3/88.5 superseded this: connection credentials are
  // optional at registration for every creds_source (the backend falls
  // back to the cluster name as the lookup key, and treats a failed
  // backend lookup as a normal connection-only registration — see
  // internal/orchestrator/cluster.go's skip_credentials step). The dialog
  // must allow registering with just a name and no secret path.
  it('allows registering with an empty stored-kubeconfig secret path (connection credentials are optional)', async () => {
    mockRegisterCluster.mockResolvedValue({ status: 'success', git: { merged: true } });
    renderView();
    await openAddDialog();

    fireEvent.change(credsSourceSelect(), { target: { value: 'secret-kubeconfig' } });
    fireEvent.change(screen.getByPlaceholderText(/prod-us-east-1/i), {
      target: { value: 'stored-cluster' },
    });

    // With name but no secret path, Register is enabled.
    const submitButtons = screen.getAllByRole('button', { name: /^register/i });
    const submit = submitButtons.find((b) => !b.hasAttribute('disabled'));
    expect(submit).toBeTruthy();
    fireEvent.click(submit!);

    await waitFor(() => {
      expect(mockRegisterCluster).toHaveBeenCalledTimes(1);
    });
    const payload = mockRegisterCluster.mock.calls[0][0];
    expect(payload.creds_source).toBe('secret-kubeconfig');
    expect(payload.name).toBe('stored-cluster');
    expect(payload.secret_path).toBeUndefined();
  });

  // V2-cleanup-89.6 — admin kill switch for inline credential paste. When
  // allow_inline_credentials is false server-side, the option must not be
  // offered at all (the server would 403 it anyway).
  describe('allow_inline_credentials kill switch', () => {
    it('shows "Paste a kubeconfig" when the setting is allowed (default)', async () => {
      mockGetAllowInlineCredentials.mockResolvedValue({ allow_inline_credentials: true });
      renderView();
      await openAddDialog();

      await waitFor(() => {
        const select = credsSourceSelect();
        const values = Array.from(select.options).map((o) => o.value);
        expect(values).toContain('inline-kubeconfig');
      });
    });

    it('hides "Paste a kubeconfig" when an admin has turned the setting off', async () => {
      mockGetAllowInlineCredentials.mockResolvedValue({ allow_inline_credentials: false });
      renderView();
      await openAddDialog();

      await waitFor(() => {
        const select = credsSourceSelect();
        const values = Array.from(select.options).map((o) => o.value);
        expect(values).not.toContain('inline-kubeconfig');
        // The other two options are unaffected.
        expect(values).toEqual(['', 'secret-kubeconfig', 'eks-token']);
      });
    });

    // V2-cleanup-90.4 — the setting used to be fetched once on mount, so an
    // admin flipping it mid-session was invisible until a full page reload.
    // It must now refetch on every dialog OPEN, reflecting the current
    // server value the very next time the dialog is opened.
    it('refetches the setting on every dialog open, reflecting a mid-session admin flip', async () => {
      mockGetAllowInlineCredentials.mockResolvedValue({ allow_inline_credentials: true });
      renderView();
      await openAddDialog();

      await waitFor(() => {
        const values = Array.from(credsSourceSelect().options).map((o) => o.value);
        expect(values).toContain('inline-kubeconfig');
      });

      // Close the dialog, flip the switch server-side, then reopen.
      fireEvent.click(screen.getByRole('button', { name: /cancel/i }));
      await waitFor(() => {
        expect(screen.queryByText('Register New Cluster')).not.toBeInTheDocument();
      });

      mockGetAllowInlineCredentials.mockResolvedValue({ allow_inline_credentials: false });
      await openAddDialog();

      await waitFor(() => {
        const values = Array.from(credsSourceSelect().options).map((o) => o.value);
        expect(values).not.toContain('inline-kubeconfig');
      });
      expect(mockGetAllowInlineCredentials.mock.calls.length).toBeGreaterThanOrEqual(2);
    });
  });
});
