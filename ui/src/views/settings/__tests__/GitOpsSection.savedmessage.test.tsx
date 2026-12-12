import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { ReactNode } from 'react'
import { ConnectionProvider, useConnections } from '@/hooks/useConnections'
import { GitOpsSection } from '@/views/settings/GitOpsSection'

/*
 * Bug the live install test found: in Settings > GitOps, "Save GitOps
 * Settings" saved fine but the green "Saved" never showed. Saving calls
 * refreshConnections(); that used to set the shared `loading` flag; App.tsx
 * swaps the whole app for a spinner while `loading` is true, so the section
 * was unmounted and its "Saved" state was lost.
 *
 * These tests use the REAL ConnectionProvider and a gate that does exactly
 * what App.tsx does (spinner while `loading`, page otherwise).
 */

const getConnectionsMock = vi.fn()
const updateConnectionMock = vi.fn()

vi.mock('@/services/api', () => ({
  api: {
    getConnections: () => getConnectionsMock(),
    setActiveConnection: vi.fn(),
    getAddonCatalog: () => Promise.resolve({ addons: [] }),
    getDefaultAddons: () => Promise.resolve({ addons: [] }),
    putDefaultAddons: vi.fn(),
    updateConnection: (n: string, p: unknown) => updateConnectionMock(n, p),
    health: () => Promise.resolve({ status: 'ok' }),
    getMigrationStatus: () => Promise.resolve({ format: 'v3' }),
  },
}))

function AppGate({ children }: { children: ReactNode }) {
  const { loading } = useConnections()
  if (loading) return <div role="status">app spinner</div>
  return <>{children}</>
}

const conn = {
  name: 'main-conn',
  is_active: true,
  git_provider: 'github',
  git_repo_identifier: 'org/repo',
  argocd_server_url: 'https://argocd.example.com',
  argocd_namespace: 'argocd',
  gitops: { base_branch: 'main', pr_auto_merge: false, host_cluster_name: 'hub' },
}

function renderApp() {
  return render(
    <ConnectionProvider>
      <AppGate>
        <GitOpsSection />
      </AppGate>
    </ConnectionProvider>,
  )
}

describe('GitOps settings save shows "Saved"', () => {
  beforeEach(() => {
    getConnectionsMock.mockReset()
    updateConnectionMock.mockReset()
    getConnectionsMock.mockResolvedValue({ connections: [conn], active_connection: 'main-conn' })
    updateConnectionMock.mockResolvedValue({})
  })

  it('shows the app spinner on the very first load', async () => {
    let release!: (v: unknown) => void
    getConnectionsMock.mockReturnValueOnce(new Promise((r) => { release = r }))
    renderApp()
    expect(screen.getByRole('status')).toHaveTextContent('app spinner')
    expect(screen.queryByText('Save GitOps Settings')).not.toBeInTheDocument()
    release({ connections: [conn], active_connection: 'main-conn' })
    await waitFor(() => expect(screen.getByText('Save GitOps Settings')).toBeInTheDocument())
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('keeps the page on screen and shows the exact "Saved" text after saving', async () => {
    const user = userEvent.setup()
    renderApp()
    await waitFor(() => expect(screen.getByText('Save GitOps Settings')).toBeInTheDocument())
    expect(getConnectionsMock).toHaveBeenCalledTimes(1)
    // A real network call takes time. Without a delay the loading flag would
    // flip on and off inside one batch and the old bug could not be seen.
    getConnectionsMock.mockImplementationOnce(
      () => new Promise((r) => setTimeout(() => r({ connections: [conn], active_connection: 'main-conn' }), 40)),
    )

    await user.click(screen.getByText('Save GitOps Settings'))

    await waitFor(() => expect(updateConnectionMock).toHaveBeenCalledTimes(1))
    // the connection list was refreshed in the background
    await waitFor(() => expect(getConnectionsMock).toHaveBeenCalledTimes(2))
    expect(await screen.findByText('Saved', { exact: true })).toBeInTheDocument()
    // and no spinner ever replaced the page
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    // still there after the refresh settled
    await new Promise((r) => setTimeout(r, 120))
    expect(screen.getByText('Saved', { exact: true })).toBeInTheDocument()
  })

  it('a retry after a FAILED first load still shows the spinner', async () => {
    getConnectionsMock.mockReset()
    getConnectionsMock.mockRejectedValueOnce(new Error('network down'))
    function Retry() {
      const { loading, error, refreshConnections } = useConnections()
      if (loading) return <div role="status">app spinner</div>
      return <button onClick={refreshConnections}>retry {error}</button>
    }
    const user = userEvent.setup()
    let release!: (v: unknown) => void
    render(<ConnectionProvider><Retry /></ConnectionProvider>)
    await screen.findByText(/retry network down/)
    getConnectionsMock.mockReturnValueOnce(new Promise((r) => { release = r }))
    await user.click(screen.getByText(/retry/))
    expect(screen.getByRole('status')).toBeInTheDocument()
    release({ connections: [conn], active_connection: 'main-conn' })
    await waitFor(() => expect(screen.queryByRole('status')).not.toBeInTheDocument())
  })
})
