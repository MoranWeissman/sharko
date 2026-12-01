// Leftover LO-24. While the user must pick a new password, the app shows
// only the screen for it: none of the providers that load data are mounted,
// because the server refuses those calls until then.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'

const authState = vi.hoisted(() => ({ mustChangePassword: false }))

vi.mock('@/hooks/useAuth', () => ({
  AuthProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useAuth: () => ({
    token: 't',
    username: 'carol',
    role: 'viewer',
    isAuthenticated: true,
    isAdmin: false,
    loading: false,
    error: null,
    login: vi.fn(),
    logout: vi.fn(),
    mustChangePassword: authState.mustChangePassword,
    passwordChanged: vi.fn(),
  }),
}))

vi.mock('@/hooks/useConnections', () => ({
  ConnectionProvider: () => <div data-testid="app-providers">APP</div>,
  useConnections: () => ({ connections: [], loading: false, error: null }),
}))

vi.mock('@/hooks/useAddonStates', () => ({
  AddonStatesProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}))

vi.mock('@/services/api', () => ({ api: { updatePassword: vi.fn() } }))

vi.mock('@/hooks/useTheme', () => ({
  ThemeProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}))

import App from '@/App'

describe('App — must pick a new password (LO-24)', () => {
  beforeEach(() => {
    authState.mustChangePassword = false
  })

  it('shows only the new-password screen while the mark is set', () => {
    authState.mustChangePassword = true
    render(<App />)
    expect(screen.getByRole('heading', { name: 'Pick a new password' })).toBeInTheDocument()
    expect(screen.queryByTestId('app-providers')).not.toBeInTheDocument()
  })

  it('shows the app when the mark is not set', () => {
    render(<App />)
    expect(screen.getByTestId('app-providers')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Pick a new password' })).not.toBeInTheDocument()
  })
})
