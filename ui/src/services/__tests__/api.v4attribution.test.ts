import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { enableAddonV4, disableAddonV4 } from '../api'

/**
 * F8: turning an add-on on or off now goes through the same Git attribution
 * path as a catalog edit. With no personal Git token the server wraps the
 * answer as {result, attribution_warning}. The pull request link must not
 * be lost, and the warning must reach the caller.
 */

const TOKEN_KEY = 'sharko-auth-token'

function mockResponse(status: number, body: unknown): Response {
  return {
    status,
    ok: status >= 200 && status < 300,
    statusText: 'OK',
    json: async () => body,
  } as Response
}

describe('enableAddonV4 / disableAddonV4 read the attribution envelope', () => {
  beforeEach(() => {
    localStorage.setItem(TOKEN_KEY, 'test-token')
    vi.restoreAllMocks()
  })
  afterEach(() => {
    localStorage.removeItem(TOKEN_KEY)
  })

  const wrapped = {
    result: { pr_url: 'https://git.example/pr/28', pr_id: 28, merged: false },
    attribution_warning: 'no_per_user_pat',
  }

  it('enableAddonV4 flattens a wrapped answer', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(mockResponse(200, wrapped))
    const res = await enableAddonV4('spoke-1', 'podinfo', { yes: true })
    expect(res.pr_url).toBe('https://git.example/pr/28')
    expect(res.pr_id).toBe(28)
    expect(res.attribution_warning).toBe('no_per_user_pat')
  })

  it('disableAddonV4 flattens a wrapped answer', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(mockResponse(200, wrapped))
    const res = await disableAddonV4('spoke-1', 'podinfo', { yes: true })
    expect(res.pr_url).toBe('https://git.example/pr/28')
    expect(res.attribution_warning).toBe('no_per_user_pat')
  })

  it('a plain answer (personal token) is unchanged', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      mockResponse(200, { pr_url: 'https://git.example/pr/29', merged: true }),
    )
    const res = await enableAddonV4('spoke-1', 'podinfo', { yes: true })
    expect(res.pr_url).toBe('https://git.example/pr/29')
    expect(res.merged).toBe(true)
    expect(res.attribution_warning).toBeUndefined()
  })
})
