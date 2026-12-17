import { describe, expect, it } from 'vitest'

// Read with import.meta.glob, never an import statement (see sw.test.ts): a glob
// that matches nothing gives no source, which the first test catches.
const files = import.meta.glob<string>('../../public/manifest.webmanifest', {
  eager: true,
  query: '?raw',
  import: 'default',
})
const source = Object.values(files)[0] ?? ''

describe('the web app manifest', () => {
  it('reads the manifest file', () => {
    expect(source).not.toBe('')
  })

  it('names the app and where it starts', () => {
    const m = JSON.parse(source)
    expect(m).toMatchObject({
      name: 'Weaver',
      short_name: 'Weaver',
      id: '/',
      start_url: '/',
      scope: '/',
      display: 'standalone',
      background_color: '#f9fafb',
      theme_color: '#ffffff',
    })
  })

  it('lists the three icons', () => {
    const m = JSON.parse(source)
    expect(m.icons).toEqual([
      { src: '/icons/icon-192.png', sizes: '192x192', type: 'image/png', purpose: 'any' },
      { src: '/icons/icon-512.png', sizes: '512x512', type: 'image/png', purpose: 'any' },
      { src: '/icons/icon-maskable-512.png', sizes: '512x512', type: 'image/png', purpose: 'maskable' },
    ])
  })
})
