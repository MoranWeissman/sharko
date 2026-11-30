import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { ErrorDetail } from '../ErrorDetail'
import { ApiError } from '@/services/api'

// LO-73: sentences tell the person the server log for "this request id" has
// the detail, so the id must be on screen.
describe('ErrorDetail request id', () => {
  it('shows the request id the server sent', () => {
    const err = new ApiError(500, { error: 'Internal Server Error', request_id: 'req-abc123' }, 'x')
    render(<ErrorDetail error={err} />)
    expect(screen.getByTestId('error-request-id').textContent).toBe('Request id: req-abc123')
  })
  it('shows nothing when the server sent none', () => {
    render(<ErrorDetail error={new ApiError(400, { error: 'bad input' }, 'x')} />)
    expect(screen.queryByTestId('error-request-id')).toBeNull()
  })
})
