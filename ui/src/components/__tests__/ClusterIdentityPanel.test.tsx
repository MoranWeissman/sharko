import { describe, it, expect } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { ClusterIdentityPanel, IDENTITY_ADMIN_ONLY_LINE } from '@/components/ClusterIdentityPanel'

// Fix 12: the identity panel spoke of a "hub" and "spokes", and of "IAM",
// to people who may run a single kind cluster. Plain words only.
describe('ClusterIdentityPanel wording', () => {
  const caps = { aws: { detected: false, method: 'none' }, hub_platform: 'unknown' }

  it('the heading says it is detected once, with no hub word', () => {
    render(<ClusterIdentityPanel capabilities={caps as never} loading={false} />)
    expect(screen.getByText('Detected once — applies to every cluster')).toBeInTheDocument()
    expect(screen.queryByText(/hub/i)).not.toBeInTheDocument()
  })

  it('the explanation says AWS role and EKS cluster, not IAM, hub or spoke', () => {
    render(<ClusterIdentityPanel capabilities={caps as never} loading={false} />)
    fireEvent.click(screen.getByRole('button', { name: /how identity-based access works/i }))
    const text = screen.getByTestId('identity-how-it-works').textContent ?? ''
    expect(text).toContain('Sharko runs with one AWS role. Every EKS cluster that opts in trusts that one role')
    expect(text).not.toMatch(/IAM|hub|spoke/)
  })

  it('says Sharko renews the short-lived token, and not that nothing is stored', () => {
    render(<ClusterIdentityPanel capabilities={caps as never} loading={false} />)
    fireEvent.click(screen.getByRole('button', { name: /how identity-based access works/i }))
    const text = screen.getByTestId('identity-how-it-works').textContent ?? ''
    expect(text).toContain('it makes a short-lived token and renews it before it runs out.')
    expect(text).not.toMatch(/on demand|nothing is stored/)
  })
})

// LO-23: the server leaves out identity_arn for anyone who is not an admin,
// because it holds the AWS account number. The panel then says Sharko has
// an AWS identity and that only an admin can see which one.
describe('ClusterIdentityPanel without the identity (not an admin)', () => {
  it('says only an admin can see which identity, and shows no empty code box', () => {
    const caps = { aws: { detected: true, method: 'irsa' }, hub_platform: 'eks' }
    render(<ClusterIdentityPanel capabilities={caps as never} loading={false} />)
    expect(screen.getByTestId('identity-admin-only').textContent).toBe(
      'Only an admin can see which AWS identity it is.',
    )
    expect(IDENTITY_ADMIN_ONLY_LINE).toBe('Only an admin can see which AWS identity it is.')
    const detected = screen.getByTestId('identity-detected').textContent ?? ''
    expect(detected).toContain('Sharko is running with an AWS identity (irsa).')
    expect(detected).not.toContain('identity: (')
    expect(screen.getByTestId('identity-detected').querySelector('code')).toBeNull()
  })

  it('an admin still sees the full identity and no admin-only line', () => {
    const caps = {
      aws: { detected: true, method: 'irsa', identity_arn: 'arn:aws:iam::000000000000:role/sharko-hub' },
      hub_platform: 'eks',
    }
    render(<ClusterIdentityPanel capabilities={caps as never} loading={false} />)
    expect(screen.getByText('arn:aws:iam::000000000000:role/sharko-hub')).toBeInTheDocument()
    expect(screen.queryByTestId('identity-admin-only')).not.toBeInTheDocument()
  })
})
