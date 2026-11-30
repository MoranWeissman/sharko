/**
 * LO-36 and LO-67 on the pull request list.
 *
 *   - LO-36: a take over keeps the adopt-cluster operation code. The server
 *     sends `takeover: true`; the badge must say "Take ownership of cluster", never
 *     "Adopt cluster".
 *   - LO-67: a pull request whose finish gave up gets a clear mark, on the
 *     Pending tab and on the Merged tab.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, within, fireEvent } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { PullRequestsPanel } from '@/components/PullRequestsPanel'
import * as api from '@/services/api'
import type { TrackedPR } from '@/services/models'
import { PR_GAVE_UP_HINT, PR_GAVE_UP_LABEL, PR_TAKEOVER_LABEL } from '@/lib/prRef'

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

function trackedPR(overrides: Partial<TrackedPR>): TrackedPR {
  return {
    pr_id: 1,
    pr_url: 'https://git.example.test/org/repo/pull/1',
    pr_branch: 'sharko/test',
    pr_title: 'Test PR',
    operation: 'addon-add',
    user: 'admin',
    source: 'api',
    created_at: new Date().toISOString(),
    last_status: 'open',
    last_polled_at: new Date().toISOString(),
    ...overrides,
  }
}

function renderPanel() {
  return render(
    <MemoryRouter>
      <PullRequestsPanel />
    </MemoryRouter>,
  )
}

function rowOf(title: RegExp): HTMLElement {
  const link = screen.getByText(title)
  const row = link.closest('tr')
  if (!row) throw new Error('no row for ' + title)
  return row as HTMLElement
}

describe('PullRequestsPanel take over label and gave-up mark (LO-36, LO-67)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('pins the exact words', () => {
    expect(PR_TAKEOVER_LABEL).toBe('Take ownership of cluster')
    // UI-4: the page calls this action "Take ownership" everywhere.
    expect(PR_TAKEOVER_LABEL).not.toMatch(/take over/i)
    expect(PR_GAVE_UP_LABEL).toBe('Not finished')
    expect(PR_GAVE_UP_HINT).toBe(
      'The work Sharko does after this pull request kept failing, so Sharko stopped trying. Finish it by hand.',
    )
  })

  it('a take ownership reads "Take ownership of cluster", an adopt still reads "Adopt cluster"', async () => {
    vi.mocked(api.fetchTrackedPRs).mockResolvedValue({
      prs: [
        trackedPR({ pr_id: 11, operation: 'adopt-cluster', takeover: true, pr_title: 'sharko: take over cluster prod-eu' }),
        trackedPR({ pr_id: 12, operation: 'adopt-cluster', pr_title: 'sharko: adopt cluster prod-us' }),
      ],
    })
    renderPanel()
    await waitFor(() => expect(screen.getByText(/take over cluster prod-eu/)).toBeInTheDocument())

    const takeoverRow = rowOf(/take over cluster prod-eu/)
    expect(within(takeoverRow).getByText('Take ownership of cluster')).toBeInTheDocument()
    expect(within(takeoverRow).queryByText('Take over cluster')).not.toBeInTheDocument()
    expect(within(takeoverRow).queryByText('Adopt cluster')).not.toBeInTheDocument()

    const adoptRow = rowOf(/adopt cluster prod-us/)
    expect(within(adoptRow).getByText('Adopt cluster')).toBeInTheDocument()
    expect(within(adoptRow).queryByText('Take ownership of cluster')).not.toBeInTheDocument()
  })

  it('a pending row whose finish gave up shows the "Not finished" mark; others do not', async () => {
    vi.mocked(api.fetchTrackedPRs).mockResolvedValue({
      prs: [
        trackedPR({ pr_id: 21, operation: 'register-cluster', pr_title: 'sharko: register cluster gave-up-one', last_status: 'merged', finish_gave_up: true }),
        trackedPR({ pr_id: 22, operation: 'register-cluster', pr_title: 'sharko: register cluster fine-one' }),
      ],
    })
    renderPanel()
    await waitFor(() => expect(screen.getByText(/gave-up-one/)).toBeInTheDocument())

    const mark = within(rowOf(/gave-up-one/)).getByTestId('pr-gave-up')
    expect(mark).toHaveAttribute('title', PR_GAVE_UP_HINT)
    expect(mark.textContent).toBe(`${PR_GAVE_UP_LABEL}: ${PR_GAVE_UP_HINT}`)
    expect(within(rowOf(/fine-one/)).queryByTestId('pr-gave-up')).not.toBeInTheDocument()
  })

  it('a merged row whose finish gave up shows the "Not finished" mark; others do not', async () => {
    vi.mocked(api.fetchTrackedPRs).mockResolvedValue({ prs: [] })
    vi.mocked(api.fetchMergedPRs).mockResolvedValue({
      prs: [
        {
          pr_id: 31,
          pr_url: 'https://git.example.test/org/repo/pull/31',
          pr_branch: 'sharko/register-gave-up-two',
          pr_title: 'sharko: register cluster gave-up-two',
          merged_at: new Date().toISOString(),
          author: 'admin',
          finish_gave_up: true,
        },
        {
          pr_id: 32,
          pr_url: 'https://git.example.test/org/repo/pull/32',
          pr_branch: 'sharko/register-fine-two',
          pr_title: 'sharko: register cluster fine-two',
          merged_at: new Date().toISOString(),
          author: 'admin',
        },
      ],
      limit: 100,
    })
    renderPanel()
    await waitFor(() => {
      expect(screen.getByRole('tab', { name: 'Merged' })).toHaveAttribute('aria-selected', 'true')
    })
    await waitFor(() => expect(screen.getByText(/gave-up-two/)).toBeInTheDocument())

    const mark = within(rowOf(/gave-up-two/)).getByTestId('pr-gave-up')
    expect(mark).toHaveAttribute('title', PR_GAVE_UP_HINT)
    expect(mark.textContent).toContain(PR_GAVE_UP_LABEL)
    expect(within(rowOf(/fine-two/)).queryByTestId('pr-gave-up')).not.toBeInTheDocument()
  })
  it('a merged take over is filed under Clusters by its typed field, not by reading its title (LO-36)', async () => {
    vi.mocked(api.fetchTrackedPRs).mockResolvedValue({ prs: [] })
    const merged: Array<Record<string, unknown>> = [
      {
        pr_id: 41,
        pr_url: 'https://git.example.test/org/repo/pull/41',
        pr_branch: 'sharko/takeover-legacy',
        // A title that names nothing a title match would know: only the field can file it.
        pr_title: 'sharko: legacy-eu handover',
        merged_at: new Date().toISOString(),
        author: 'admin',
        takeover: true,
      },
    ]
    for (let i = 0; i < 11; i++) {
      merged.push({
        pr_id: 400 + i,
        pr_url: `https://git.example.test/org/repo/pull/${400 + i}`,
        pr_branch: `sharko/example-${i}`,
        pr_title: `sharko: add addon datadog-${i}`,
        merged_at: new Date().toISOString(),
        author: 'admin',
      })
    }
    vi.mocked(api.fetchMergedPRs).mockResolvedValue({ prs: merged as never, limit: 100 })
    renderPanel()
    await waitFor(() => {
      expect(screen.getByRole('tab', { name: 'Merged' })).toHaveAttribute('aria-selected', 'true')
    })
    fireEvent.click(await screen.findByRole('button', { name: 'Clusters' }))
    await waitFor(() => {
      expect(screen.getByText(/legacy-eu handover/)).toBeInTheDocument()
      expect(screen.queryByText(/add addon datadog/)).not.toBeInTheDocument()
    })
  })
})
