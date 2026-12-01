import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { DetailNavPanel } from '@/components/DetailNavPanel'

// CT-15: in dark mode the left menu box stayed light blue with grey labels.

function renderPanel() {
  return render(
    <MemoryRouter>
      <DetailNavPanel
        sections={[{ items: [{ key: 'a', label: 'Alpha', badge: 3 }, { key: 'b', label: 'Beta' }] }]}
        activeKey="a"
        onSelect={() => {}}
      />
    </MemoryRouter>,
  )
}

describe('DetailNavPanel dark mode', () => {
  it('the box gets a dark background and ring; light colours stay', () => {
    const { container } = renderPanel()
    const box = container.firstElementChild as HTMLElement
    expect(box.className).toContain('dark:bg-gray-800')
    expect(box.className).toContain('dark:ring-gray-700')
    expect(box.className).toContain('bg-[#e0f0ff]')
    expect(box.className).toContain('ring-[#6aade0]')
  })

  it('labels are light in dark mode, not the old grey', () => {
    renderPanel()
    const normal = screen.getByRole('button', { name: /Beta/ })
    expect(normal.className).toContain('dark:text-gray-200')
    expect(normal.className).toContain('dark:hover:bg-gray-700')
    expect(normal.className).not.toContain('dark:text-gray-400')
    const active = screen.getByRole('button', { name: /Alpha/ })
    expect(active.className).toContain('dark:text-white')
    expect(active.className).toContain('dark:bg-gray-700')
    const badge = screen.getByText('3')
    expect(badge.className).toContain('dark:text-gray-200')
    expect(badge.className).not.toContain('dark:text-gray-400')
  })
})
