// sourceScan.test.ts — the two primitives are tested on their own, so a
// change to them cannot hide behind the guards that use them (LO-120).
import { describe, expect, it } from 'vitest'
import { LITERAL, stripComments } from './sourceScan'

describe('stripComments', () => {
  it('removes a line comment and a block comment, keeps string literals', () => {
    const src = "const a = 'keep // this'\n// gone\n/* gone too */ const b = \"and this\""
    const out = stripComments(src)
    expect(out).toContain("'keep // this'")
    expect(out).toContain('"and this"')
    expect(out).not.toContain('gone')
  })

  it('does not take an apostrophe in JSX text for the start of a string', () => {
    // The apostrophe in "can't" used to open a "string" that ran on into the
    // next line, so the comment under it was kept.
    const src = [
      "<p>Sharko can't read it.</p>",
      '// a comment that must be removed',
      'const b = "a real literal"',
    ].join('\n')
    const out = stripComments(src)
    expect(out).not.toContain('a comment that must be removed')
    expect(out).toContain('"a real literal"')
    expect(out).toContain("can't read it")
  })

  it('handles a possessive apostrophe and a contraction on the same line', () => {
    const src = "<p>the users' keys, and it's fine</p>\n// removed comment\nconst c = `kept template`"
    const out = stripComments(src)
    expect(out).not.toContain('removed comment')
    expect(out).toContain('`kept template`')
  })

  it('still opens a string after an operator or a bracket', () => {
    const src = "x = 'it''s'\nf('// not a comment')\ng(['// still not'])"
    const out = stripComments(src)
    expect(out).toContain("'// not a comment'")
    expect(out).toContain("'// still not'")
  })
})

describe('LITERAL', () => {
  it('finds the three kinds of long string literal and not an apostrophe in text', () => {
    const src = "const a = 'single one'\nconst b = \"double one\"\nconst c = `tick one`\n<p>can't and don't</p>"
    const found = [...src.matchAll(LITERAL)].map((m) => m[1] ?? m[2] ?? m[3])
    expect(found).toEqual(['single one', 'double one', 'tick one'])
  })
})
