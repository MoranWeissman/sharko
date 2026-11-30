import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

/*
 * Leftover LO-24. A user who logged in with a password someone else knows
 * must pick a new one before Sharko does anything else for them. This screen
 * takes the place of the whole app until then.
 */
const updatePasswordMock = vi.fn()
const logoutMock = vi.fn()
const passwordChangedMock = vi.fn()

vi.mock('@/services/api', () => ({
  api: {
    updatePassword: (current: string, next: string) => updatePasswordMock(current, next),
  },
}))

vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({
    username: 'carol',
    logout: logoutMock,
    passwordChanged: passwordChangedMock,
  }),
}))

import { ChangePasswordScreen } from '@/views/ChangePasswordScreen'

async function fill(current: string, next: string, again: string) {
  const user = userEvent.setup()
  if (current) await user.type(screen.getByLabelText('Password you logged in with'), current)
  if (next) await user.type(screen.getByLabelText('New password'), next)
  if (again) await user.type(screen.getByLabelText('New password again'), again)
  await user.click(screen.getByRole('button', { name: 'Save new password' }))
  return user
}

describe('ChangePasswordScreen (LO-24)', () => {
  beforeEach(() => {
    updatePasswordMock.mockReset()
    logoutMock.mockReset()
    passwordChangedMock.mockReset()
  })

  it('says what is asked, in plain words', () => {
    render(<ChangePasswordScreen />)
    expect(screen.getByRole('heading', { name: 'Pick a new password' })).toBeInTheDocument()
    expect(
      screen.getByText('The password you logged in with was made for you. Pick your own password before you go on.'),
    ).toBeInTheDocument()
    expect(screen.getByText('Logged in as carol.')).toBeInTheDocument()
    expect(screen.getByLabelText('Password you logged in with')).toHaveAttribute('type', 'password')
    expect(screen.getByLabelText('New password')).toHaveAttribute('type', 'password')
    expect(screen.getByLabelText('New password again')).toHaveAttribute('type', 'password')
    expect(screen.getByText('At least 12 characters.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Log out' })).toBeInTheDocument()
    // No inner workings on the screen.
    expect(screen.queryByText(/403|must_change_password|token|session/i)).not.toBeInTheDocument()
  })

  it('saves the new password, then lets the user in', async () => {
    updatePasswordMock.mockResolvedValue({ status: 'password updated' })
    render(<ChangePasswordScreen />)
    await fill('TempPass1234', 'carol-own-password', 'carol-own-password')
    await waitFor(() => expect(passwordChangedMock).toHaveBeenCalledTimes(1))
    expect(updatePasswordMock).toHaveBeenCalledWith('TempPass1234', 'carol-own-password')
  })

  it('asks for all three fields', async () => {
    render(<ChangePasswordScreen />)
    await fill('TempPass1234', 'carol-own-password', '')
    expect(screen.getByRole('alert')).toHaveTextContent(/^Fill in all three fields\.$/)
    expect(updatePasswordMock).not.toHaveBeenCalled()
  })

  it('refuses two new passwords that are not the same', async () => {
    render(<ChangePasswordScreen />)
    await fill('TempPass1234', 'carol-own-password', 'carol-other-password')
    expect(screen.getByRole('alert')).toHaveTextContent(/^The two new passwords are not the same\.$/)
    expect(updatePasswordMock).not.toHaveBeenCalled()
    expect(passwordChangedMock).not.toHaveBeenCalled()
  })

  it('refuses a new password shorter than 12 characters', async () => {
    render(<ChangePasswordScreen />)
    await fill('TempPass1234', 'short-pw', 'short-pw')
    expect(screen.getByRole('alert')).toHaveTextContent(/^The new password needs at least 12 characters\.$/)
    expect(updatePasswordMock).not.toHaveBeenCalled()
  })

  it('shows what the server said and keeps the screen', async () => {
    updatePasswordMock.mockRejectedValue(new Error('The current password is wrong. Nothing was changed.'))
    render(<ChangePasswordScreen />)
    await fill('not-the-password', 'carol-own-password', 'carol-own-password')
    expect(await screen.findByRole('alert')).toHaveTextContent('The current password is wrong. Nothing was changed.')
    expect(passwordChangedMock).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Save new password' })).toBeEnabled()
  })

  it('lets the user log out instead', async () => {
    const user = userEvent.setup()
    render(<ChangePasswordScreen />)
    await user.click(screen.getByRole('button', { name: 'Log out' }))
    expect(logoutMock).toHaveBeenCalledTimes(1)
    expect(updatePasswordMock).not.toHaveBeenCalled()
  })
})
