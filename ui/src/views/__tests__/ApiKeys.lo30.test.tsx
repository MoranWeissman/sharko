/**
 * Leftover LO-30: Renew on an API key ran at once, with no "are you sure"
 * and no choice of how long. It now opens a confirm box with a choice of
 * 30, 90 (default), 180 or 365 days, counted from today.
 */
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { APIToken } from '@/services/models'
import { ApiKeys } from '@/views/ApiKeys'
import {
  renewButtonHint,
  renewConfirmText,
  renewConfirmTitle,
  renewedNotice,
} from '@/components/RenewKeyChoice'

const listMock = vi.fn()
const renewMock = vi.fn()

vi.mock('@/services/api', () => ({
  listTokens: () => listMock(),
  createToken: vi.fn(),
  renewToken: (name: string, days?: number) => renewMock(name, days),
  revokeToken: vi.fn(),
}))

const key: APIToken = {
  name: 'ci-deploy',
  role: 'operator',
  created_at: '2026-07-01T10:00:00Z',
  expires_at: '2026-09-29T10:00:00Z',
  status: 'active',
  expired: false,
  expiring_soon: false,
}

beforeEach(() => {
  listMock.mockReset()
  renewMock.mockReset()
  listMock.mockResolvedValue([key])
  renewMock.mockResolvedValue(key)
})

describe('LO-30 the sentences', () => {
  it('pins the exact words', () => {
    expect(renewConfirmTitle('ci-deploy')).toBe('Renew "ci-deploy"?')
    expect(renewConfirmText('key')).toBe(
      'The key stays the same, so everything that uses it keeps working. Pick how long it runs from today.',
    )
    expect(renewConfirmText('token')).toBe(
      'The token stays the same, so everything that uses it keeps working. Pick how long it runs from today.',
    )
    expect(renewedNotice('ci-deploy', 180, 'key')).toBe(
      '"ci-deploy" now runs for 180 days from today. The key itself did not change.',
    )
    expect(renewButtonHint('key')).toBe('Pick how long this key runs from today. The key itself does not change.')
    // The old words said 90 more days was the only choice.
    for (const s of [renewedNotice('x', 90, 'key'), renewButtonHint('key')]) {
      expect(s).not.toMatch(/another 90 days|now runs for another/)
    }
  })
})

describe('LO-30 Renew asks first', () => {
  async function openBox() {
    const user = userEvent.setup()
    render(<ApiKeys />)
    await waitFor(() => expect(screen.getByText('ci-deploy')).toBeInTheDocument())
    const row = screen.getByRole('button', { name: /Renew/ })
    expect(row).toHaveAttribute('title', renewButtonHint('key'))
    await user.click(row)
    const dialog = await screen.findByRole('dialog')
    return { user, dialog }
  }

  it('the box names the key, says what happens, and offers the four choices with 90 picked', async () => {
    const { dialog } = await openBox()
    expect(within(dialog).getByText('Renew "ci-deploy"?')).toBeInTheDocument()
    expect(within(dialog).getByText(renewConfirmText('key'))).toBeInTheDocument()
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
    await user.selectOptions(within(dialog).getByLabelText('Runs for'), '365')
    await user.click(within(dialog).getByRole('button', { name: 'Renew' }))
    await waitFor(() => expect(renewMock).toHaveBeenCalledWith('ci-deploy', 365))
    expect(
      await screen.findByText('"ci-deploy" now runs for 365 days from today. The key itself did not change.'),
    ).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('Cancel renews nothing', async () => {
    const { user, dialog } = await openBox()
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(renewMock).not.toHaveBeenCalled()
    expect(screen.queryByText(/now runs for/)).not.toBeInTheDocument()
  })

  it('a refused renew shows the reason and no success line', async () => {
    renewMock.mockRejectedValue(new Error('renewing somebody else’s key needs an admin'))
    const { user, dialog } = await openBox()
    await user.click(within(dialog).getByRole('button', { name: 'Renew' }))
    expect(await screen.findByText('renewing somebody else’s key needs an admin')).toBeInTheDocument()
    expect(screen.queryByText(/now runs for/)).not.toBeInTheDocument()
  })
})
