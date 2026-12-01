import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  SecretsProviderSection,
  DEFAULT_ROLE_LABEL,
  DEFAULT_ROLE_HELP,
  DEFAULT_ROLE_PLACEHOLDER,
} from '@/views/settings/SecretsProviderSection'

/*
 * LO-101: Settings had a field for the AWS region but none for the default
 * AWS role Sharko signs in to EKS clusters with. The server already kept one
 * (provider.role_arn). The field shows for AWS Secrets Manager only, shows the
 * saved role, sends a typed one, and can clear a saved one.
 */

const getProvidersMock = vi.fn()
const updateConnectionMock = vi.fn()

vi.mock('@/services/api', () => ({
  api: {
    getProviders: () => getProvidersMock(),
    updateConnection: (name: string, data: unknown) => updateConnectionMock(name, data),
    testProvider: vi.fn(),
    getClusters: vi.fn().mockResolvedValue({ clusters: [] }),
    getClustersPage: vi.fn().mockResolvedValue({ data: { clusters: [] }, total: 0 }),
  },
}))

vi.mock('@/components/ToastNotification', () => ({
  showToast: vi.fn(),
}))

const useConnectionsMock = vi.fn()
vi.mock('@/hooks/useConnections', () => ({
  useConnections: () => useConnectionsMock(),
}))

const ROLE = 'arn:aws:iam::111122223333:role/sharko-eks'

const baseConnection = {
  name: 'default',
  description: '',
  git_provider: 'github',
  git_repo_identifier: 'owner/repo',
  git_token_masked: '***',
  argocd_server_url: 'https://argocd.example.com',
  argocd_token_masked: '***',
  argocd_namespace: 'argocd',
  is_default: true,
  is_active: true,
}

function setup(provider?: { type: string; region?: string; role_arn?: string }) {
  const connections = [{ ...baseConnection, ...(provider ? { provider } : {}) }]
  useConnectionsMock.mockReturnValue({
    connections,
    activeConnection: 'default',
    loading: false,
    error: null,
    setActiveConnection: vi.fn(),
    refreshConnections: vi.fn(),
  })
}

type SavedBody = { provider?: { type: string; region?: string; role_arn?: string } }

async function save(user: ReturnType<typeof userEvent.setup>): Promise<SavedBody> {
  await user.click(screen.getByRole('button', { name: /Save Provider/i }))
  await waitFor(() => expect(updateConnectionMock).toHaveBeenCalledTimes(1))
  return updateConnectionMock.mock.calls[0][1] as SavedBody
}

describe('SecretsProviderSection: default AWS role (LO-101)', () => {
  beforeEach(() => {
    getProvidersMock.mockReset()
    getProvidersMock.mockResolvedValue({ configured_provider: null, available_types: [] })
    updateConnectionMock.mockReset()
    updateConnectionMock.mockResolvedValue({})
    useConnectionsMock.mockReset()
  })

  it('pins the words of the field', () => {
    expect(DEFAULT_ROLE_LABEL).toBe('Default AWS role (optional)')
    expect(DEFAULT_ROLE_HELP).toBe(
      'Sharko signs in to your EKS clusters with this role when a cluster has no role of its own.',
    )
    expect(DEFAULT_ROLE_PLACEHOLDER).toBe('e.g. arn:aws:iam::111122223333:role/sharko')
    // Info text in the user's words: no inner workings.
    for (const inner of ['STS', 'assume', 'role_arn', 'token']) {
      expect(DEFAULT_ROLE_HELP).not.toContain(inner)
    }
  })

  it('shows the saved role for AWS Secrets Manager, with its help line', async () => {
    setup({ type: 'aws-sm', region: 'eu-west-1', role_arn: ROLE })
    render(<SecretsProviderSection />)
    const field = await screen.findByLabelText(DEFAULT_ROLE_LABEL)
    await waitFor(() => expect(field).toHaveValue(ROLE))
    expect(screen.getByText(DEFAULT_ROLE_HELP)).toBeInTheDocument()
    expect(field).toHaveAttribute('placeholder', DEFAULT_ROLE_PLACEHOLDER)
  })

  it('is not shown for a backend that has no AWS role', async () => {
    setup({ type: 'k8s-secrets' })
    render(<SecretsProviderSection />)
    const selects = await screen.findAllByRole('combobox')
    await waitFor(() => expect((selects[0] as HTMLSelectElement).value).toBe('k8s-secrets'))
    expect(screen.queryByLabelText(DEFAULT_ROLE_LABEL)).not.toBeInTheDocument()
  })

  it('sends a typed role, without the spaces around it', async () => {
    setup({ type: 'aws-sm', region: 'eu-west-1' })
    const user = userEvent.setup()
    render(<SecretsProviderSection />)
    const field = await screen.findByLabelText(DEFAULT_ROLE_LABEL)
    await user.type(field, `  ${ROLE} `)
    const body = await save(user)
    expect(body.provider?.role_arn).toBe(ROLE)
  })

  it('clears a saved role when the field is emptied', async () => {
    setup({ type: 'aws-sm', region: 'eu-west-1', role_arn: ROLE })
    const user = userEvent.setup()
    render(<SecretsProviderSection />)
    const field = await screen.findByLabelText(DEFAULT_ROLE_LABEL)
    await waitFor(() => expect(field).toHaveValue(ROLE))
    await user.clear(field)
    const body = await save(user)
    // Sent, and empty: the server reads that as "no default role".
    expect(body.provider).toHaveProperty('role_arn', '')
  })

  it('sends no role key when there is none and none was saved', async () => {
    setup({ type: 'aws-sm', region: 'eu-west-1' })
    const user = userEvent.setup()
    render(<SecretsProviderSection />)
    await screen.findByLabelText(DEFAULT_ROLE_LABEL)
    const body = await save(user)
    expect(body.provider).not.toHaveProperty('role_arn')
  })

  it('does not send the role to a backend that has no AWS role', async () => {
    setup({ type: 'aws-sm', region: 'eu-west-1', role_arn: ROLE })
    const user = userEvent.setup()
    render(<SecretsProviderSection />)
    const selects = await screen.findAllByRole('combobox')
    await waitFor(() => expect((selects[0] as HTMLSelectElement).value).toBe('aws-sm'))
    await user.selectOptions(selects[0], 'k8s-secrets')
    expect(screen.queryByLabelText(DEFAULT_ROLE_LABEL)).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /Save Provider/i }))
    // Switching the backend asks first; confirm it.
    const confirm = await screen.findByRole('button', { name: /Switch backend/i }).catch(() => null)
    if (confirm) await user.click(confirm)
    await waitFor(() => expect(updateConnectionMock).toHaveBeenCalledTimes(1))
    const body = updateConnectionMock.mock.calls[0][1] as SavedBody
    expect(body.provider?.type).toBe('k8s-secrets')
    expect(body.provider).not.toHaveProperty('role_arn')
  })
})
