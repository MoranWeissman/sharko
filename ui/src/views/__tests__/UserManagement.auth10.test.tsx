import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { UserManagement } from '@/views/UserManagement'

/*
 * AUTH-10: a password reset can revoke the user's API keys (the box is on by
 * default), but the key table on the same page still showed them as live
 * until a reload. PRE-AUTH-5: the same after deleting a user, whose keys are
 * revoked too. AUTH-11: a reset or a delete that stopped half way may have
 * revoked the keys already; the page shows the server's sentence that says
 * so, and reads the key table again.
 */
const listUsersMock = vi.fn()
const deleteUserMock = vi.fn()
const resetPasswordMock = vi.fn()
const listTokensMock = vi.fn()

vi.mock('@/services/api', () => ({
  api: {
    listUsers: () => listUsersMock(),
    createUser: vi.fn(),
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

const bobsKey = {
  name: 'bobs-key', role: 'viewer', status: 'active',
  created_at: '2026-11-20T10:00:00Z', expires_at: '2027-02-18T10:00:00Z',
  last_used_at: '2026-11-21T10:00:00Z', expired: false, expiring_soon: false,
}

describe('UserManagement — the key table follows a reset or a delete', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    listUsersMock.mockResolvedValue([{ username: 'bob', enabled: true, role: 'viewer' }])
    // The first read has bob's key; every read after the reset or delete
    // does not, because the server revoked it.
    listTokensMock.mockResolvedValueOnce([bobsKey]).mockResolvedValue([])
  })

  async function openPage() {
    const user = userEvent.setup()
    render(<UserManagement />)
    await waitFor(() => expect(screen.getByText('bob')).toBeInTheDocument())
    expect(await screen.findByText('bobs-key')).toBeInTheDocument()
    expect(listTokensMock).toHaveBeenCalledTimes(1)
    return user
  }

  it('a reset that revoked the keys takes them out of the key table', async () => {
    resetPasswordMock.mockResolvedValue({ username: 'bob', temp_password: 'TempPass1234', revoked_api_keys: ['bobs-key'] })
    const user = await openPage()

    await user.click(screen.getByTitle(/Reset password/i))
    await user.click(await screen.findByRole('button', { name: 'Reset password' }))

    expect(await screen.findByText('TempPass1234')).toBeInTheDocument()
    await waitFor(() => expect(listTokensMock).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(screen.queryByText('bobs-key')).not.toBeInTheDocument())
  })

  it('a reset that stopped after revoking the keys says so and reads the key table again', async () => {
    const sentence =
      'The password of "bob" was not reset. Try again. The API key they created, bobs-key, was revoked. A revoked key stops working for good.'
    resetPasswordMock.mockRejectedValue(new Error(sentence))
    const user = await openPage()

    await user.click(screen.getByTitle(/Reset password/i))
    await user.click(await screen.findByRole('button', { name: 'Reset password' }))

    expect(await screen.findByText(sentence)).toBeInTheDocument()
    expect(screen.queryByText('TempPass1234')).not.toBeInTheDocument()
    await waitFor(() => expect(listTokensMock).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(screen.queryByText('bobs-key')).not.toBeInTheDocument())
  })

  it('deleting a user takes their keys out of the key table', async () => {
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)
    deleteUserMock.mockResolvedValue(undefined)
    const user = await openPage()

    await user.click(screen.getByTitle(/Delete user/i))

    await waitFor(() => expect(deleteUserMock).toHaveBeenCalledWith('bob'))
    await waitFor(() => expect(listTokensMock).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(screen.queryByText('bobs-key')).not.toBeInTheDocument())
    confirmSpy.mockRestore()
  })

  it('a delete that stopped half way shows why and reads both tables again', async () => {
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const sentence =
      'User "bob" was not deleted. Try again. The API key they created, bobs-key, was revoked. A revoked key stops working for good.'
    deleteUserMock.mockRejectedValue(new Error(sentence))
    const user = await openPage()
    expect(listUsersMock).toHaveBeenCalledTimes(1)

    await user.click(screen.getByTitle(/Delete user/i))

    expect(await screen.findByText(sentence)).toBeInTheDocument()
    await waitFor(() => expect(listTokensMock).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(listUsersMock).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(screen.queryByText('bobs-key')).not.toBeInTheDocument())
    confirmSpy.mockRestore()
  })
})
