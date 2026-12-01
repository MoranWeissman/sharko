/**
 * Leftover LO-29: a personal Git token was saved without checking that it
 * works, and nothing was shown after the save. Save now runs the same test
 * as the Test button and shows its answer.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import {
  MyAccountSection,
  personalTokenSavedOkMessage,
  personalTokenSavedTestFailedMessage,
} from '@/views/settings/MyAccountSection'
import { api } from '@/services/api'

const conn = vi.hoisted(() => ({ provider: 'github' as string | null }))

vi.mock('@/hooks/useConnections', () => ({
  useConnectionsOptional: () => ({
    connections: [{ name: 'main', git_provider: conn.provider }],
    activeConnection: 'main',
    loading: false,
    error: null,
    setActiveConnection: vi.fn(),
    refreshConnections: vi.fn(),
  }),
}))

vi.mock('@/services/api', () => ({
  api: {
    getMe: vi.fn(),
    setMyGitHubToken: vi.fn(),
    clearMyGitHubToken: vi.fn(),
    testMyGitHubToken: vi.fn(),
  },
}))

const mocked = api as unknown as {
  getMe: ReturnType<typeof vi.fn>
  setMyGitHubToken: ReturnType<typeof vi.fn>
  testMyGitHubToken: ReturnType<typeof vi.fn>
}

beforeEach(() => {
  conn.provider = 'github'
  vi.clearAllMocks()
  mocked.getMe.mockResolvedValue({ username: 'carol', has_github_token: false })
  mocked.setMyGitHubToken.mockResolvedValue({ status: 'saved', has_github_token: true })
})

async function typeAndSave(value: string) {
  render(<MyAccountSection />)
  const input = await screen.findByLabelText('Add token')
  fireEvent.change(input, { target: { value } })
  fireEvent.click(screen.getByRole('button', { name: /Save token/ }))
}

describe('LO-29 the sentences', () => {
  it('pins the exact words', () => {
    expect(personalTokenSavedOkMessage('octocat', 'GitHub')).toBe('Token saved. Token valid (GitHub login: octocat)')
    expect(personalTokenSavedOkMessage(undefined, 'Gitea')).toBe(
      'Token saved. Token works: it can read the GitOps repo on Gitea',
    )
    expect(personalTokenSavedTestFailedMessage('token validation failed: bad credentials')).toBe(
      'Token saved, but the test failed: token validation failed: bad credentials',
    )
  })
})

describe('LO-29 save runs the test', () => {
  it('a token that works: saved, tested once, and the answer shows', async () => {
    mocked.testMyGitHubToken.mockResolvedValue({ status: 'ok', github_login: 'octocat' })
    await typeAndSave('ghp_example')
    expect(await screen.findByText('Token saved. Token valid (GitHub login: octocat)')).toBeInTheDocument()
    expect(mocked.setMyGitHubToken).toHaveBeenCalledWith('ghp_example')
    expect(mocked.testMyGitHubToken).toHaveBeenCalledTimes(1)
    // The test runs after the save, never before it.
    expect(mocked.setMyGitHubToken.mock.invocationCallOrder[0]).toBeLessThan(
      mocked.testMyGitHubToken.mock.invocationCallOrder[0],
    )
  })

  it('a token that does not work: the answer says it is saved and why the test failed', async () => {
    mocked.testMyGitHubToken.mockRejectedValue(new Error('token validation failed: bad credentials'))
    await typeAndSave('ghp_wrong')
    expect(
      await screen.findByText('Token saved, but the test failed: token validation failed: bad credentials'),
    ).toBeInTheDocument()
    expect(screen.queryByText(/Token valid/)).not.toBeInTheDocument()
  })

  it('on another Git host the answer names that host', async () => {
    conn.provider = 'gitea'
    mocked.testMyGitHubToken.mockResolvedValue({ status: 'ok', git_provider: 'gitea' })
    await typeAndSave('gitea-token')
    expect(await screen.findByText('Token saved. Token works: it can read the GitOps repo on Gitea')).toBeInTheDocument()
  })

  it('a save that fails does not run the test', async () => {
    mocked.setMyGitHubToken.mockRejectedValue(new Error('encryption key not configured'))
    await typeAndSave('ghp_example')
    expect(await screen.findByText('encryption key not configured')).toBeInTheDocument()
    await waitFor(() => expect(mocked.testMyGitHubToken).not.toHaveBeenCalled())
    expect(screen.queryByText(/Token saved/)).not.toBeInTheDocument()
  })
})
