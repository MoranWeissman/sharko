import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  AIConfigSection,
  ONLY_ADMIN_CHANGES_AI,
  DISABLE_AI_TITLE,
  DISABLE_AI_TEXT,
  KEY_WORKS_NO_CREDIT_NOTE,
} from '@/views/settings/AIConfigSection'

/*
 * Walk C4 (AI assistant):
 *  - a viewer saw Test, Disable, Edit and the Annotate switch, which always
 *    failed for them;
 *  - Disable deleted the saved key with one click and no question;
 *  - a valid key on an account with no credit (402) could never be saved,
 *    because Save stayed greyed after the Test.
 */
const getAIConfigMock = vi.fn()
const saveAIConfigMock = vi.fn()
const testAIConfigMock = vi.fn()

vi.mock('@/services/api', () => ({
  api: {
    getAIConfig: () => getAIConfigMock(),
    testAI: vi.fn(),
    testAIConfig: (...args: unknown[]) => testAIConfigMock(...args),
    saveAIConfig: (...args: unknown[]) => saveAIConfigMock(...args),
  },
}))

const saved = {
  current_provider: 'gemini',
  available_providers: [{ id: 'gemini', name: 'Gemini (Google)', configured: true, model: 'gemini-2.5-flash' }],
  annotate_on_seed: true,
  has_api_key: true,
}
const notConfigured = { current_provider: '', available_providers: [], annotate_on_seed: false, has_api_key: false }

describe('AIConfigSection — walk C4', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    saveAIConfigMock.mockResolvedValue({ status: 'ok' })
  })

  it('a user who is not an admin sees the settings read-only, with no admin buttons', async () => {
    getAIConfigMock.mockResolvedValue(saved)
    render(<AIConfigSection canChange={false} />)
    await waitFor(() => expect(screen.getByText('Using Gemini (Google) — gemini-2.5-flash')).toBeInTheDocument())

    for (const name of ['Test', 'Disable', 'Edit', 'Configure']) {
      expect(screen.queryByRole('button', { name })).not.toBeInTheDocument()
    }
    expect(screen.getByText(ONLY_ADMIN_CHANGES_AI)).toBeInTheDocument()
    // The switch still shows its state, but cannot be flipped.
    const sw = screen.getByRole('switch')
    expect(sw).toHaveAttribute('aria-checked', 'true')
    expect(sw).toBeDisabled()
  })

  it('an admin still gets every button', async () => {
    getAIConfigMock.mockResolvedValue(saved)
    render(<AIConfigSection canChange />)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Disable' })).toBeInTheDocument())
    expect(screen.getByRole('button', { name: 'Test' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Edit/ })).toBeInTheDocument()
    expect(screen.getByRole('switch')).not.toBeDisabled()
  })

  it('Disable asks first and says it deletes the key; Cancel changes nothing', async () => {
    expect(DISABLE_AI_TITLE).toBe('Turn off AI and delete the saved API key?')
    expect(DISABLE_AI_TEXT).toContain('the saved API key is deleted')
    getAIConfigMock.mockResolvedValue(saved)
    const user = userEvent.setup()
    render(<AIConfigSection />)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Disable' })).toBeInTheDocument())

    await user.click(screen.getByRole('button', { name: 'Disable' }))
    expect(await screen.findByText(DISABLE_AI_TITLE)).toBeInTheDocument()
    expect(saveAIConfigMock).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(saveAIConfigMock).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', { name: 'Disable' }))
    await user.click(await screen.findByRole('button', { name: 'Disable and delete key' }))
    await waitFor(() => expect(saveAIConfigMock).toHaveBeenCalledWith({ provider: 'none' }))
  })

  it('a key the provider took on an account with no credit can be saved, with the sentence and a note', async () => {
    getAIConfigMock.mockResolvedValue(notConfigured)
    const said = 'gemini returned 402: the provider took the API key, but the account has no credit left. Add credit or billing at the provider.'
    testAIConfigMock.mockResolvedValue({ status: 'error', message: said, key_accepted: true })
    const user = userEvent.setup()
    render(<AIConfigSection />)
    await user.click(await screen.findByRole('button', { name: /Configure/ }))
    await user.type(screen.getByPlaceholderText('AIzaSy...'), 'AIzaRealKey')

    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    await user.click(screen.getByRole('button', { name: /Test AI/ }))

    expect(await screen.findByText(said)).toBeInTheDocument()
    expect(screen.getByText(KEY_WORKS_NO_CREDIT_NOTE)).toBeInTheDocument()
    await waitFor(() => expect(save).not.toBeDisabled())
    await user.click(save)
    await waitFor(() => expect(saveAIConfigMock).toHaveBeenCalledTimes(1))
  })

  it('a refused key keeps Save greyed', async () => {
    getAIConfigMock.mockResolvedValue(notConfigured)
    testAIConfigMock.mockResolvedValue({ status: 'error', message: 'gemini returned 400: the provider refused the API key.' })
    const user = userEvent.setup()
    render(<AIConfigSection />)
    await user.click(await screen.findByRole('button', { name: /Configure/ }))
    await user.type(screen.getByPlaceholderText('AIzaSy...'), 'AIzaWrong')
    await user.click(screen.getByRole('button', { name: /Test AI/ }))

    expect(await screen.findByText(/the provider refused the API key/)).toBeInTheDocument()
    expect(screen.queryByText(KEY_WORKS_NO_CREDIT_NOTE)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  })
})
