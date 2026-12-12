import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { ConnectionErrorBanner } from '@/components/ConnectionErrorBanner'
import type { RepoStatusReason } from '@/services/api'

// Review findings r1, M10 — the banner had zero tests before this. One
// assertion per reason it handles: the heading it renders, whether the
// "Review and repair" button appears (only for the engine-app case, per
// H1: a couldn't-check reason like argocd_forbidden must NOT offer repair),
// and that the non-repair action always points at Settings → Connection.
function renderBanner(reason?: RepoStatusReason, onOpenRepair = vi.fn()) {
  return render(
    <MemoryRouter>
      <ConnectionErrorBanner reason={reason} onOpenRepair={onOpenRepair} />
    </MemoryRouter>,
  )
}

describe('ConnectionErrorBanner', () => {
  it('git_rate_limited — says the Git host is limiting Sharko; not a connection, TLS or certificate problem; no Settings link', () => {
    const { container } = renderBanner('git_rate_limited')
    expect(screen.getByText("Your Git host is limiting Sharko's requests right now.")).toBeInTheDocument()
    expect(
      screen.getByText(
        'GitHub, or the Git host you use, says Sharko has asked too often. Nothing is broken, and nothing in Settings needs changing. It clears by itself. Try again in a moment.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /settings/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /review and repair/i })).not.toBeInTheDocument()
    const text = container.textContent ?? ''
    expect(text).not.toMatch(/TLS|certificate|can't reach your Git connection/i)
  })


  it('no_connection — heading matches "no connection configured", not a failed reach attempt (L17)', () => {
    renderBanner('no_connection')
    expect(screen.getByText('No Git connection is set up.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /review and repair/i })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: /settings/i })).toHaveAttribute('href', '/settings?section=connections')
  })

  it('connection_error — heading names the Git connection problem', () => {
    renderBanner('connection_error')
    expect(screen.getByText("Sharko can't reach your Git connection right now.")).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /review and repair/i })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: /settings/i })).toHaveAttribute('href', '/settings?section=connections')
  })

  it('not_bootstrapped — falls through to the default engine-app heading with a repair button', () => {
    // "not_bootstrapped" only ever reaches the banner via
    // shouldShowConnectionErrorBanner's initialized-but-unhealthy branch in
    // practice, but bannerContent's default arm must handle any reason
    // it doesn't special-case without crashing or mislabeling it as a
    // connection problem.
    renderBanner('not_bootstrapped' as RepoStatusReason)
    expect(screen.getByText("There's an issue with Sharko's engine app.")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /review and repair/i })).toBeInTheDocument()
  })

  it('bootstrap_unreachable — heading names ArgoCD not the repo, no repair button', () => {
    renderBanner('bootstrap_unreachable')
    expect(screen.getByText("ArgoCD can't reach your Git repo right now.")).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /review and repair/i })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: /settings/i })).toHaveAttribute('href', '/settings?section=connections')
  })

  it('bootstrap_degraded — the ONE reason with a repair button (Sharko actually found the engine app broken)', () => {
    renderBanner('bootstrap_degraded')
    expect(screen.getByText("There's an issue with Sharko's engine app.")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /review and repair/i })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /settings/i })).not.toBeInTheDocument()
  })

  it('argocd_auth_failed — heading names the rejected credential, no repair button', () => {
    renderBanner('argocd_auth_failed')
    // LO-58: the same words every page uses for a refused token.
    expect(screen.getByText("ArgoCD refused Sharko's token.")).toBeInTheDocument()
    expect(screen.queryByText("Sharko's ArgoCD credential is no longer valid.")).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /review and repair/i })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: /settings/i })).toHaveAttribute('href', '/settings?section=connections')
  })

  it('argocd_auth_failed — body has no raw status code (ep3 fix 12)', () => {
    renderBanner('argocd_auth_failed')
    expect(
      screen.getByText(
        'The token may have expired, or someone deleted it in ArgoCD. Until you replace it in Settings → Connection, anything that comes from ArgoCD shows as unknown or not checked.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText(/ArgoCD rejected the token Sharko uses/)).not.toBeInTheDocument()
    expect(screen.queryByText(/\(401\)/)).not.toBeInTheDocument()
  })

  it('a closed banner comes back when the problem changes (ep3 fix 18)', () => {
    const { rerender } = render(
      <MemoryRouter>
        <ConnectionErrorBanner reason="argocd_unreachable" />
      </MemoryRouter>,
    )
    fireEvent.click(screen.getByLabelText('Dismiss'))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    rerender(
      <MemoryRouter>
        <ConnectionErrorBanner reason="connection_error" />
      </MemoryRouter>,
    )
    expect(screen.getByRole('alert')).toBeInTheDocument()
  })

  it('argocd_unreachable — heading says Sharko could not reach ArgoCD, no repair button', () => {
    renderBanner('argocd_unreachable')
    expect(screen.getByText("Sharko got no usable answer from ArgoCD right now.")).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /review and repair/i })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: /settings/i })).toHaveAttribute('href', '/settings?section=connections')
  })

  // H1 — a 403 means the token is valid but lacks permission. Sharko never
  // got to check the engine app, so this must be a couldn't-check message
  // with NO repair button (repairing the engine app is not the fix for a
  // permissions problem).
  it('argocd_forbidden — heading names the refused permission, NO repair button', () => {
    renderBanner('argocd_forbidden')
    expect(
      screen.getByText("ArgoCD refused Sharko's token permission to read applications."),
    ).toBeInTheDocument()
    // I2: one name for the Settings item, the one the page uses.
    expect(
      screen.getByText(
        "The token is valid but lacks permission to check the engine app, so Sharko can't confirm whether it's healthy. Grant the token permission, or replace it, in Settings → Connection.",
      ),
    ).toBeInTheDocument()
    expect(document.body.textContent).not.toContain('Settings → Connections')
    expect(screen.queryByRole('button', { name: /review and repair/i })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: /settings/i })).toHaveAttribute('href', '/settings?section=connections')
  })

  it('clicking "Review and repair" calls onOpenRepair (engine-app case only)', () => {
    const onOpenRepair = vi.fn()
    renderBanner('bootstrap_degraded', onOpenRepair)
    screen.getByRole('button', { name: /review and repair/i }).click()
    expect(onOpenRepair).toHaveBeenCalledTimes(1)
  })

  it('L18 — the Settings link uses a non-external icon, not ExternalLink', () => {
    const { container } = renderBanner('argocd_unreachable')
    const link = screen.getByRole('link', { name: /settings/i })
    // lucide's ExternalLink renders a distinctive box+arrow path; simplest
    // stable check is that no element carries the external-link-specific
    // class lucide assigns, and the link still renders an svg icon.
    expect(container.querySelector('.lucide-external-link')).not.toBeInTheDocument()
    expect(link.querySelector('svg')).toBeInTheDocument()
  })

  it('LO-55: the settings link says "Settings → Connection" (singular), never "Connections"', () => {
    renderBanner('no_connection')
    const link = screen.getByRole('link', { name: /settings/i })
    expect(link.textContent).toBe('Open Settings → Connection')
    expect(link.textContent).not.toMatch(/Connections/)
  })
})

describe('ConnectionErrorBanner — saved Git connection that does not work', () => {
  it('git_auth_failed says the host did not accept the token, with no TLS words', () => {
    renderBanner('git_auth_failed')
    expect(screen.getByText("Your Git host did not accept Sharko's Git token.")).toBeInTheDocument()
    expect(screen.getByText('The token may have expired or been deleted. Replace it in Settings → Connection.')).toBeInTheDocument()
    expect(screen.queryByText(/TLS|certificate/i)).not.toBeInTheDocument()
    expect(screen.queryByText('No Git connection is set up.')).not.toBeInTheDocument()
  })

  it('git_unreachable says the host does not answer, with no TLS words', () => {
    renderBanner('git_unreachable')
    expect(screen.getByText("Sharko can't reach your Git host right now.")).toBeInTheDocument()
    expect(screen.getByText('Check the repository address in Settings → Connection, and that the Git host is up.')).toBeInTheDocument()
    expect(screen.queryByText(/TLS|certificate/i)).not.toBeInTheDocument()
  })

  it('git_error guesses no cause', () => {
    renderBanner('git_error')
    expect(screen.getByText("Sharko couldn't read your Git repository.")).toBeInTheDocument()
    expect(screen.queryByText(/TLS|certificate/i)).not.toBeInTheDocument()
  })

  it('connection_error keeps the TLS words', () => {
    renderBanner('connection_error')
    expect(screen.getByText(/TLS or certificate problem/)).toBeInTheDocument()
  })
})
