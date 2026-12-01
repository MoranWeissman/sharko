// I2: the Settings page has an item named "Connection" (Git and ArgoCD) and
// one named "Secrets Provider" (the secrets backend). Shipped browser code
// must point at them by those names only.
import { describe, it, expect } from 'vitest'
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, resolve } from 'node:path'

const SRC = resolve(__dirname, '..')

function shippedFiles(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) {
      if (name === '__tests__') continue
      shippedFiles(p, out)
    } else if (/\.(ts|tsx)$/.test(name) && !/\.test\.tsx?$/.test(name)) {
      out.push(p)
    }
  }
  return out
}

describe('Settings pointers use the names the Settings page shows (I2)', () => {
  it('the two item names are what the Settings page calls them', () => {
    const settings = readFileSync(join(SRC, 'views/Settings.tsx'), 'utf8')
    expect(settings).toContain("{ key: 'connections', label: 'Connection', icon: Plug }")
    expect(settings).toContain("{ key: 'secrets-provider', label: 'Secrets Provider', icon: Shield }")
  })

  it('no shipped file says an old name', () => {
    const files = shippedFiles(SRC)
    expect(files.length).toBeGreaterThan(100)
    const banned = [/Settings\s*→\s*Connections/, /Settings\s*->\s*Connections?\b/, /Settings, under /, /rejected Sharko's token/]
    const bad: string[] = []
    for (const f of files) {
      const text = readFileSync(f, 'utf8')
      for (const re of banned) if (re.test(text)) bad.push(`${f.slice(SRC.length)}  ${re}`)
    }
    expect(bad).toEqual([])
  })
})
