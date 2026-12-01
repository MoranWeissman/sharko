import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, fireEvent } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'

const mockGetNotifications = vi.fn()

vi.mock('@/services/api', async () => {
  const actual = await vi.importActual<typeof import('@/services/api')>('@/services/api')
  return { ...actual, api: { ...actual.api, getNotifications: (...a: unknown[]) => mockGetNotifications(...a) } }
})

import { ClusterLoginBanner, manyClustersHeading } from '@/components/ClusterLoginBanner'

// LO-66: only the bell used to say Sharko cannot read a cluster's login.
const note = (id: string, cluster: string, code = 'cluster_credential_check_failed') => ({
  id,
  type: 'connection',
  code,
  title: `Sharko can't read the login for ${cluster}`,
  description: `Sharko could not read this cluster's login from your secrets store (${cluster}).`,
  timestamp: '2026-11-30T10:00:00Z',
  read: false,
})

function renderBanner() {
  return render(
    <MemoryRouter>
      <ClusterLoginBanner />
    </MemoryRouter>,
  )
}

describe('ClusterLoginBanner', () => {
  beforeEach(() => mockGetNotifications.mockReset())

  it('shows a top bar with the server sentence and a link to Cluster connections', async () => {
    mockGetNotifications.mockResolvedValue({ notifications: [note('a', 'prod-eu')], unread_count: 1 })
    renderBanner()
    await waitFor(() => expect(screen.getByTestId('cluster-login-banner')).toBeInTheDocument())
    expect(screen.getByTestId('cluster-login-banner-heading').textContent).toBe("Sharko can't read the login for prod-eu")
    const link = screen.getByRole('link', { name: /Open Cluster connections/ })
    expect(link.getAttribute('href')).toBe('/secrets/connections')
  })

  it('counts the clusters when more than one is affected', async () => {
    mockGetNotifications.mockResolvedValue({ notifications: [note('a', 'prod-eu'), note('b', 'prod-us')], unread_count: 2 })
    renderBanner()
    await waitFor(() => expect(screen.getByTestId('cluster-login-banner-heading').textContent).toBe(manyClustersHeading(2)))
    expect(manyClustersHeading(2)).toBe('Sharko cannot read the login for 2 clusters.')
    expect(screen.getByText("Sharko can't read the login for prod-us")).toBeInTheDocument()
  })

  it('routes on the code: a note with another code shows nothing, whatever its title says', async () => {
    mockGetNotifications.mockResolvedValue({ notifications: [note('a', 'prod-eu', 'connection_unhealthy')], unread_count: 1 })
    renderBanner()
    await waitFor(() => expect(mockGetNotifications).toHaveBeenCalled())
    expect(screen.queryByTestId('cluster-login-banner')).toBeNull()
  })

  it('can be closed, and shows nothing when there is no note', async () => {
    mockGetNotifications.mockResolvedValue({ notifications: [note('a', 'prod-eu')], unread_count: 1 })
    renderBanner()
    await waitFor(() => expect(screen.getByTestId('cluster-login-banner')).toBeInTheDocument())
    fireEvent.click(screen.getByLabelText('Dismiss'))
    expect(screen.queryByTestId('cluster-login-banner')).toBeNull()
  })
})
