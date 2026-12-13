import { type ClassValue, clsx } from "clsx"
import { twMerge } from "tailwind-merge"

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

// V2-cleanup-61.1 (E3a): PR `operation` is the raw canonical enum from the
// backend (see internal/prtracker/types.go Op* constants — e.g.
// "register-cluster", "addon-enable"). Turn the hyphenated enum into a
// plain, readable phrase instead of surfacing it verbatim in toasts.
export function prettyOperation(operation: string): string {
  return operation.replace(/-/g, ' ')
}

// Shared strict-semver compare (dashboard UX review 2026-08-01) — used by
// the Dashboard's Upgrades stat AND the version matrix's sort-first-what's-
// outdated ordering, so "is this newer" means the same thing in both
// places. Fails open (not-newer) on anything that doesn't parse as
// MAJOR.MINOR.PATCH, so a malformed version string never gets flagged as
// an available upgrade. Same parser AddonDetail.tsx's isDowngrade uses.
export function parseSemver(v: string): [number, number, number] | null {
  const trimmed = v.replace(/^v/, '').split('-')[0]
  const parts = trimmed.split('.').map(Number)
  if (parts.length < 3 || parts.some((n) => Number.isNaN(n))) return null
  return [parts[0], parts[1], parts[2]]
}

// compareChartVersions orders two chart versions the way the server does
// (internal/orchestrator compareChartVersions): a leading "v" and build
// metadata ("+...") are ignored, missing parts count as 0, and a
// pre-release ("1.2.0-rc.1") comes before the release ("1.2.0"). Two
// pre-releases of one version are ordered by their text, as on the server.
// Returns null when either version does not parse, so the caller can fail
// open.
export function compareChartVersions(a: string, b: string): number | null {
  const split = (v: string): { nums: number[]; suffix: string } | null => {
    let s = v.trim().replace(/^v/, '')
    let suffix = ''
    const i = s.search(/[-+]/)
    if (i >= 0) {
      if (s[i] === '-') {
        suffix = s.slice(i + 1)
        const j = suffix.indexOf('+')
        if (j >= 0) suffix = suffix.slice(0, j)
      }
      s = s.slice(0, i)
    }
    const parts = s.split('.')
    if (parts.length === 0 || parts.length > 3) return null
    const nums = [0, 0, 0]
    for (let k = 0; k < parts.length; k++) {
      if (!/^[0-9]+$/.test(parts[k])) return null
      nums[k] = Number(parts[k])
    }
    return { nums, suffix }
  }
  const x = split(a)
  const y = split(b)
  if (!x || !y) return null
  for (let k = 0; k < 3; k++) {
    if (x.nums[k] !== y.nums[k]) return x.nums[k] < y.nums[k] ? -1 : 1
  }
  if (x.suffix === y.suffix) return 0
  if (x.suffix === '') return 1
  if (y.suffix === '') return -1
  return x.suffix < y.suffix ? -1 : 1
}

export function isNewerVersion(current: string, candidate: string): boolean {
  const c = parseSemver(current)
  const n = parseSemver(candidate)
  if (!c || !n) return false
  if (n[0] !== c[0]) return n[0] > c[0]
  if (n[1] !== c[1]) return n[1] > c[1]
  return n[2] > c[2]
}
