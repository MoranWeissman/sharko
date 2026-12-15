import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { MarketplaceBrowseTab } from '@/components/MarketplaceBrowseTab'
import { MarketplaceFilters } from '@/components/MarketplaceFilters'
import type { CatalogEntry } from '@/services/models'

// The server checks the catalog's signatures in the background after it
// starts (v4.2.1). Until that ends, an entry with verified=false may simply
// not have been checked yet, so the "Signed only" row must not show a count
// as if it were final. These tests pin that note by its exact words.

function entry(name: string, verified: boolean): CatalogEntry {
  return {
    name,
    description: `${name} addon.`,
    chart: name,
    repo: 'https://charts.example.com',
    default_namespace: name,
    maintainers: ['m'],
    license: 'Apache-2.0',
    category: 'security',
    curated_by: ['cncf-graduated'],
    security_score: 8.2,
    security_tier: 'Strong',
    verified,
  }
}

const listMock = vi.fn()

vi.mock('@/services/api', () => ({
  fetchTrackedPRs: vi.fn().mockResolvedValue({ prs: [] }),
  api: {
    listCuratedCatalog: () => listMock(),
    getAddonCatalog: vi.fn().mockResolvedValue({ addons: [] }),
    getCatalogFreshness: vi.fn().mockResolvedValue({ enabled: false, addons_checked: 0 }),
    refreshCatalogFreshness: vi.fn().mockResolvedValue({ message: '' }),
  },
}))

const emptyFilters = {
  q: '',
  categories: [],
  curatedBy: [],
  licenses: [],
  scoreTier: 'any' as const,
  signedOnly: false,
}

describe('MarketplaceFilters — signatures still being checked', () => {
  it('shows "checking signatures" instead of a count while the check runs', () => {
    render(
      <MarketplaceFilters
        value={emptyFilters}
        onChange={() => {}}
        availableLicenses={['Apache-2.0']}
        catalogEntries={[entry('a', true), entry('b', false)]}
        signaturesChecking
      />,
    )
    const note = screen.getByTestId('f-signed-only-note')
    expect(note.textContent).toBe('checking signatures')
    expect(note).toHaveAttribute('role', 'status')
    // The checkbox itself still works.
    expect(screen.getByRole('checkbox', { name: 'Signed only' })).toBeInTheDocument()
  })

  it('shows the count, and no note, once the check is done', () => {
    render(
      <MarketplaceFilters
        value={emptyFilters}
        onChange={() => {}}
        availableLicenses={['Apache-2.0']}
        catalogEntries={[entry('a', true), entry('b', true), entry('c', false)]}
      />,
    )
    expect(screen.queryByTestId('f-signed-only-note')).not.toBeInTheDocument()
    expect(screen.queryByText('checking signatures')).not.toBeInTheDocument()
    const row = screen.getByRole('checkbox', { name: 'Signed only' }).closest('label')
    expect(row?.textContent).toContain('2')
  })
})

describe('MarketplaceBrowseTab — reads the list again until the check ends', () => {
  beforeEach(() => {
    listMock.mockReset()
    vi.useFakeTimers({ shouldAdvanceTime: true })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('shows the note, then the final count after the next read', async () => {
    listMock
      .mockResolvedValueOnce({
        addons: [entry('alpha', false), entry('beta', false)],
        total: 2,
        signatures_checking: true,
      })
      .mockResolvedValue({
        addons: [entry('alpha', true), entry('beta', false)],
        total: 2,
        signatures_checking: false,
      })

    render(
      <MemoryRouter initialEntries={['/']}>
        <MarketplaceBrowseTab />
      </MemoryRouter>,
    )

    await waitFor(() => {
      expect(screen.getByTestId('f-signed-only-note').textContent).toBe('checking signatures')
    })
    expect(listMock).toHaveBeenCalledTimes(1)

    // The re-read timer is set by an effect after the note shows. Wait until
    // it exists, so the step below can never run before it is set.
    await waitFor(() => {
      expect(vi.getTimerCount()).toBeGreaterThan(0)
    })

    // Run the 10 s timer and everything it starts (the second read and the
    // state updates that follow it) inside one awaited step, then wait for
    // the second read itself instead of guessing how long it takes.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000)
    })
    await waitFor(() => {
      expect(listMock).toHaveBeenCalledTimes(2)
    })
    expect(await screen.findByRole('checkbox', { name: 'Signed only' })).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.queryByTestId('f-signed-only-note')).not.toBeInTheDocument()
    })
    const row = screen.getByRole('checkbox', { name: 'Signed only' }).closest('label')
    expect(row?.textContent).toContain('1')

    // Done checking: no more reads.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000)
    })
    expect(listMock).toHaveBeenCalledTimes(2)
  })

  it('never shows the note when the server is not checking', async () => {
    listMock.mockResolvedValue({ addons: [entry('alpha', true)], total: 1, signatures_checking: false })
    render(
      <MemoryRouter initialEntries={['/']}>
        <MarketplaceBrowseTab />
      </MemoryRouter>,
    )
    await waitFor(() => {
      expect(screen.getByRole('checkbox', { name: 'Signed only' })).toBeInTheDocument()
    })
    expect(screen.queryByTestId('f-signed-only-note')).not.toBeInTheDocument()
    await act(async () => {
      vi.advanceTimersByTime(30_000)
    })
    expect(listMock).toHaveBeenCalledTimes(1)
  })
})
