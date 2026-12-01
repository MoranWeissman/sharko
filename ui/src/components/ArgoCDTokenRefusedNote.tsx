import { AlertTriangle } from 'lucide-react'
import { ARGOCD_TOKEN_REFUSED_NOTE, useArgoCDAccess } from '@/hooks/useArgoCDAccess'

/**
 * LO-58: the same line on every page while ArgoCD refuses Sharko's token,
 * so the "unknown" and "not checked" marks each page shows have one
 * reason, said one way. Shows nothing otherwise.
 */
export function ArgoCDTokenRefusedNote({ className = '' }: { className?: string }) {
  const { tokenRefused } = useArgoCDAccess()
  if (!tokenRefused) return null
  return (
    <p
      role="status"
      data-testid="argocd-token-refused-note"
      className={`flex items-start gap-1.5 text-sm text-amber-700 dark:text-amber-400 ${className}`}
    >
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
      <span>{ARGOCD_TOKEN_REFUSED_NOTE}</span>
    </p>
  )
}
