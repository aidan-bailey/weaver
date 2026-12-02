import { describe, expect, it } from 'vitest'
import { inAppPath } from './assistantLinks'

const dev = 'http://localhost:5173'

describe('inAppPath', () => {
  it('keeps a link on the current origin in the app', () => {
    expect(inAppPath('http://localhost:5173/d/projects/TF/items/1?x=1#c', dev)).toBe('/d/projects/TF/items/1?x=1#c')
    expect(inAppPath('/d/projects/TF', dev)).toBe('/d/projects/TF')
  })

  it("opens a link on Weaver's configured web URL in the app, on the current origin", () => {
    expect(inAppPath('http://localhost:3000/d/projects/TF/items/141', dev, 'http://localhost:3000')).toBe('/d/projects/TF/items/141')
    expect(inAppPath('http://localhost:3000/d/projects/TF', dev, 'http://localhost:3000/')).toBe('/d/projects/TF')
  })

  it("strips the web URL's path prefix, and leaves links outside it alone", () => {
    expect(inAppPath('https://h.test/weaver/d/projects/TF', dev, 'https://h.test/weaver')).toBe('/d/projects/TF')
    expect(inAppPath('https://h.test/weaver', dev, 'https://h.test/weaver')).toBe('/')
    expect(inAppPath('https://h.test/weaverish/x', dev, 'https://h.test/weaver')).toBeNull()
    expect(inAppPath('https://h.test/other', dev, 'https://h.test/weaver')).toBeNull()
  })

  it('leaves other sites, other schemes and bad links alone', () => {
    expect(inAppPath('https://example.com/d/projects/TF', dev, 'http://localhost:3000')).toBeNull()
    expect(inAppPath('mailto:a@b.test', dev, 'http://localhost:3000')).toBeNull()
    expect(inAppPath('http://[bad', dev)).toBeNull()
    expect(inAppPath(undefined, dev)).toBeNull()
  })
})
