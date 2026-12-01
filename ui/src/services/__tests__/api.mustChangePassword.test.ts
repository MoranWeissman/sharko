import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { ApiError, unadoptCluster } from '../api'
import { subscribeToMustChangePassword } from '@/lib/authStorage'

/*
 * Leftover LO-24. When the server refuses a call because the user must pick
 * a new password first (403, code must_change_password), api.ts tells the
 * auth provider, which then shows the screen for it. Any other refusal does
 * not.
 */
function mockResponse(status: number, body: unknown): Response {
  return { status, ok: false, statusText: 'Forbidden', json: async () => body } as Response
}

describe('api.ts — must pick a new password (LO-24)', () => {
  let heard: number
  let stop: () => void
  beforeEach(() => {
    localStorage.setItem('sharko-auth-token', 'test-token')
    heard = 0
    stop = subscribeToMustChangePassword(() => {
      heard++
    })
  })
  afterEach(() => {
    stop()
    vi.restoreAllMocks()
    localStorage.removeItem('sharko-auth-token')
  })

  it('a 403 with code must_change_password brings the screen up', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      mockResponse(403, { error: 'You must pick a new password first.', code: 'must_change_password' }),
    )
    await expect(unadoptCluster('c1')).rejects.toBeInstanceOf(ApiError)
    expect(heard).toBe(1)
  })

  it('a 403 for any other reason does not', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(mockResponse(403, { error: 'admin only', code: 'forbidden' }))
    await expect(unadoptCluster('c1')).rejects.toBeInstanceOf(ApiError)
    expect(heard).toBe(0)
  })

  it('the same code with another status does not', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(mockResponse(400, { error: 'x', code: 'must_change_password' }))
    await expect(unadoptCluster('c1')).rejects.toBeInstanceOf(ApiError)
    expect(heard).toBe(0)
  })
})
