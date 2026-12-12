// The ArgoCD Namespace box. An empty box stays empty all the way to the
// server, so "leave empty to use the server's setting" is true. Pinned by
// exact text in src/lib/__tests__/argocdNamespace.test.ts.
export const ARGOCD_NAMESPACE_PLACEHOLDER = 'argocd'
export const ARGOCD_NAMESPACE_HELP =
  "The namespace ArgoCD runs in. Leave empty to use the server's setting (argocd unless it was changed)."

// What the form sends for the namespace: what was typed, trimmed, or empty.
export function argocdNamespaceToSend(typed: string | undefined): string {
  return (typed ?? '').trim()
}
