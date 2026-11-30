import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { unregisterConsequences } from '../api'

// UI-3: the remove window's "Keep this cluster's connection in ArgoCD" box
// asks for the consequences of that removal (cleanup git), not of a full
// one.

function okResponse(body: unknown): Response {
  return { status: 200, ok: true, statusText: 'OK', json: async () => body } as Response
}

describe('unregisterConsequences', () => {
  beforeEach(() => {
    localStorage.setItem('sharko-auth-token', 'test-token')
    vi.restoreAllMocks()
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('asks about a full removal by default', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(okResponse({ consequences: [] }))
    await unregisterConsequences('prod-eu')
    expect(fetchSpy.mock.calls[0][0]).toBe('/api/v1/clusters/prod-eu/unregister/consequences')
  })

  it('asks about a removal that keeps the connection when the box is ticked', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(okResponse({ consequences: [] }))
    await unregisterConsequences('prod-eu', true)
    expect(fetchSpy.mock.calls[0][0]).toBe('/api/v1/clusters/prod-eu/unregister/consequences?cleanup=git')
  })
})
