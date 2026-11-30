import { createContext, useContext, useEffect, useRef } from 'react'

/**
 * LO-58: one shared "ArgoCD refused Sharko's token" state for every page.
 *
 * Before, each page found out on its own poll (the top banner every 15
 * seconds, the Clusters rows every 30), so the rows followed the banner up
 * to 30 seconds late, both ways, and each page said it in its own words.
 * Now App.tsx holds the one state (from the repo status it already reads
 * for the banner), every page reads it from here, a page that sees it flip
 * loads its own data again at once, and every page says the same sentence.
 */

/** The banner's first line. */
export const ARGOCD_TOKEN_REFUSED_HEADING = "ArgoCD refused Sharko's token."

/** The one line every page shows while ArgoCD refuses Sharko's token. */
export const ARGOCD_TOKEN_REFUSED_NOTE =
  "ArgoCD refused Sharko's token, so Sharko cannot read ArgoCD right now. Anything that comes from ArgoCD shows as unknown or not checked until you replace the token in Settings → Connection."

export interface ArgoCDAccess {
  /** True while ArgoCD refuses Sharko's token (401 or 403). */
  tokenRefused: boolean
  /** Ask for the shared state again now, for a page that saw ArgoCD answer differently. */
  recheck: () => void
}

const ArgoCDAccessContext = createContext<ArgoCDAccess>({ tokenRefused: false, recheck: () => {} })

export const ArgoCDAccessProvider = ArgoCDAccessContext.Provider

export function useArgoCDAccess(): ArgoCDAccess {
  return useContext(ArgoCDAccessContext)
}

/** The repo status reasons that mean ArgoCD refused Sharko's token. */
export function isArgoCDTokenRefusedReason(reason?: string | null): boolean {
  return reason === 'argocd_auth_failed' || reason === 'argocd_forbidden'
}

/**
 * Calls onChange each time the shared state flips, never on the first
 * render. A page passes its own reload here, so its rows change at the same
 * time as the banner instead of on its next poll.
 */
export function useOnArgoCDTokenRefusedChange(onChange: () => void): void {
  const { tokenRefused } = useArgoCDAccess()
  const previous = useRef(tokenRefused)
  const latest = useRef(onChange)
  useEffect(() => {
    latest.current = onChange
  }, [onChange])
  useEffect(() => {
    if (previous.current === tokenRefused) return
    previous.current = tokenRefused
    latest.current()
  }, [tokenRefused])
}
