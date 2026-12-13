import { describe, expect, it } from 'vitest'
import { compareChartVersions } from '@/lib/utils'

// The same order as the server (internal/orchestrator compareChartVersions),
// so the UI asks for DOWNGRADE exactly when the server would refuse without it.
describe('compareChartVersions', () => {
  it.each([
    ['1.2.0', '1.2.0', 0],
    ['v1.2.0', '1.2.0', 0],
    ['1.2.0+build.5', '1.2.0', 0],
    ['1.2.0-rc.1', '1.2.0', -1],
    ['1.2.0', '1.2.0-rc.1', 1],
    ['1.2.0-rc.1', '1.2.0-rc.2', -1],
    ['1.10.0', '1.9.0', 1],
    ['1.2', '1.2.0', 0],
    ['0.9.0', '1.0.0', -1],
  ])('%s vs %s = %d', (a, b, want) => {
    expect(compareChartVersions(a, b)).toBe(want)
  })

  it('fails open on a version it cannot read', () => {
    expect(compareChartVersions('latest', '1.0.0')).toBeNull()
    expect(compareChartVersions('1.0.0', '1.x')).toBeNull()
  })
})
