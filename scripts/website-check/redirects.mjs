#!/usr/bin/env node
// Redirect check for the docs move (sharko.readthedocs.io -> docs.sharko.dev).
//
// Reads every sharko.readthedocs.io link found in a Git tag (default v4.2.1,
// through `git grep` on the tag), asks for each one, and requires:
//   1. at least one redirect (a 301 or 302 style answer),
//   2. the last page is on docs.sharko.dev, at the same path as the old link,
//   3. the last answer is 200.
// The bare site root may land on / or /en/latest/ (Read the Docs picks one).
//
// Plain Node 18 or newer. No packages. Run from anywhere inside the repo:
//   node scripts/website-check/redirects.mjs [--tag v4.2.1] [--list]
// --list only prints the links and does no network calls.
// Exit code: 0 all pass, 1 at least one link fails, 2 the check could not run.
//
// It cannot pass until the domain works; before that it must fail, clearly.

import { execFileSync } from 'node:child_process'

const OLD_HOST = 'sharko.readthedocs.io'
const NEW_HOST = 'docs.sharko.dev'
const MAX_HOPS = 6
const TIMEOUT_MS = 20000

const args = process.argv.slice(2)
const tagAt = args.indexOf('--tag')
const TAG = tagAt >= 0 ? args[tagAt + 1] : 'v4.2.1'
const LIST_ONLY = args.includes('--list')
const SELF_TEST = args.includes('--self-test')
if (!TAG) {
  console.error('--tag needs a value, for example --tag v4.2.1')
  process.exit(2)
}

// Pulls every old-host URL out of one line of text. A URL stops at a character
// that cannot end a URL in markdown or code: ] ) ( " ' ` < > or whitespace,
// and a trailing . , ; : * is dropped. Returns the URLs in order, no cleanup of
// template strings or fragments (findOldLinks does that).
const URL_RE = new RegExp(`https?://${OLD_HOST.replace(/\./g, '\\.')}[^\\s\\]\\)\\("'\`<>]*`, 'g')
function extractUrls(line) {
  return (line.match(URL_RE) || []).map((m) => m.replace(/[.,;:*]+$/, ''))
}

function selfTest() {
  const cases = [
    ['markdown link with a URL as its text',
      '[https://sharko.readthedocs.io/en/latest/release-notes/](https://sharko.readthedocs.io/en/latest/release-notes/)',
      ['https://sharko.readthedocs.io/en/latest/release-notes/', 'https://sharko.readthedocs.io/en/latest/release-notes/']],
    ['URL in backticks', 'see `https://sharko.readthedocs.io/en/latest/a/` now',
      ['https://sharko.readthedocs.io/en/latest/a/']],
    ['URL followed by a full stop', 'Read https://sharko.readthedocs.io/en/latest/b/.',
      ['https://sharko.readthedocs.io/en/latest/b/']],
    ['URL inside a Go string', 'const u = "https://sharko.readthedocs.io/en/latest/c/#x"',
      ['https://sharko.readthedocs.io/en/latest/c/#x']],
  ]
  let bad = 0
  for (const [name, line, want] of cases) {
    const got = extractUrls(line)
    const same = JSON.stringify(got) === JSON.stringify(want)
    if (!same) bad++
    console.log(`${same ? 'ok  ' : 'FAIL'} ${name}${same ? '' : `\n     wanted ${JSON.stringify(want)}\n     got    ${JSON.stringify(got)}`}`)
  }
  console.log(`\n${cases.length - bad} ok, ${bad} failed`)
  process.exit(bad ? 1 : 0)
}
if (SELF_TEST) selfTest()

function findOldLinks() {
  let out
  try {
    out = execFileSync('git', ['grep', '-h', '-o', '-E', `https?://${OLD_HOST.replace(/\./g, '\\.')}[^[:space:]]*`, TAG], {
      encoding: 'utf8',
      maxBuffer: 64 * 1024 * 1024,
    })
  } catch (e) {
    // git grep exits 1 when nothing matches, and other codes for real errors.
    if (e.status === 1) return []
    console.error(`could not read tag ${TAG} with git grep: ${e.stderr || e.message}`)
    process.exit(2)
  }
  const urls = new Set()
  for (const raw of out.split('\n').flatMap(extractUrls)) {
    // A link built from a template string (${...}) is not a real address.
    // (The one such link, migrate-inline-credentials, also appears written out in full.)
    if (raw.includes('$') || raw.includes('%7B')) continue
    let u
    try {
      u = new URL(raw)
    } catch {
      continue
    }
    u.hash = '' // a #fragment is never sent to the server
    urls.add(u.toString())
  }
  return [...urls].sort()
}

async function get(url) {
  const ctl = new AbortController()
  const timer = setTimeout(() => ctl.abort(), TIMEOUT_MS)
  try {
    return await fetch(url, { redirect: 'manual', signal: ctl.signal, headers: { 'user-agent': 'sharko-redirect-check' } })
  } finally {
    clearTimeout(timer)
  }
}

// Returns an empty string when the link is fine, else one plain sentence.
async function check(oldUrl) {
  const oldPath = new URL(oldUrl).pathname
  let current = oldUrl
  let hops = 0
  let res
  try {
    for (;;) {
      res = await get(current)
      if (res.status >= 300 && res.status < 400 && res.headers.get('location')) {
        if (++hops > MAX_HOPS) return `more than ${MAX_HOPS} redirects in a row`
        current = new URL(res.headers.get('location'), current).toString()
        continue
      }
      break
    }
  } catch (e) {
    return `request failed: ${e.name === 'AbortError' ? 'no answer in ' + TIMEOUT_MS / 1000 + ' seconds' : e.cause?.code || e.message}`
  }
  if (hops === 0) return `no redirect (answered ${res.status} straight from ${OLD_HOST})`
  const end = new URL(current)
  if (end.host !== NEW_HOST) return `redirects to ${end.host}, not ${NEW_HOST} (${current})`
  const samePath = end.pathname === oldPath || (oldPath === '/' && end.pathname === '/en/latest/')
  if (!samePath) return `redirects to a different path: ${end.pathname} (wanted ${oldPath})`
  if (res.status !== 200) return `ends at ${current} with status ${res.status}, not 200`
  return ''
}

const links = findOldLinks()
if (links.length === 0) {
  console.error(`found no ${OLD_HOST} links in tag ${TAG}; the check would pass by looking at nothing, so it stops here`)
  process.exit(2)
}
console.log(`${links.length} ${OLD_HOST} links found in tag ${TAG}`)
if (LIST_ONLY) {
  for (const l of links) console.log(l)
  process.exit(0)
}

let failed = 0
for (const link of links) {
  const problem = await check(link)
  if (problem) {
    failed++
    console.log(`FAIL ${link}\n     ${problem}`)
  } else {
    console.log(`ok   ${link}`)
  }
}
console.log(`\n${links.length - failed} ok, ${failed} failed`)
process.exit(failed ? 1 : 0)
