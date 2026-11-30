import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { UserManagement } from '@/views/UserManagement'

/*
 * Walk 5 S6: after creating a user the page said "They must change it on
 * first login". Sharko did not force that then, so the sentence was not
 * true. LO-24: Sharko now does force it (the user must pick a new password
 * when they log in), so the share line says so in those words.
 * L4: a key that was never used showed "Jan 1, 1". L8: the operator line of
 * the role legend said "all except user management", which is too much.
 */
const listUsersMock = vi.fn()
const createUserMock = vi.fn()
const deleteUserMock = vi.fn()
const resetPasswordMock = vi.fn()
const listTokensMock = vi.fn()

vi.mock('@/services/api', () => ({
  api: {
    listUsers: () => listUsersMock(),
    createUser: (...a: unknown[]) => createUserMock(...a),
    deleteUser: (...a: unknown[]) => deleteUserMock(...a),
    resetPassword: (...a: unknown[]) => resetPasswordMock(...a),
    updateUser: vi.fn(),
  },
  listTokens: () => listTokensMock(),
  createToken: vi.fn(),
  revokeToken: vi.fn(),
  renewToken: vi.fn(),
}))

vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({ isAdmin: true, username: 'root-admin', role: 'admin' }),
}))

describe('UserManagement — sentences that are true', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    listUsersMock.mockResolvedValue([{ username: 'bob', enabled: true, role: 'viewer' }])
    listTokensMock.mockResolvedValue([
      {
        name: 'never-used', role: 'viewer', status: 'active',
        created_at: '2026-11-20T10:00:00Z', expires_at: '2027-02-18T10:00:00Z',
        last_used_at: '0001-01-01T00:00:00Z', expired: false, expiring_soon: false,
      },
    ])
  })

  it('the role legend does not promise an operator everything', async () => {
    render(<UserManagement />)
    await waitFor(() => expect(screen.getByText('bob')).toBeInTheDocument())
    expect(
      screen.getByText(
        "— add and adopt clusters, turn add-ons on and off, add and change add-ons in the catalog, upgrade add-ons, set up Git connections and make their own API keys. Cannot remove clusters, take add-ons out of the catalog, delete connections, manage users or other people's keys, or change the AI setup or the Settings switches",
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText(/all except user management/)).not.toBeInTheDocument()
    expect(screen.queryByText(/Cannot remove things, change settings or manage users/)).not.toBeInTheDocument()
  })

  it('a key that was never used says Never used', async () => {
    render(<UserManagement />)
    await waitFor(() => expect(screen.getByText('never-used')).toBeInTheDocument())
    expect(screen.getByText('Never used')).toBeInTheDocument()
    expect(screen.queryByText(/Jan 1, 1$/)).not.toBeInTheDocument()
  })

  it('the temporary password note says what really happens', async () => {
    resetPasswordMock.mockResolvedValue({ username: 'bob', temp_password: 'TempPass1234', revoked_api_keys: [] })
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const user = userEvent.setup()
    render(<UserManagement />)
    await waitFor(() => expect(screen.getByText('bob')).toBeInTheDocument())

    await user.click(screen.getByTitle(/Reset password/i))
    expect(await screen.findByText('Reset password for bob?')).toBeInTheDocument()
    expect(
      screen.getByText('They are logged out everywhere and need the new temporary password to get back in.'),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Reset password' }))
    expect(
      await screen.findByText('Share this with the user. They must pick a new password when they log in.'),
    ).toBeInTheDocument()
    expect(screen.queryByText(/must change it on first login/)).not.toBeInTheDocument()
    // LO-24: the old line said the change was up to the user.
    expect(screen.queryByText(/They should change it after they log in/)).not.toBeInTheDocument()
    expect(screen.queryByText(/on the Account page/)).not.toBeInTheDocument()
    // The browser's own yes/no box is gone; the dialog asks instead.
    expect(confirmSpy).not.toHaveBeenCalled()
    confirmSpy.mockRestore()
  })

  // LO-21: a reset used to leave the user's API keys working.
  it('a reset revokes the keys unless the admin unticks the box', async () => {
    resetPasswordMock.mockResolvedValue({ username: 'bob', temp_password: 'TempPass1234', revoked_api_keys: ['ci-key', 'laptop'] })
    const user = userEvent.setup()
    render(<UserManagement />)
    await waitFor(() => expect(screen.getByText('bob')).toBeInTheDocument())

    await user.click(screen.getByTitle(/Reset password/i))
    const box = await screen.findByRole('checkbox', { name: /Also revoke the API keys this user created/ })
    expect(box).toBeChecked()
    expect(
      screen.getByText('Leave this on if someone else may have used the account. A revoked key stops working for good.'),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Reset password' }))
    await waitFor(() => expect(resetPasswordMock).toHaveBeenCalledWith('bob', true))
    expect(await screen.findByText('These API keys they created were revoked: ci-key, laptop.')).toBeInTheDocument()
  })

  it('an admin can keep the keys', async () => {
    resetPasswordMock.mockResolvedValue({ username: 'bob', temp_password: 'TempPass1234', revoked_api_keys: [] })
    const user = userEvent.setup()
    render(<UserManagement />)
    await waitFor(() => expect(screen.getByText('bob')).toBeInTheDocument())

    await user.click(screen.getByTitle(/Reset password/i))
    await user.click(await screen.findByRole('checkbox', { name: /Also revoke the API keys this user created/ }))
    await user.click(screen.getByRole('button', { name: 'Reset password' }))
    await waitFor(() => expect(resetPasswordMock).toHaveBeenCalledWith('bob', false))
    expect(await screen.findByText('TempPass1234')).toBeInTheDocument()
    expect(screen.queryByText(/were revoked/)).not.toBeInTheDocument()
  })

  it('one revoked key is named in the singular', async () => {
    resetPasswordMock.mockResolvedValue({ username: 'bob', temp_password: 'TempPass1234', revoked_api_keys: ['ci-key'] })
    const user = userEvent.setup()
    render(<UserManagement />)
    await waitFor(() => expect(screen.getByText('bob')).toBeInTheDocument())
    await user.click(screen.getByTitle(/Reset password/i))
    await user.click(await screen.findByRole('button', { name: 'Reset password' }))
    expect(await screen.findByText('This API key they created was revoked: ci-key.')).toBeInTheDocument()
  })

  it('deleting a user says what it ends', async () => {
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)
    const user = userEvent.setup()
    render(<UserManagement />)
    await waitFor(() => expect(screen.getByText('bob')).toBeInTheDocument())
    await user.click(screen.getByTitle(/Delete user/i))
    expect(confirmSpy).toHaveBeenCalledWith(
      'Delete user "bob"? This cannot be undone. They are logged out right away and the API keys they created stop working.',
    )
    expect(deleteUserMock).not.toHaveBeenCalled()
    confirmSpy.mockRestore()
  })
})
