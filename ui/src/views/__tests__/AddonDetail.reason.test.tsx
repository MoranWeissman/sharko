import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { AddonDetail } from '@/views/AddonDetail'
import { AuthContext } from '@/hooks/useAuth'

/*
 * LO-15: an add-on whose files have broken YAML sits at Unknown or Error. The
 * server sends Sharko's own sentence in `reason`; the Clusters tab must show it
 * under the health badge, and show nothing for a healthy app.
 */

const connectionsMock = vi.hoisted(() => vi.fn())
const REASON = vi.hoisted(() =>
  "ArgoCD could not build this add-on from the files in your Git repo. The usual causes are a values file with broken YAML, a chart version that does not exist, or a chart repository ArgoCD cannot reach. Check the add-on's files in your Git repo.",
)

vi.mock('@/services/api', () => ({
  getAddonPRs: vi.fn().mockResolvedValue({ prs: [] }),
  upgradeAddon: vi.fn(),
  removeAddon: vi.fn(),
  configureAddon: vi.fn(),
  api: {
    getConnections: (...a: unknown[]) => connectionsMock(...a),
    listCuratedCatalog: vi.fn().mockResolvedValue({ addons: [], total: 0 }),
    getAddonValues: vi.fn().mockRejectedValue(new Error('not found')),
    getMe: vi.fn().mockResolvedValue({ username: 'tester', role: 'admin', has_github_token: true }),
    getAddonValuesSchema: vi.fn().mockResolvedValue({ addon_name: 'reloader', current_values: '', schema: null, read_only: true, values_file: 'values/global/reloader.yaml', file_exists: true }),
    getAddonValuesRecentPRs: vi.fn().mockResolvedValue({ prs: [] }),
    getAIConfig: vi.fn().mockResolvedValue({ current_provider: 'none', available_providers: [], annotate_on_seed: false }),
    getUpgradeRecommendations: vi.fn().mockResolvedValue({ current_version: '2.2.21' }),
    getUpgradeVersions: vi.fn().mockResolvedValue({ versions: [] }),
    getAddonDetail: vi.fn().mockResolvedValue({
      addon: {
        addon_name: 'reloader',
        chart: 'reloader',
        repo_url: 'https://stakater.github.io/stakater-charts',
        namespace: 'reloader',
        version: '2.2.21',
        selfHeal: true,
        syncOptions: [],
        extraHelmValues: {},
        total_clusters: 2,
        enabled_clusters: 2,
        healthy_applications: 1,
        degraded_applications: 1,
        missing_applications: 0,
        applications: [
          { cluster_name: 'broken-one', enabled: true, status: 'unhealthy', health_status: 'Error', sync_status: 'Unknown', application_name: 'reloader-broken-one', reason: REASON },
          { cluster_name: 'fine-one', enabled: true, status: 'healthy', health_status: 'Healthy', sync_status: 'Synced', application_name: 'reloader-fine-one' },
        ],
      },
    }),
  },
}))

const adminCtx = {
  token: 't', username: 'tester', role: 'admin', login: vi.fn(), logout: vi.fn(),
  isAuthenticated: true, isAdmin: true, loading: false, error: null,
}

function renderClusters() {
  return render(
    <AuthContext.Provider value={adminCtx}>
      <MemoryRouter initialEntries={['/addons/reloader?section=clusters']}>
        <Routes>
          <Route path="/addons/:name" element={<AddonDetail />} />
        </Routes>
      </MemoryRouter>
    </AuthContext.Provider>,
  )
}

const inClusterConn = {
  name: 'main',
  is_active: true,
  argocd_server_url: 'http://argocd-server.argocd.svc.cluster.local',
}

describe('AddonDetail — why an app is in Error (LO-15)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    connectionsMock.mockResolvedValue({ connections: [inClusterConn], active_connection: 'main' })
  })

  it('shows the reason once, for the broken app only', async () => {
    renderClusters()
    await waitFor(() => expect(screen.getAllByTestId('addon-app-reason')).toHaveLength(1))
    expect(screen.getByTestId('addon-app-reason').textContent).toBe(REASON)
  })
})

describe('AddonDetail — View in ArgoCD uses the public address (LO-125)', () => {
  beforeEach(() => vi.clearAllMocks())

  it('builds the link from the public address, never the in-cluster one', async () => {
    connectionsMock.mockResolvedValue({
      connections: [inClusterConn],
      active_connection: 'main',
      argocd_public_url: 'https://argocd.example.com/',
    })
    const { container } = renderClusters()
    await waitFor(() => expect(container.querySelector('a[href="https://argocd.example.com/applications/reloader-broken-one"]')).not.toBeNull())
    expect(container.innerHTML).not.toContain('svc.cluster.local')
  })

  it('shows no link at all when no public address is set', async () => {
    connectionsMock.mockResolvedValue({ connections: [inClusterConn], active_connection: 'main' })
    const { container } = renderClusters()
    await waitFor(() => expect(screen.getAllByTestId('addon-app-reason')).toHaveLength(1))
    expect(container.querySelector('a[href*="/applications/"]')).toBeNull()
    expect(container.innerHTML).not.toContain('svc.cluster.local')
  })
})
