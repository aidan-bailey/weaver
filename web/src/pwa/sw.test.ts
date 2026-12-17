import { beforeEach, describe, expect, it, vi } from 'vitest'

// Read with import.meta.glob, never an import statement: the web image build
// (docker/Dockerfile.web) type-checks this file with web/ alone, and the worker is
// plain JavaScript that no bundle imports. A glob that matches nothing gives no
// source, which the first test catches.
const files = import.meta.glob<string>('../../public/sw.js', {
  eager: true,
  query: '?raw',
  import: 'default',
})
const source = Object.values(files)[0] ?? ''

const ORIGIN = 'https://weaver.example'

interface FakeClient {
  navigate?: (url: string) => Promise<unknown>
  focus: () => Promise<unknown>
}

type Handler = (event: Record<string, unknown>) => void

let handlers: Record<string, Handler>
let shown: Array<[string, Record<string, unknown>]>
let skipWaiting: ReturnType<typeof vi.fn>
let claim: ReturnType<typeof vi.fn>
let matchAll: ReturnType<typeof vi.fn>
let openWindow: ReturnType<typeof vi.fn>
let pending: Promise<unknown>[]

// Evaluates the worker against a fake `self`, as a browser would run it.
function load() {
  handlers = {}
  shown = []
  pending = []
  skipWaiting = vi.fn()
  claim = vi.fn(() => Promise.resolve())
  matchAll = vi.fn(() => Promise.resolve([]))
  openWindow = vi.fn(() => Promise.resolve(null))
  const fakeSelf = {
    addEventListener: (name: string, handler: Handler) => {
      handlers[name] = handler
    },
    skipWaiting,
    clients: { claim, matchAll, openWindow },
    registration: {
      showNotification: (title: string, options: Record<string, unknown>) => {
        shown.push([title, options])
        return Promise.resolve()
      },
    },
    location: { origin: ORIGIN },
  }
  new Function('self', source)(fakeSelf)
}

function event(extra: Record<string, unknown> = {}) {
  return {
    waitUntil: (p: Promise<unknown>) => {
      pending.push(p)
    },
    ...extra,
  }
}

async function settle() {
  await Promise.all(pending)
}

async function push(payload: unknown) {
  const data = payload === undefined ? undefined : { json: () => payload }
  handlers.push(event({ data }))
  await settle()
}

async function pushRaw(data: unknown) {
  handlers.push(event({ data }))
  await settle()
}

function notificationWith(navigate: unknown) {
  return { close: vi.fn(), data: { navigate } }
}

async function click(navigate: unknown) {
  const notification = notificationWith(navigate)
  handlers.notificationclick(event({ notification }))
  await settle()
  return notification
}

beforeEach(() => {
  load()
})

describe('the service worker', () => {
  it('reads the worker file', () => expect(source).toContain('notificationclick'))

  it('has no fetch handler', () => expect(Object.keys(handlers)).not.toContain('fetch'))

  it('listens for install, activate, push and notificationclick only', () => {
    expect(Object.keys(handlers).sort()).toEqual(['activate', 'install', 'notificationclick', 'push'])
  })

  it('takes over at once', async () => {
    handlers.install(event())
    expect(skipWaiting).toHaveBeenCalledTimes(1)

    handlers.activate(event())
    expect(claim).toHaveBeenCalledTimes(1)
    expect(pending).toHaveLength(1)
    await settle()
  })

  it('shows the notification a declarative payload describes', async () => {
    await push({
      web_push: 8030,
      notification: {
        title: 'ADEVT-1 A',
        body: 'Which way?',
        navigate: 'https://weaver.example/d/projects/ADEVT/items/1?tab=agent',
        tag: 'session:x:1',
      },
    })
    expect(shown).toEqual([
      [
        'ADEVT-1 A',
        expect.objectContaining({
          body: 'Which way?',
          tag: 'session:x:1',
          icon: '/icons/icon-192.png',
          data: { navigate: 'https://weaver.example/d/projects/ADEVT/items/1?tab=agent' },
        }),
      ],
    ])
  })

  it.each([
    ['no data', undefined],
    [
      'not JSON',
      {
        json() {
          throw new Error('bad')
        },
      },
    ],
    ['no title', { json: () => ({ notification: { body: 'x' } }) }],
    ['an empty title', { json: () => ({ notification: { title: '', body: 'x' } }) }],
    ['a title that is not a string', { json: () => ({ notification: { title: 5, body: 'x' } }) }],
    ['no notification', { json: () => ({ web_push: 8030 }) }],
  ])('shows the generic notification when the payload has %s', async (_name, data) => {
    await pushRaw(data)
    expect(shown).toHaveLength(1)
    expect(shown[0]).toEqual([
      'Weaver',
      expect.objectContaining({
        body: 'Something is waiting on your Feed.',
        icon: '/icons/icon-192.png',
        data: { navigate: '/user/feed' },
      }),
    ])
  })

  it('focuses an open window and sends it to the link', async () => {
    const client: FakeClient = {
      navigate: vi.fn(() => Promise.resolve(null)),
      focus: vi.fn(() => Promise.resolve(null)),
    }
    matchAll.mockResolvedValue([client])

    const notification = await click('https://weaver.example/user/feed')

    expect(matchAll).toHaveBeenCalledWith({ type: 'window', includeUncontrolled: true })
    expect(notification.close).toHaveBeenCalled()
    expect(client.navigate).toHaveBeenCalledWith('https://weaver.example/user/feed')
    expect(client.focus).toHaveBeenCalled()
    expect(openWindow).not.toHaveBeenCalled()
  })

  it('opens a window when none is open', async () => {
    const notification = await click('https://weaver.example/d/projects/ADEVT/items/1')
    expect(notification.close).toHaveBeenCalled()
    expect(openWindow).toHaveBeenCalledTimes(1)
    expect(openWindow).toHaveBeenCalledWith('https://weaver.example/d/projects/ADEVT/items/1')
  })

  it('opens a window when the open one cannot navigate', async () => {
    const client: FakeClient = {
      navigate: vi.fn(() => Promise.reject(new Error('cannot navigate'))),
      focus: vi.fn(() => Promise.resolve(null)),
    }
    matchAll.mockResolvedValue([client])

    await click('https://weaver.example/user/feed')

    expect(client.navigate).toHaveBeenCalled()
    expect(openWindow).toHaveBeenCalledWith('https://weaver.example/user/feed')
  })

  it('opens a window when the open one has no navigate method', async () => {
    const client: FakeClient = { focus: vi.fn(() => Promise.resolve(null)) }
    matchAll.mockResolvedValue([client])

    await click('https://weaver.example/user/feed')

    expect(openWindow).toHaveBeenCalledWith('https://weaver.example/user/feed')
  })

  it('opens the Feed on its own origin for a link to another origin, never the foreign one', async () => {
    const navigate = vi.fn(() => Promise.resolve(null))
    const client: FakeClient = { navigate, focus: vi.fn(() => Promise.resolve(null)) }
    matchAll.mockResolvedValue([client])

    const notification = await click('https://evil.example/x')

    expect(notification.close).toHaveBeenCalled()
    expect(navigate.mock.calls).toEqual([['https://weaver.example/user/feed']])
    expect(client.focus).toHaveBeenCalled()
    expect(openWindow).not.toHaveBeenCalled()

    // With no window open the Feed opens in a new one.
    matchAll.mockResolvedValue([])
    await click('https://evil.example/x')
    expect(openWindow).toHaveBeenCalledWith('https://weaver.example/user/feed')
    expect(openWindow).not.toHaveBeenCalledWith(expect.stringContaining('evil.example'))
  })

  it('resolves a relative link against its own origin', async () => {
    await click('/user/feed')
    expect(openWindow).toHaveBeenCalledWith('https://weaver.example/user/feed')
  })

  it('opens the Feed when the notification carries no link', async () => {
    const notification = { close: vi.fn(), data: undefined }
    handlers.notificationclick(event({ notification }))
    await settle()
    expect(notification.close).toHaveBeenCalled()
    expect(openWindow).toHaveBeenCalledWith('https://weaver.example/user/feed')
  })
})
