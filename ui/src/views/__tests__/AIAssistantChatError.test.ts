import { describe, it, expect } from 'vitest'
import { chatErrorText } from '@/views/AIAssistant'
import { ApiError } from '@/services/api'

describe('chatErrorText', () => {
  it('does not ask to try again when the provider refused (502)', () => {
    const err = new ApiError(502, { error: 'openai returned 402: the provider did not accept the request.' }, 'x')
    const text = chatErrorText(err)
    expect(text).toContain('openai returned 402')
    expect(text).not.toContain('try again')
  })
  it('keeps the advice for other failures', () => {
    expect(chatErrorText(new ApiError(500, { error: 'It broke' }, 'x'))).toBe(
      'Sorry, I encountered an error: It broke. Please try again.',
    )
    expect(chatErrorText(new Error('network'))).toContain('Please try again.')
  })
})
