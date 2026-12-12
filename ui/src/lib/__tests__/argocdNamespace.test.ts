import { describe, expect, it } from 'vitest'
import {
  ARGOCD_NAMESPACE_HELP,
  ARGOCD_NAMESPACE_PLACEHOLDER,
  argocdNamespaceToSend,
} from '@/lib/argocdNamespace'

describe('ArgoCD Namespace box', () => {
  it('pins the help sentence', () => {
    expect(ARGOCD_NAMESPACE_HELP).toBe(
      "The namespace ArgoCD runs in. Leave empty to use the server's setting (argocd unless it was changed).",
    )
    expect(ARGOCD_NAMESPACE_PLACEHOLDER).toBe('argocd')
  })

  // The pair: the help promises "leave empty uses the server's setting", so
  // an empty box must send an empty namespace, never 'argocd'.
  it('help and behaviour agree: blank sends blank, typed sends typed', () => {
    expect(ARGOCD_NAMESPACE_HELP).toContain("Leave empty to use the server's setting")
    expect(argocdNamespaceToSend('')).toBe('')
    expect(argocdNamespaceToSend('   ')).toBe('')
    expect(argocdNamespaceToSend(undefined)).toBe('')
    expect(argocdNamespaceToSend(' argocd-gap ')).toBe('argocd-gap')
  })
})
