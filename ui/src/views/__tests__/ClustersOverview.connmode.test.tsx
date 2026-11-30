import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { ClustersOverview } from '@/views/ClustersOverview';
import { AuthContext } from '@/hooks/useAuth';
import { CONNECTION_SENTENCES } from '@/generated/connection-sentences';
import { CONN_OWNER_USER_LABEL } from '@/components/ConnectionOwnerBadge';

// V2-cleanup-57.2 — "connection managed by: me" (self-managed ArgoCD
// connections). These tests pin the UI half of the contract:
//
//   1. The Register New Cluster dialog asks "Who manages the ArgoCD
//      connection?" with the two plain-English options, defaulting to
//      Sharko.
//   2. Choosing "I do" sends connection_managed_by: 'user' in the register
//      payload; the default sends NO connection_managed_by key at all
//      (byte-compat with pre-57.2 servers).
//   3. Choosing "I do" makes the credential inputs optional — the Register
//      button is enabled with an empty kubeconfig.
//   4. A cluster whose API record carries connection_managed_by: 'user'
//      renders the read-only "connection: managed by you" caption with the
//      explanatory tooltip; Sharko-managed clusters render no caption.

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

const mockGetClusters = vi.fn();
const mockHealth = vi.fn();
const mockGetAddonCatalog = vi.fn();
const mockRegisterCluster = vi.fn();

vi.mock('@/services/api', async () => {
  const actual = await vi.importActual<typeof import('@/services/api')>('@/services/api');
  return {
    ...actual,
    api: {
      getClusters: (...args: unknown[]) => mockGetClusters(...args),
      getAddonCatalog: (...args: unknown[]) => mockGetAddonCatalog(...args),
      health: (...args: unknown[]) => mockHealth(...args),
      // V2-cleanup-89.6 kill switch — not under test here, keep the default.
      getAllowInlineCredentials: () => Promise.resolve({ allow_inline_credentials: true }),
    },
    registerCluster: (...args: unknown[]) => mockRegisterCluster(...args),
  };
});

const clustersResponse = {
  clusters: [
    {
      name: 'byo-conn',
      labels: { monitoring: 'enabled' },
      server_version: '1.29',
      connection_status: 'connected',
      // Self-managed connection — the field under test.
      connection_managed_by: 'user',
    },
    {
      name: 'sharko-owned',
      labels: { monitoring: 'enabled' },
      server_version: '1.28',
      connection_status: 'connected',
      // No connection_managed_by — Sharko-managed default.
    },
  ],
  health_stats: {
    total_in_git: 2,
    connected: 2,
    failed: 0,
    missing_from_argocd: 0,
    not_in_git: 0,
  },
};

function renderView() {
  return render(
    <AuthContext.Provider value={adminAuth}>
      <MemoryRouter>
        <ClustersOverview />
      </MemoryRouter>
    </AuthContext.Provider>,
  );
}

async function waitForClusters() {
  await waitFor(() => {
    expect(screen.getByText('byo-conn')).toBeInTheDocument();
  });
}

async function openAddDialog() {
  await waitForClusters();
  fireEvent.click(screen.getByRole('button', { name: /add cluster/i }));
  await waitFor(() => {
    expect(screen.getByText('Register New Cluster')).toBeInTheDocument();
  });
}

function ownershipSelect(): HTMLSelectElement {
  return screen.getByDisplayValue('Sharko (default)') as HTMLSelectElement;
}

describe('ClustersOverview — self-managed connections (V2-cleanup-57.2)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockGetClusters.mockResolvedValue(clustersResponse);
    mockGetAddonCatalog.mockResolvedValue({ addons: [] });
    mockHealth.mockResolvedValue({
      status: 'healthy',
      version: 'test',
      cluster_test_available: true,
    });
    mockRegisterCluster.mockResolvedValue({ status: 'success', git: { merged: true } });
  });

  // V2-cleanup-61.2 (D4): the ownership note moved from an always-visible
  // row caption into the composite status pill's accessible popover — one
  // pill per row, details on demand (keyboard + touch friendly).
  it('shows the "connection: managed by you" note ONLY in the self-managed cluster popover', async () => {
    renderView();
    await waitForClusters();

    const pills = screen.getAllByTestId('cluster-status-pill');
    expect(pills).toHaveLength(2);

    // byo-conn renders first (self-managed) — its popover carries the note.
    fireEvent.click(pills[0]);
    await waitFor(() => {
      expect(screen.getByText(new RegExp(CONN_OWNER_USER_LABEL))).toBeInTheDocument();
    });
    // The caption's sentence is the SERVER's, imported from the generated
    // contract — this asserts the render path reaches it, not its wording.
    expect(screen.getByText(new RegExp(CONNECTION_SENTENCES.modeStatementSelfManaged))).toBeInTheDocument();

    // Close and open the Sharko-managed cluster's popover — no note.
    fireEvent.click(pills[0]);
    fireEvent.click(pills[1]);
    await waitFor(() => {
      expect(screen.getAllByText('ArgoCD → cluster').length).toBeGreaterThanOrEqual(1);
    });
    expect(screen.queryByText(new RegExp(CONN_OWNER_USER_LABEL))).not.toBeInTheDocument();
  });

  it('shows "Connection managed by" with Sharko as the default', async () => {
    renderView();
    await openAddDialog();

    expect(screen.getByText('Connection managed by')).toBeInTheDocument();
    const select = ownershipSelect();
    expect(select.value).toBe('sharko');
    // Both options are present, in plain English (V2-cleanup-92.1 F11).
    expect(screen.getByText('Sharko (default)')).toBeInTheDocument();
    // LO-98: the second option answers the question above it, "Connection
    // managed by". The old wording was a verb phrase that did not answer
    // it, and read as if Sharko leaves every connection under it alone.
    expect(screen.getByText('Me, or ArgoCD already has it')).toBeInTheDocument();
    expect(screen.queryByText('Manage a cluster ArgoCD already connects to')).not.toBeInTheDocument();
    // The default hint describes the CHOICE. It deliberately no longer
    // promises what Sharko will do afterwards — see the comment on
    // CONN_OWNERSHIP_HINTS, and the absence pin in
    // ui/src/__tests__/browserAuthoredPromises.test.ts.
    expect(
      screen.getByText(/Hand this cluster's connection to Sharko\. The usual choice\./),
    ).toBeInTheDocument();
  });

  it('explains the self-managed choice when "I do" is selected', async () => {
    renderView();
    await openAddDialog();

    fireEvent.change(ownershipSelect(), { target: { value: 'user' } });

    // V2-cleanup-92.1 (F11): hint reworded to plain English.
    expect(
      screen.getByText(
        'For a cluster you add by hand here, you make the ArgoCD connection yourself and Sharko only puts its addon labels on it. Adopt and Take ownership, for a cluster ArgoCD already has, work differently. Their windows say what they change.',
        { exact: false },
      ),
    ).toBeInTheDocument();
    // The old sentence promised "only labels" for every path, which is false
    // for Adopt (Sharko takes the connection over). It must never come back.
    expect(
      screen.queryByText(/You manage the cluster connection yourself/),
    ).not.toBeInTheDocument();
    expect(screen.queryByText(/Sharko only updates its addon labels/)).not.toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: /Operator Manual: Managing cluster connections yourself/ }),
    ).toBeInTheDocument();
  });

  it('sends connection_managed_by: user when "I do" is chosen — with no kubeconfig required', async () => {
    renderView();
    await openAddDialog();

    fireEvent.change(ownershipSelect(), { target: { value: 'user' } });
    // V2-cleanup-91.2 (F2): in the "I do" + nothing-to-adopt case, the
    // connection-source selector is optional and collapsed. Expand it first.
    fireEvent.click(
      screen.getByText(/Add connection credentials \(optional — used only to test connectivity\)/),
    );
    // Switch to the inline-kubeconfig source and leave it EMPTY — allowed
    // for self-managed connections (credentials optional).
    fireEvent.change(
      screen.getByDisplayValue(/Choose where this cluster's credentials come from/i),
      { target: { value: 'inline-kubeconfig' } },
    );
    fireEvent.change(screen.getByPlaceholderText('e.g. prod-us-east-1'), {
      target: { value: 'my-byo-cluster' },
    });

    const registerBtn = screen.getByRole('button', { name: 'Register' });
    expect(registerBtn).not.toBeDisabled();
    fireEvent.click(registerBtn);

    await waitFor(() => {
      expect(mockRegisterCluster).toHaveBeenCalledTimes(1);
    });
    const payload = mockRegisterCluster.mock.calls[0][0];
    expect(payload.name).toBe('my-byo-cluster');
    expect(payload.connection_managed_by).toBe('user');
  });

  it('omits connection_managed_by entirely for the Sharko default', async () => {
    renderView();
    await openAddDialog();

    // Default ownership (sharko) + an EXPLICIT EKS source (V2-cleanup-60.4:
    // there is no silent creds-source default anymore): register.
    fireEvent.change(
      screen.getByDisplayValue(/Choose where this cluster's credentials come from/i),
      { target: { value: 'eks-token' } },
    );
    fireEvent.change(screen.getByPlaceholderText('e.g. prod-us-east-1'), {
      target: { value: 'normal-cluster' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Register' }));

    await waitFor(() => {
      expect(mockRegisterCluster).toHaveBeenCalledTimes(1);
    });
    const payload = mockRegisterCluster.mock.calls[0][0];
    expect('connection_managed_by' in payload).toBe(false);
  });

  // V2-cleanup-88.3/88.5 superseded this: connection credentials are now
  // optional for EVERY connection-ownership mode, not just self-managed
  // ("I do"). The backend accepts an empty kubeconfig for every creds_source
  // (skip_credentials step) — the two-layer dialog's Layer 2 must allow
  // registering with connection-only info, Sharko-managed included.
  it('allows Sharko-managed inline registration with an empty kubeconfig (connection credentials are optional)', async () => {
    renderView();
    await openAddDialog();

    fireEvent.change(
      screen.getByDisplayValue(/Choose where this cluster's credentials come from/i),
      { target: { value: 'inline-kubeconfig' } },
    );
    fireEvent.change(screen.getByPlaceholderText('e.g. prod-us-east-1'), {
      target: { value: 'needs-kubeconfig' },
    });

    // Ownership is sharko (default) and the kubeconfig is empty — no
    // longer blocked (V2-cleanup-88.5, contract 3: connection-only info is
    // enough to register).
    const registerBtn = screen.getByRole('button', { name: 'Register' });
    expect(registerBtn).not.toBeDisabled();
  });

  it('F1: clears discovered pick when ownership is toggled away from user', async () => {
    // Mock GET /clusters with one discovered (managed=false) cluster
    mockGetClusters.mockResolvedValue({
      clusters: [
        {
          name: 'discovered-aks',
          labels: {},
          server_url: 'https://discovered-aks.hcp.eastus.azmk8s.io:443',
          managed: false,
        },
        // Two to pick from, so nothing is picked for the user (finding 25).
        {
          name: 'discovered-eks',
          labels: {},
          server_url: 'https://discovered-eks.example.com:443',
          managed: false,
        },
      ],
    });
    mockHealth.mockResolvedValue({
      status: 'healthy',
      argocd: { healthy: true, url: 'https://argocd.example.com' },
    });
    mockGetAddonCatalog.mockResolvedValue({ addons: [] });

    render(
      <MemoryRouter>
        <AuthContext.Provider value={adminAuth}>
          <ClustersOverview />
        </AuthContext.Provider>
      </MemoryRouter>,
    );

    await waitFor(() => expect(mockGetClusters).toHaveBeenCalled());

    // Open Add Cluster dialog
    const addButton = screen.getByRole('button', { name: /add cluster/i });
    fireEvent.click(addButton);

    // Wait for dialog
    await waitFor(() => {
      expect(screen.getByText('Add Cluster')).toBeInTheDocument();
    });

    // Switch ownership to "user"
    const ownershipSelect = screen.getByDisplayValue('Sharko (default)');
    fireEvent.change(ownershipSelect, { target: { value: 'user' } });

    // Pick the discovered cluster
    const discoveredRow = screen.getByText('discovered-aks');
    fireEvent.click(discoveredRow);

    // The Connection source and Cluster Name fields should be hidden (adopting mode)
    expect(screen.queryByText(/connection source/i)).not.toBeInTheDocument();
    expect(screen.queryByPlaceholderText(/e.g. prod-us-east-1/i)).not.toBeInTheDocument();

    // Toggle ownership to "sharko"
    fireEvent.change(ownershipSelect, { target: { value: 'sharko' } });

    // Toggle back to "user"
    fireEvent.change(ownershipSelect, { target: { value: 'user' } });

    // F1 pin: the Connection source and Cluster Name fields are NOW VISIBLE
    // (the pick was cleared on ownership toggle)
    // In user mode the connection source is tucked away (finding 23), so open it.
    fireEvent.click(
      await screen.findByText(/Add connection credentials \(optional/),
    );
    await waitFor(() => {
      expect(screen.getByText(/connection source/i)).toBeInTheDocument();
    });
    expect(screen.getByPlaceholderText(/e.g. prod-us-east-1/i)).toBeInTheDocument();
  });
});
