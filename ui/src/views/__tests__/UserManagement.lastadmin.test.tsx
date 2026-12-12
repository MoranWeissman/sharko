import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { UserManagement } from '@/views/UserManagement'

/*
 * The server refuses to delete, switch off or demote the only admin who can
 * log in (409). The page shows the server's own sentence, word for word,
 * and not a made-up fallback.
 */
const listUsersMock = vi.fn()
const deleteUserMock = vi.fn()
const updateUserMock = vi.fn()

vi.mock('@/services/api', () => ({
  api: {
    listUsers: () => listUsersMock(),
    createUser: vi.fn(),
    deleteUser: (...a: unknown[]) => deleteUserMock(...a),
    resetPassword: vi.fn(),
    updateUser: (...a: unknown[]) => updateUserMock(...a),
  },
  listTokens: () => Promise.resolve([]),
  createToken: vi.fn(),
  revokeToken: vi.fn(),
  renewToken: vi.fn(),
}))

vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({ isAdmin: true, username: 'admin', role: 'admin' }),
}))

const deleteSentence =
  'Sharko did not delete "admin": it is the only admin who can log in. Make another user an admin first, then try again.'
const disableSentence =
  'Sharko did not switch off "admin": it is the only admin who can log in. Make another user an admin first, then try again.'
const roleSentence =
  'Sharko did not change the role of "admin": it is the only admin who can log in. Make another user an admin first, then try again.'

describe('UserManagement — the last admin cannot be taken away', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    listUsersMock.mockResolvedValue([{ username: 'admin', enabled: true, role: 'admin' }])
  })

  async function openPage() {
    const user = userEvent.setup()
    render(<UserManagement />)
    await waitFor(() => expect(screen.getByTitle('Delete user')).toBeInTheDocument())
    return user
  }

  it('a refused delete shows the server sentence', async () => {
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)
    deleteUserMock.mockRejectedValue(new Error(deleteSentence))
    const user = await openPage()
    await user.click(screen.getByTitle('Delete user'))
    expect(await screen.findByText(deleteSentence)).toBeInTheDocument()
    expect(screen.queryByText('Failed to delete user')).not.toBeInTheDocument()
    confirmSpy.mockRestore()
  })

  it('a refused switch-off shows the server sentence', async () => {
    updateUserMock.mockRejectedValue(new Error(disableSentence))
    const user = await openPage()
    await user.click(screen.getByTitle('Disable user'))
    expect(await screen.findByText(disableSentence)).toBeInTheDocument()
    expect(screen.queryByText('Failed to update user')).not.toBeInTheDocument()
  })

  it('a refused role change shows the server sentence', async () => {
    updateUserMock.mockRejectedValue(new Error(roleSentence))
    const user = await openPage()
    await user.selectOptions(screen.getByDisplayValue(/admin/i), 'viewer')
    expect(await screen.findByText(roleSentence)).toBeInTheDocument()
    expect(screen.queryByText('Failed to update role')).not.toBeInTheDocument()
  })
})
