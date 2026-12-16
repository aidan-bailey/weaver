import { describe, it, expect } from 'vitest'
import { SCREEN_PICK, composeScreen, isFullDocument, pickFromMessage } from './screenFrame'
import { HELPER_JS } from './screenFrameAssets'

const HELPER_TAG = `<script>${HELPER_JS}</script>`
const count = (s: string, sub: string) => s.split(sub).length - 1

describe('isFullDocument', () => {
  it('is true for a doctype or an html tag after whitespace, in any case', () => {
    expect(isFullDocument('  <!DOCTYPE html>')).toBe(true)
    expect(isFullDocument('<html>')).toBe(true)
    expect(isFullDocument('<HTML lang="en">')).toBe(true)
  })
  it('is false for a fragment and for a comment before the tag', () => {
    expect(isFullDocument('<h2>x</h2>')).toBe(false)
    expect(isFullDocument('<!-- c --><html>')).toBe(false)
  })
})

describe('composeScreen: a fragment', () => {
  const fragment = '<h2>Pick</h2><div class="options"><div class="option" data-choice="a" onclick="toggleSelect(this)">A</div></div>'
  const page = composeScreen(fragment, 'light')

  it('holds the fragment once inside #frame-content under div.main', () => {
    expect(count(page, fragment)).toBe(1)
    expect(page).toMatch(/<div class="main">\s*<div id="frame-content">\s*<h2>Pick/)
  })
  it('carries the frame rules and the helper', () => {
    for (const rule of ['.options {', '.option {', '.cards {', '.card {', '.main { flex: 1; overflow-y: auto; }']) {
      expect(page).toContain(rule)
    }
    expect(page).toContain('toggleSelect')
    expect(count(page, HELPER_TAG)).toBe(1)
  })
  it('has no header, status or WebSocket', () => {
    expect(page).not.toContain('class="header"')
    expect(page).not.toContain('class="status"')
    expect(page).not.toContain('.header')
    expect(page).not.toContain('.status')
    expect(page).not.toContain('.brand')
    expect(page).not.toContain('WebSocket')
  })
  it('keeps $ patterns in the fragment byte for byte', () => {
    const tricky = '<p>$& $1 $` $$ $\' $<x></p>'
    const out = composeScreen(tricky, 'dark')
    expect(count(out, tricky)).toBe(1)
  })
  it('hangs the dark variables off the html class, not the media query', () => {
    expect(page).not.toContain('prefers-color-scheme')
    expect(page).toContain('html.weaver-dark {')
  })
  it('sets the dark colour scheme under the dark class only, so native controls follow the theme', () => {
    expect(count(page, 'color-scheme: dark')).toBe(1)
    expect(page).toMatch(/html\.weaver-dark \{\s*color-scheme: dark;/)
  })
  it('puts the helper in the head, where an unclosed tag in the fragment cannot swallow it', () => {
    for (const open of ['<script>var x = 1', '<style>p {', '<textarea>', '<!-- note']) {
      const out = composeScreen(`<p>x</p>${open}`, 'light')
      expect(out.indexOf(HELPER_TAG)).toBeGreaterThan(-1)
      expect(out.indexOf(HELPER_TAG)).toBeLessThan(out.indexOf('</head>'))
      expect(out.indexOf(HELPER_TAG)).toBeLessThan(out.indexOf(open))
    }
  })
  it('gives the html element the dark class only for the dark theme', () => {
    expect(composeScreen(fragment, 'dark')).toMatch(/<html class="weaver-dark">/)
    expect(page).toMatch(/<html>/)
    expect(page).not.toMatch(/<html[^>]*weaver-dark/)
  })
})

describe('composeScreen: a full document', () => {
  it('puts the helper once just before </body> and changes nothing else', () => {
    const doc = '<!DOCTYPE html><html><head><title>t</title></head><body><p>$& hi</p></body></html>'
    const out = composeScreen(doc, 'dark')
    expect(out).toBe(doc.replace('</body>', () => HELPER_TAG + '</body>'))
    expect(count(out, HELPER_TAG)).toBe(1)
  })
  it('matches </BODY> without regard to case', () => {
    const doc = '<html><body>x</BODY></html>'
    expect(composeScreen(doc, 'light')).toBe(`<html><body>x${HELPER_TAG}</BODY></html>`)
  })
  it('uses the last </body>, not one inside a script', () => {
    const doc = '<html><body><script>var s = "</body>"</script>x</body></html>'
    expect(composeScreen(doc, 'light')).toBe(`<html><body><script>var s = "</body>"</script>x${HELPER_TAG}</body></html>`)
  })
  it('appends the helper to a document with no </body>', () => {
    const doc = '<html><p>no body end'
    expect(composeScreen(doc, 'light')).toBe(doc + HELPER_TAG)
  })
  it('does not add the dark class to a full document', () => {
    const doc = '<html><body>x</body></html>'
    expect(composeScreen(doc, 'dark')).not.toContain('weaver-dark')
  })
})

// The helper is Weaver's own constant (never page text), run here against stubbed window and document objects.
describe('the helper', () => {
  type Listener = (e: unknown) => void
  const run = () => {
    const posted: Array<{ msg: unknown; target: string }> = []
    const listeners: Listener[] = []
    const win: Record<string, unknown> = { parent: { postMessage: (msg: unknown, target: string) => posted.push({ msg, target }) } }
    const doc = { addEventListener: (_: string, fn: Listener) => listeners.push(fn) }
    new Function('window', 'document', HELPER_JS)(win, doc)
    return { posted, listeners, win }
  }
  const choiceEl = (dataset: Record<string, string>, text: string, id: string) => {
    const el = { dataset, textContent: text, id, closest: (sel: string) => (sel === '[data-choice]' ? el : null) }
    return el
  }

  it('posts a click on a data-choice element to the parent, for any origin', () => {
    const { posted, listeners } = run()
    listeners[0]({ target: choiceEl({ choice: 'b' }, '  Option B \n', 'opt-b') })
    expect(posted).toEqual([{ msg: { weaver: SCREEN_PICK, choice: 'b', text: 'Option B', id: 'opt-b' }, target: '*' }])
  })
  it('posts a null id when the element has none, and nothing for a click elsewhere', () => {
    const { posted, listeners } = run()
    listeners[0]({ target: choiceEl({ choice: 'c' }, 'C', '') })
    listeners[0]({ target: { closest: () => null } })
    expect(posted).toHaveLength(1)
    expect(posted[0].msg).toEqual({ weaver: SCREEN_PICK, choice: 'c', text: 'C', id: null })
  })
  it('posts brainstorm.choice(value) with no text and no id; send does nothing', () => {
    const { posted, win } = run()
    const bs = win.brainstorm as { choice: (v: string) => void; send: (e: unknown) => void }
    bs.choice('x')
    bs.send({ type: 'click' })
    expect(posted).toEqual([{ msg: { weaver: SCREEN_PICK, choice: 'x', text: '', id: null }, target: '*' }])
  })
})

describe('pickFromMessage', () => {
  const frame = { name: 'frame' }
  const good = { weaver: SCREEN_PICK, choice: 'a', text: 'A', id: null }

  it('reads a pick from the frame', () => {
    expect(pickFromMessage({ source: frame, data: good }, frame)).toEqual({ choice: 'a', text: 'A', id: null })
    expect(pickFromMessage({ source: frame, data: { ...good, id: 'x' } }, frame)).toEqual({ choice: 'a', text: 'A', id: 'x' })
  })
  it('is null for another source, or when there is no frame', () => {
    expect(pickFromMessage({ source: {}, data: good }, frame)).toBeNull()
    expect(pickFromMessage({ source: null, data: good }, null)).toBeNull()
  })
  it('is null for data that is not a pick', () => {
    const bad: unknown[] = [
      null, 'screen-pick', 5, { choice: 'a', text: 'A', id: null },
      { ...good, weaver: 'other' }, { ...good, choice: 1 }, { ...good, text: undefined },
      { ...good, id: 7 }, { ...good, id: undefined },
    ]
    for (const data of bad) expect(pickFromMessage({ source: frame, data }, frame)).toBeNull()
  })
  it('cuts choice and id to 100 characters and text to 200', () => {
    const p = pickFromMessage({ source: frame, data: { weaver: SCREEN_PICK, choice: 'c'.repeat(150), text: 't'.repeat(300), id: 'i'.repeat(150) } }, frame)
    expect(p?.choice).toHaveLength(100)
    expect(p?.text).toHaveLength(200)
    expect(p?.id).toHaveLength(100)
  })
  it('never splits a surrogate pair when it cuts', () => {
    const p = pickFromMessage({ source: frame, data: { ...good, choice: '😀'.repeat(150) } }, frame)
    expect(Array.from(p!.choice)).toHaveLength(100)
    expect(p!.choice).toBe('😀'.repeat(100))
  })
})
