// LO-128: Settings, Connection had no Git provider field. Only the first-run
// wizard had one. So when someone typed a Gitea address in Settings, the save
// went out with no provider, and Sharko read the address as one it does not
// know (or, for the saved token, as a GitHub address: "a different Git
// repository address than the one you sent"). Its own answer then said to
// "choose the Git provider next to the address", and there was no such field.
// The help line also said Gitea was "auto-detected from URL", which it never
// was. Settings now has the same Git provider field as the wizard.

import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ConnectionSection } from '@/views/settings/ConnectionSection'
import { GIT_PROVIDER_HELP } from '@/lib/gitHost'
// The Save and Test buttons show only for operators and admins (LO-33).
import { withRole } from '@/test/withRole'

const updateConnectionMock = vi.fn()
const createConnectionMock = vi.fn()
const testCredentialsMock = vi.fn()

type Conn = {
  name: string
  is_active: boolean
  git_provider: string
  git_repo_identifier: string
  argocd_server_url: string
  argocd_namespace: string
}
let connections: Conn[] = []

vi.mock('@/hooks/useConnections', () => ({
  useConnections: () => ({
    connections,
    loading: false,
    error: null,
    refreshConnections: vi.fn(),
  }),
}))

vi.mock('@/services/api', () => ({
  api: {
    testCredentials: (payload: unknown) => testCredentialsMock(payload),
    testConnection: vi.fn().mockResolvedValue({ git: { status: 'ok' }, argocd: { status: 'ok' } }),
    getRepoStatus: vi.fn().mockResolvedValue(null),
    createConnection: (payload: unknown) => createConnectionMock(payload),
    updateConnection: (name: string, payload: unknown) => updateConnectionMock(name, payload),
  },
  initRepo: vi.fn(),
  getOperation: vi.fn(),
  operationHeartbeat: vi.fn(),
}))

const GITEA_URL = 'https://git.example.test/acme/platform'
const OLD_HELP = 'GitHub, GitHub Enterprise, Azure DevOps, or Gitea (auto-detected from URL)'

const conn = (git_provider: string, git_repo_identifier = 'acme/platform'): Conn => ({
  name: 'main',
  is_active: true,
  git_provider,
  git_repo_identifier,
  argocd_server_url: 'https://argocd.example.test',
  argocd_namespace: 'argocd',
})

const providerField = () => screen.getByLabelText('Git provider') as HTMLSelectElement
const addressField = () => screen.getByRole('textbox', { name: 'Repository URL' }) as HTMLInputElement

type Body = { git: { provider?: string; repo_url: string } }
const savedBody = (): Body => updateConnectionMock.mock.calls[0][1] as Body

describe('ConnectionSection — the Git provider field (LO-128)', () => {
  beforeEach(() => {
    updateConnectionMock.mockReset().mockResolvedValue({})
    createConnectionMock.mockReset().mockResolvedValue({})
    testCredentialsMock.mockReset().mockResolvedValue({ git: { status: 'ok' }, argocd: { status: 'ok' } })
    connections = [conn('gitea')]
  })

  it('Settings has the same Git provider field as the wizard, with the same choices and words', () => {
    render(<ConnectionSection />, { wrapper: withRole('operator') })
    const options = Array.from(providerField().options).map((o) => [o.value, o.textContent])
    expect(options).toEqual([
      ['', 'Work it out from the address'],
      ['github', 'GitHub (github.com)'],
      ['gitea', 'Gitea'],
    ])
    expect(GIT_PROVIDER_HELP).toBe(
      'GitHub (github.com) and Azure DevOps are picked from the address. For a Gitea server, choose the provider here. GitHub Enterprise Server is not supported yet.',
    )
    expect(screen.getByText(GIT_PROVIDER_HELP)).toBeInTheDocument()
    // The old line said Gitea was worked out from the address. It never was.
    expect(document.body.textContent).not.toContain(OLD_HELP)
    expect(document.body.textContent).not.toContain('(auto-detected from URL)')
    // GitHub Enterprise Server is not supported: the label must not promise it.
    expect(document.body.textContent).not.toContain('including GitHub Enterprise')
    expect(document.body.textContent).not.toContain('a server you run yourself')
  })

  it('a saved Gitea connection shows Gitea, and its save sends Gitea with the address typed', async () => {
    render(<ConnectionSection />, { wrapper: withRole('operator') })
    expect(providerField().value).toBe('gitea')
    fireEvent.change(addressField(), { target: { value: GITEA_URL } })
    fireEvent.click(screen.getByRole('button', { name: 'Update Connection' }))
    await waitFor(() => expect(updateConnectionMock).toHaveBeenCalledTimes(1))
    expect(updateConnectionMock.mock.calls[0][0]).toBe('main')
    expect(savedBody().git).toEqual({ provider: 'gitea', repo_url: GITEA_URL })
  })

  it('Test Git sends the provider too, so the saved token is tested on its own Gitea address', async () => {
    render(<ConnectionSection />, { wrapper: withRole('operator') })
    fireEvent.change(addressField(), { target: { value: GITEA_URL } })
    fireEvent.click(screen.getByRole('button', { name: /Test Git/ }))
    await waitFor(() => expect(testCredentialsMock).toHaveBeenCalledTimes(1))
    expect((testCredentialsMock.mock.calls[0][0] as Body).git).toEqual({ provider: 'gitea', repo_url: GITEA_URL })
  })

  it('a GitHub connection can be moved to Gitea from Settings', async () => {
    connections = [conn('github')]
    render(<ConnectionSection />, { wrapper: withRole('operator') })
    expect(providerField().value).toBe('github')
    fireEvent.change(providerField(), { target: { value: 'gitea' } })
    fireEvent.change(addressField(), { target: { value: GITEA_URL } })
    fireEvent.click(screen.getByRole('button', { name: 'Update Connection' }))
    await waitFor(() => expect(updateConnectionMock).toHaveBeenCalledTimes(1))
    expect(savedBody().git).toEqual({ provider: 'gitea', repo_url: GITEA_URL })
  })

  it('left on "Work it out from the address", a github.com address is sent as GitHub', async () => {
    connections = [conn('azuredevops', 'acme/platform/platform')]
    render(<ConnectionSection />, { wrapper: withRole('operator') })
    expect(providerField().value).toBe('')
    fireEvent.change(addressField(), { target: { value: 'https://github.com/acme/platform' } })
    fireEvent.click(screen.getByRole('button', { name: 'Update Connection' }))
    await waitFor(() => expect(updateConnectionMock).toHaveBeenCalledTimes(1))
    expect(savedBody().git).toEqual({ provider: 'github', repo_url: 'https://github.com/acme/platform' })
  })

  it('a new connection on a Gitea server is saved as Gitea', async () => {
    connections = []
    render(<ConnectionSection />, { wrapper: withRole('operator') })
    fireEvent.change(providerField(), { target: { value: 'gitea' } })
    fireEvent.change(addressField(), { target: { value: GITEA_URL } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Connection' }))
    await waitFor(() => expect(createConnectionMock).toHaveBeenCalledTimes(1))
    expect((createConnectionMock.mock.calls[0][0] as Body).git).toEqual({ provider: 'gitea', repo_url: GITEA_URL })
  })
})
