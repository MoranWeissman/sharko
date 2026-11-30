/**
 * Leftover LO-30 on the Users page: Renew on a token ran at once, with no
 * "are you sure" and no choice of how long. It now opens the same confirm
 * box as the API Keys page, with 30, 90 (default), 180 or 365 days, counted
 * from today.
 */
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { UserManagement } from '@/views/UserManagement'
import { renewButtonHint, renewConfirmText } from '@/components/RenewKeyChoice'

const listTokensMock = vi.fn()
const renewMock = vi.fn()

vi.mock('@/services/api', () => ({
  api: {
    listUsers: () => Promise.resolve([{ username: 'bob', enabled: true, role: 'viewer' }]),
    createUser: vi.fn(),
    deleteUser: vi.fn(),
    resetPassword: vi.fn(),
    updateUser: vi.fn(),
  },
  listTokens: () => listTokensMock(),
  createToken: vi.fn(),
  revokeToken: vi.fn(),
  renewToken: (name: string, days?: number) => renewMock(name, days),
}))

vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({ isAdmin: true, username: 'root-admin', role: 'admin' }),
}))

const token = {
  name: 'nightly-sync', role: 'operator', status: 'active',
  created_at: '2026-07-01T10:00:00Z', expires_at: '2026-09-29T10:00:00Z',
  last_used_at: '2026-09-01T10:00:00Z', expired: false, expiring_soon: false,
}

beforeEach(() => {
  listTokensMock.mockReset()
  renewMock.mockReset()
  listTokensMock.mockResolvedValue([token])
  renewMock.mockResolvedValue(token)
})

async function openBox() {
  const user = userEvent.setup()
  render(<UserManagement />)
  await waitFor(() => expect(screen.getByText('nightly-sync')).toBeInTheDocument())
  const row = screen.getByRole('button', { name: /Renew/ })
  expect(row).toHaveAttribute('title', 'Pick how long this token runs from today. The token itself does not change.')
  expect(row.getAttribute('title')).not.toMatch(/another 90 days/)
  await user.click(row)
  const dialog = await screen.findByRole('dialog')
  return { user, dialog }
}

describe('LO-30 Users page: Renew asks first', () => {
  it('the hint uses the word token', () => {
    expect(renewButtonHint('token')).toBe('Pick how long this token runs from today. The token itself does not change.')
  })

  it('the box names the token, says what happens, and offers the four choices with 90 picked', async () => {
    const { dialog } = await openBox()
    expect(within(dialog).getByText('Renew "nightly-sync"?')).toBeInTheDocument()
    expect(within(dialog).getByText(renewConfirmText('token'))).toBeInTheDocument()
    expect(
      within(dialog).getByText('The token stays the same, so everything that uses it keeps working. Pick how long it runs from today.'),
    ).toBeInTheDocument()
    const select = within(dialog).getByLabelText('Runs for') as HTMLSelectElement
    expect(Array.from(select.options).map((o) => o.textContent)).toEqual([
      '30 days',
      '90 days (default)',
      '180 days',
      '365 days',
    ])
    expect(select.value).toBe('90')
    expect(renewMock).not.toHaveBeenCalled()
  })

  it('the picked length is what is sent, and the line after says it', async () => {
    const { user, dialog } = await openBox()
    await user.selectOptions(within(dialog).getByLabelText('Runs for'), '30')
    await user.click(within(dialog).getByRole('button', { name: 'Renew' }))
    await waitFor(() => expect(renewMock).toHaveBeenCalledWith('nightly-sync', 30))
    expect(
      await screen.findByText('"nightly-sync" now runs for 30 days from today. The token itself did not change.'),
    ).toBeInTheDocument()
    // The old line said 90 more days, whatever was picked.
    expect(screen.queryByText(/now runs for another/)).not.toBeInTheDocument()
    expect(screen.queryByText(/The token value did not change/)).not.toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('the default is 90 days', async () => {
    const { user, dialog } = await openBox()
    await user.click(within(dialog).getByRole('button', { name: 'Renew' }))
    await waitFor(() => expect(renewMock).toHaveBeenCalledWith('nightly-sync', 90))
  })

  it('Cancel renews nothing', async () => {
    const { user, dialog } = await openBox()
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(renewMock).not.toHaveBeenCalled()
    expect(screen.queryByText(/now runs for/)).not.toBeInTheDocument()
  })

  it('a refused renew shows the reason and no success line', async () => {
    renewMock.mockRejectedValue(new Error('token not found'))
    const { user, dialog } = await openBox()
    await user.click(within(dialog).getByRole('button', { name: 'Renew' }))
    expect(await screen.findByText('token not found')).toBeInTheDocument()
    expect(screen.queryByText(/now runs for/)).not.toBeInTheDocument()
  })
})
