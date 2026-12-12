import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { ReactNode } from 'react'
import { ConnectionProvider, useConnections } from '@/hooks/useConnections'
import { ConnectionSection } from '@/views/settings/ConnectionSection'
import { withRole } from '@/test/withRole'

/*
 * Settings > Connection > "Update Connection" shows a green "Saved"
 * (docs/site/operator/git-provider-unreachable.md promises it). It was lost
 * for the same reason as the GitOps one: the refresh after the save flipped
 * the app-wide `loading` flag and the app swapped the page for a spinner.
 * Real ConnectionProvider, and a gate that does what App.tsx does.
 */

const getConnectionsMock = vi.fn()
const updateConnectionMock = vi.fn()

vi.mock('@/services/api', () => ({
  api: {
    getConnections: () => getConnectionsMock(),
    updateConnection: (n: string, p: unknown) => updateConnectionMock(n, p),
    getRepoStatus: vi.fn().mockResolvedValue(null),
    testConnection: vi.fn().mockResolvedValue({ git: { status: 'ok' }, argocd: { status: 'ok' } }),
    testCredentials: vi.fn(),
    createConnection: vi.fn(),
  },
  initRepo: vi.fn(),
  getOperation: vi.fn(),
  operationHeartbeat: vi.fn(),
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
}

describe('Update Connection shows "Saved"', () => {
  beforeEach(() => {
    getConnectionsMock.mockReset().mockResolvedValue({ connections: [conn], active_connection: 'main-conn' })
    updateConnectionMock.mockReset().mockResolvedValue({})
  })

  it('shows the exact text "Saved" and keeps the page after the save', async () => {
    const user = userEvent.setup()
    render(
      <ConnectionProvider>
        <AppGate>
          <ConnectionSection />
        </AppGate>
      </ConnectionProvider>,
      { wrapper: withRole('operator') },
    )
    const button = await screen.findByRole('button', { name: 'Update Connection' })
    getConnectionsMock.mockImplementationOnce(
      () => new Promise((r) => setTimeout(() => r({ connections: [conn], active_connection: 'main-conn' }), 40)),
    )
    await user.click(button)
    await waitFor(() => expect(updateConnectionMock).toHaveBeenCalledTimes(1))
    expect(await screen.findByText('Saved', { exact: true })).toBeInTheDocument()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    await new Promise((r) => setTimeout(r, 120))
    expect(screen.getByText('Saved', { exact: true })).toBeInTheDocument()
  })
})
