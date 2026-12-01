// Leftover LO-33: a viewer saw Test Git, Test ArgoCD, Update Connection and
// both Initialize buttons in Settings, and was refused only after the click.
// The server lets an operator and an admin press them (connection.test,
// connection.update, init are operator actions), so the buttons show for
// those two roles only, and a viewer reads a line that says why.

import { render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  ConnectionSection,
  CONNECTION_VIEW_ONLY_NOTE,
  REPO_INIT_VIEW_ONLY_NOTE,
} from '@/views/settings/ConnectionSection'
import { withRole } from '@/test/withRole'

const repoStatusMock = vi.fn()

vi.mock('@/hooks/useConnections', () => ({
  useConnections: () => ({
    connections: [
      {
        name: 'main',
        is_active: true,
        git_provider: 'github',
        git_repo_identifier: 'acme/repo',
        argocd_server_url: 'https://argocd.example.test',
        argocd_namespace: 'argocd',
      },
    ],
    loading: false,
    error: null,
    refreshConnections: vi.fn(),
  }),
}))

vi.mock('@/services/api', () => ({
  api: {
    testConnection: vi.fn().mockResolvedValue({ git: { status: 'ok' }, argocd: { status: 'ok' } }),
    getRepoStatus: () => repoStatusMock(),
    testCredentials: vi.fn(),
    createConnection: vi.fn(),
    updateConnection: vi.fn(),
  },
  initRepo: vi.fn(),
  getOperation: vi.fn(),
  operationHeartbeat: vi.fn(),
}))

const BUTTONS = [/^Test Git$/, /^Test ArgoCD$/, /^Update Connection$/]
const INIT_BUTTONS = /Initialize/

describe('LO-33 connection buttons follow the role', () => {
  beforeEach(() => {
    repoStatusMock.mockReset()
    // Not set up: the page shows the "not initialized" box too, with its
    // own two Initialize buttons, so all four Initialize buttons are checked.
    repoStatusMock.mockResolvedValue({ initialized: false, bootstrap_synced: false, reason: 'not_bootstrapped' })
  })

  it('pins the two lines a viewer reads', () => {
    expect(CONNECTION_VIEW_ONLY_NOTE).toBe(
      'Your role can look at this connection but not test or change it. Ask an operator or an admin.',
    )
    expect(REPO_INIT_VIEW_ONLY_NOTE).toBe('Your role cannot set up the repository. Ask an operator or an admin.')
  })

  it('a viewer sees no Test, Update or Initialize button, and reads why', async () => {
    render(<ConnectionSection />, { wrapper: withRole('viewer') })
    await screen.findByText('Repository not initialized')
    for (const name of BUTTONS) {
      expect(screen.queryByRole('button', { name })).not.toBeInTheDocument()
    }
    expect(screen.queryAllByRole('button', { name: INIT_BUTTONS })).toHaveLength(0)
    expect(screen.getByTestId('connection-view-only').textContent).toBe(CONNECTION_VIEW_ONLY_NOTE)
    // One line in the "not initialized" box, one in the Initialize card.
    const initNotes = screen.getAllByTestId('repo-init-view-only')
    expect(initNotes).toHaveLength(2)
    for (const n of initNotes) expect(n.textContent).toBe(REPO_INIT_VIEW_ONLY_NOTE)
    // Info text never names the server's rule names.
    expect(document.body.textContent).not.toMatch(/connection\.test|connection\.update|requires role/)
  })

  for (const role of ['operator', 'admin'] as const) {
    it(`an ${role} sees every button and no view-only line`, async () => {
      render(<ConnectionSection />, { wrapper: withRole(role) })
      await screen.findByText('Repository not initialized')
      for (const name of BUTTONS) {
        expect(screen.getByRole('button', { name })).toBeInTheDocument()
      }
      await waitFor(() => expect(screen.getAllByRole('button', { name: INIT_BUTTONS })).toHaveLength(4))
      expect(screen.queryByTestId('connection-view-only')).not.toBeInTheDocument()
      expect(screen.queryByTestId('repo-init-view-only')).not.toBeInTheDocument()
    })
  }

  it('outside a login (no AuthContext) the buttons stay hidden', async () => {
    render(<ConnectionSection />)
    await screen.findByText('Repository not initialized')
    expect(screen.queryByRole('button', { name: /^Update Connection$/ })).not.toBeInTheDocument()
  })
})
