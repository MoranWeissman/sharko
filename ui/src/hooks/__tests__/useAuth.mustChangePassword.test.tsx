import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { render, screen, fireEvent, waitFor, act } from '@testing-library/react'
import { AuthProvider, useAuth } from '@/hooks/useAuth'
import { announceMustChangePassword } from '@/lib/authStorage'

/*
 * Leftover LO-24. The login answer and GET /users/me say whether the user
 * must pick a new password first. Any call the server refuses for that
 * reason (403, code must_change_password) brings the screen up too.
 */
function Consumer() {
  const { login, logout, token, mustChangePassword, passwordChanged } = useAuth()
  return (
    <div>
      <span data-testid="token">{token ?? 'none'}</span>
      <span data-testid="must">{mustChangePassword ? 'yes' : 'no'}</span>
      <button data-testid="login-btn" onClick={() => void login('carol', 'TempPass1234').catch(() => {})}>login</button>
      <button data-testid="logout-btn" onClick={() => logout()}>logout</button>
      <button data-testid="changed-btn" onClick={() => passwordChanged?.()}>changed</button>
    </div>
  )
}

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

function seedSession(token = 'saved-token') {
  localStorage.setItem('sharko-auth-token', token)
  localStorage.setItem('sharko-auth-user', 'carol')
  localStorage.setItem('sharko-auth-role', 'viewer')
}

describe('useAuth — must pick a new password (LO-24)', () => {
  beforeEach(() => {
    sessionStorage.clear()
    localStorage.clear()
  })
  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('takes the mark from the login answer', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation((url) => {
      if (url === '/api/v1/auth/login') {
        return Promise.resolve(json({ token: 'new-token', username: 'carol', role: 'viewer', must_change_password: true }))
      }
      return Promise.resolve(json({ username: 'carol', must_change_password: true }))
    })
    render(<AuthProvider><Consumer /></AuthProvider>)
    fireEvent.click(screen.getByTestId('login-btn'))
    await waitFor(() => expect(screen.getByTestId('token').textContent).toBe('new-token'))
    expect(screen.getByTestId('must').textContent).toBe('yes')

    // After the new password is saved, the app goes on.
    fireEvent.click(screen.getByTestId('changed-btn'))
    expect(screen.getByTestId('must').textContent).toBe('no')
  })

  it('a login with no mark lets the user straight in', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation((url) => {
      if (url === '/api/v1/auth/login') {
        return Promise.resolve(json({ token: 'new-token', username: 'carol', role: 'viewer', must_change_password: false }))
      }
      return Promise.resolve(json({ username: 'carol', must_change_password: false }))
    })
    render(<AuthProvider><Consumer /></AuthProvider>)
    fireEvent.click(screen.getByTestId('login-btn'))
    await waitFor(() => expect(screen.getByTestId('token').textContent).toBe('new-token'))
    expect(screen.getByTestId('must').textContent).toBe('no')
  })

  it('a saved login is checked with GET /users/me, which carries the mark', async () => {
    seedSession()
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(json({ username: 'carol', must_change_password: true }))
    render(<AuthProvider><Consumer /></AuthProvider>)
    await waitFor(() => expect(screen.getByTestId('must').textContent).toBe('yes'))
    const call = fetchMock.mock.calls.find(([url]) => url === '/api/v1/users/me')
    expect(call).toBeDefined()
    expect(((call![1] as RequestInit).headers as Record<string, string>).Authorization).toBe('Bearer saved-token')
    expect(fetchMock.mock.calls.some(([url]) => url === '/api/v1/health')).toBe(false)
  })

  it('a saved login the server no longer knows (401) is cleared', async () => {
    seedSession('stale-token')
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(json({ error: 'unauthorized' }, 401))
    render(<AuthProvider><Consumer /></AuthProvider>)
    await waitFor(() => expect(screen.getByTestId('token').textContent).toBe('none'))
    expect(localStorage.getItem('sharko-auth-token')).toBeNull()
  })

  it('a server that is down (500) does not log anyone out', async () => {
    seedSession()
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(json({ error: 'boom' }, 500))
    render(<AuthProvider><Consumer /></AuthProvider>)
    await waitFor(() => expect(vi.mocked(globalThis.fetch)).toHaveBeenCalled())
    await act(async () => {})
    expect(screen.getByTestId('token').textContent).toBe('saved-token')
    expect(localStorage.getItem('sharko-auth-token')).toBe('saved-token')
    expect(screen.getByTestId('must').textContent).toBe('no')
  })

  it('a call the server refused for this reason brings the screen up', async () => {
    seedSession()
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(json({ username: 'carol', must_change_password: false }))
    render(<AuthProvider><Consumer /></AuthProvider>)
    await waitFor(() => expect(screen.getByTestId('token').textContent).toBe('saved-token'))
    expect(screen.getByTestId('must').textContent).toBe('no')
    act(() => announceMustChangePassword())
    expect(screen.getByTestId('must').textContent).toBe('yes')
  })

  it('log out takes the mark away', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation((url) => {
      if (url === '/api/v1/auth/login') {
        return Promise.resolve(json({ token: 'new-token', username: 'carol', role: 'viewer', must_change_password: true }))
      }
      return Promise.resolve(json({ username: 'carol', must_change_password: true }))
    })
    render(<AuthProvider><Consumer /></AuthProvider>)
    fireEvent.click(screen.getByTestId('login-btn'))
    await waitFor(() => expect(screen.getByTestId('must').textContent).toBe('yes'))
    fireEvent.click(screen.getByTestId('logout-btn'))
    expect(screen.getByTestId('token').textContent).toBe('none')
    expect(screen.getByTestId('must').textContent).toBe('no')
  })
})
