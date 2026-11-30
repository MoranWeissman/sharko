/**
 * SERVER-3 and I2-A: the "Not finished" mark has to show for what the server
 * really sends. The rows below are the handler's own answer for the default
 * list (fixtures/prs-default-list.json, written and kept in step by a Go
 * test), not rows typed by hand.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { PullRequestsPanel } from '@/components/PullRequestsPanel'
import { PendingPRsPanel } from '@/components/PendingPRsPanel'
import * as api from '@/services/api'
import fixture from './fixtures/prs-default-list.json'

vi.mock('@/services/api', async () => {
  return {
    fetchTrackedPRs: vi.fn(),
    fetchMergedPRs: vi.fn().mockResolvedValue({ prs: [], limit: 100 }),
    refreshPR: vi.fn().mockResolvedValue({ status: 'ok' }),
  }
})

vi.mock('@/hooks/useConnections', () => ({
  useConnectionsOptional: vi.fn().mockReturnValue(null),
}))

function rowOf(title: RegExp): HTMLElement {
  const row = screen.getByText(title).closest('tr')
  if (!row) throw new Error('no row for ' + title)
  return row as HTMLElement
}

describe('the default pull request list carries the "Not finished" mark (SERVER-3, I2-A)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('the fixture really holds a merged and a closed gave-up row', () => {
    const gaveUp = fixture.prs.filter((p: { finish_gave_up?: boolean }) => p.finish_gave_up)
    expect(gaveUp.map((p: { last_status: string }) => p.last_status).sort()).toEqual(['closed', 'merged'])
  })

  it('the Pending tab marks both gave-up rows and leaves the open one alone', async () => {
    vi.mocked(api.fetchTrackedPRs).mockResolvedValue(fixture as never)
    render(
      <MemoryRouter>
        <PullRequestsPanel />
      </MemoryRouter>,
    )
    await waitFor(() => expect(screen.getByText(/cluster gave-up-one/)).toBeInTheDocument())
    expect(within(rowOf(/cluster gave-up-one/)).getByTestId('pr-gave-up')).toBeInTheDocument()
    expect(within(rowOf(/cluster closed-one/)).getByTestId('pr-gave-up')).toBeInTheDocument()
    expect(within(rowOf(/cluster fine-one/)).queryByTestId('pr-gave-up')).not.toBeInTheDocument()
  })

  it('the cluster page list marks them too', async () => {
    vi.mocked(api.fetchTrackedPRs).mockResolvedValue(fixture as never)
    render(
      <MemoryRouter>
        <PendingPRsPanel cluster="gave-up-one" />
      </MemoryRouter>,
    )
    await waitFor(() => expect(screen.getAllByTestId('pr-gave-up').length).toBe(2))
    expect(within(rowOf(/cluster fine-one/)).queryByTestId('pr-gave-up')).not.toBeInTheDocument()
  })
})
