// LO-58: the app keeps ONE "ArgoCD refused Sharko's token" state, worked out
// from the repo status it already polls, and hands it to every page. Pages
// that see a different answer ask the app to look again at once.

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, act } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'

const mockState = vi.hoisted(() => ({
  repoStatus: { initialized: true, bootstrap_synced: true } as {
    initialized: boolean
    bootstrap_synced?: boolean
    reason?: string
  },
  lastAccess: null as null | { tokenRefused: boolean; recheck: () => void },
}))

vi.mock('@/hooks/useConnections', () => ({
  useConnections: () => ({
    connections: [{ name: 'default' }],
    activeConnection: 'default',
    setActiveConnection: vi.fn(),
    loading: false,
    error: null,
    refreshConnections: vi.fn(),
  }),
}))

vi.mock('@/services/api', () => ({
  api: {
    getNotifications: vi.fn(() => Promise.resolve({ notifications: [], unread_count: 0 })),
    getRepoStatus: vi.fn(() => Promise.resolve(mockState.repoStatus)),
  },
}))

vi.mock('@/components/FirstRunWizard', () => ({
  FirstRunWizard: () => <div data-testid="first-run-wizard" />,
}))

vi.mock('@/hooks/useAddonStates', () => ({
  AddonStatesProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useAddonStates: () => ({ states: {}, loading: false }),
}))

// The Layout sentinel reads the shared state, the same way every page does.
vi.mock('@/components/Layout', async () => {
  const { useArgoCDAccess } = await import('@/hooks/useArgoCDAccess')
  function Layout() {
    const access = useArgoCDAccess()
    mockState.lastAccess = access
    return <div data-testid="app-layout" data-token-refused={access.tokenRefused ? 'yes' : 'no'} />
  }
  return { Layout }
})

import { ConnectedApp } from '@/App'
import { api } from '@/services/api'

const getRepoStatus = api.getRepoStatus as unknown as ReturnType<typeof vi.fn>

function renderApp() {
  return render(
    <MemoryRouter initialEntries={['/dashboard']}>
      <ConnectedApp />
    </MemoryRouter>,
  )
}

describe('one shared refused-token state for every page (LO-58)', () => {
  beforeEach(() => {
    mockState.lastAccess = null
    getRepoStatus.mockClear()
  })

  it.each(['argocd_auth_failed', 'argocd_forbidden'])(
    'pages see the token as refused when the repo status says %s',
    async (reason) => {
      mockState.repoStatus = { initialized: true, bootstrap_synced: false, reason }
      renderApp()
      await waitFor(() =>
        expect(screen.getByTestId('app-layout')).toHaveAttribute('data-token-refused', 'yes'),
      )
    },
  )

  it('pages see the token as fine for any other answer', async () => {
    mockState.repoStatus = { initialized: true, bootstrap_synced: false, reason: 'argocd_unreachable' }
    renderApp()
    await waitFor(() => expect(getRepoStatus).toHaveBeenCalled())
    await waitFor(() => expect(screen.getByTestId('app-layout')).toBeInTheDocument())
    expect(screen.getByTestId('app-layout')).toHaveAttribute('data-token-refused', 'no')
  })

  it('a page asking to look again gets the new state at once, without waiting for the 15 s poll', async () => {
    mockState.repoStatus = { initialized: true, bootstrap_synced: true }
    renderApp()
    await waitFor(() =>
      expect(screen.getByTestId('app-layout')).toHaveAttribute('data-token-refused', 'no'),
    )
    const callsBefore = getRepoStatus.mock.calls.length

    mockState.repoStatus = { initialized: true, bootstrap_synced: false, reason: 'argocd_auth_failed' }
    act(() => mockState.lastAccess!.recheck())

    await waitFor(() => expect(getRepoStatus.mock.calls.length).toBe(callsBefore + 1))
    await waitFor(() =>
      expect(screen.getByTestId('app-layout')).toHaveAttribute('data-token-refused', 'yes'),
    )
  })
})
