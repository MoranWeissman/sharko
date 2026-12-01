/**
 * LO-58: one shared "ArgoCD refused Sharko's token" state and one sentence.
 */
import { describe, it, expect, vi } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { render, screen, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { ArgoCDTokenRefusedNote } from '@/components/ArgoCDTokenRefusedNote'
import {
  ArgoCDAccessProvider,
  ARGOCD_TOKEN_REFUSED_HEADING,
  ARGOCD_TOKEN_REFUSED_NOTE,
  isArgoCDTokenRefusedReason,
  useOnArgoCDTokenRefusedChange,
} from '@/hooks/useArgoCDAccess'

describe('the shared refused-token state (LO-58)', () => {
  it('pins the exact words', () => {
    expect(ARGOCD_TOKEN_REFUSED_HEADING).toBe("ArgoCD refused Sharko's token.")
    expect(ARGOCD_TOKEN_REFUSED_NOTE).toBe(
      "ArgoCD refused Sharko's token, so Sharko cannot read ArgoCD right now. Anything that comes from ArgoCD shows as unknown or not checked until you replace the token in Settings → Connection.",
    )
    expect(ARGOCD_TOKEN_REFUSED_NOTE).not.toContain("Sharko's login")
    expect(ARGOCD_TOKEN_REFUSED_NOTE).not.toContain('Settings → Connections')
  })

  it('a 401 and a 403 both count as a refused token; nothing else does', () => {
    expect(isArgoCDTokenRefusedReason('argocd_auth_failed')).toBe(true)
    expect(isArgoCDTokenRefusedReason('argocd_forbidden')).toBe(true)
    expect(isArgoCDTokenRefusedReason('argocd_unreachable')).toBe(false)
    expect(isArgoCDTokenRefusedReason('connection_error')).toBe(false)
    expect(isArgoCDTokenRefusedReason(undefined)).toBe(false)
  })

  it('the note shows the sentence only while the token is refused', () => {
    const { rerender } = render(
      <ArgoCDAccessProvider value={{ tokenRefused: true, recheck: vi.fn() }}>
        <ArgoCDTokenRefusedNote />
      </ArgoCDAccessProvider>,
    )
    expect(screen.getByTestId('argocd-token-refused-note').textContent).toBe(ARGOCD_TOKEN_REFUSED_NOTE)
    rerender(
      <ArgoCDAccessProvider value={{ tokenRefused: false, recheck: vi.fn() }}>
        <ArgoCDTokenRefusedNote />
      </ArgoCDAccessProvider>,
    )
    expect(screen.queryByTestId('argocd-token-refused-note')).toBeNull()
  })

  it('the note shows nothing outside the app (no provider)', () => {
    render(<ArgoCDTokenRefusedNote />)
    expect(screen.queryByTestId('argocd-token-refused-note')).toBeNull()
  })

  it('a page hears each flip at once, both ways, and not on its first render', () => {
    const onChange = vi.fn()
    let refused = false
    const wrapper = ({ children }: { children: ReactNode }) => (
      <ArgoCDAccessProvider value={{ tokenRefused: refused, recheck: vi.fn() }}>{children}</ArgoCDAccessProvider>
    )
    const { rerender } = renderHook(() => useOnArgoCDTokenRefusedChange(onChange), { wrapper })
    expect(onChange).not.toHaveBeenCalled()
    refused = true
    rerender()
    expect(onChange).toHaveBeenCalledTimes(1)
    rerender()
    expect(onChange).toHaveBeenCalledTimes(1)
    refused = false
    rerender()
    expect(onChange).toHaveBeenCalledTimes(2)
  })

  it('every page that shows ArgoCD-side marks carries the shared note', () => {
    for (const file of ['SystemView.tsx', 'ManagedSecrets.tsx', 'ConnectionReconciliationView.tsx', 'ClustersOverview.tsx']) {
      const src = readFileSync(resolve(__dirname, '../../views', file), 'utf8')
      expect(src, file).toContain('<ArgoCDTokenRefusedNote')
    }
  })
})
