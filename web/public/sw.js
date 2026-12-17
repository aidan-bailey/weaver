// Weaver's service worker. It exists only to show a notification when the server pushes one and to
// open the link a tap on it names. It has no fetch handler, so it caches nothing and never stands
// between the app and the network. Plain JavaScript: no imports, no build step.

const GENERIC_BODY = 'Something is waiting on your Feed.'
const FEED_LINK = '/user/feed'
const ICON = '/icons/icon-192.png'

self.addEventListener('install', () => {
  self.skipWaiting()
})

self.addEventListener('activate', (event) => {
  event.waitUntil(self.clients.claim())
})

self.addEventListener('push', (event) => {
  let title = ''
  let body = GENERIC_BODY
  let tag
  let navigate = FEED_LINK
  try {
    const n = event.data.json().notification
    if (typeof n.title === 'string' && n.title !== '') {
      title = n.title
      body = typeof n.body === 'string' ? n.body : ''
      tag = typeof n.tag === 'string' ? n.tag : undefined
      navigate = typeof n.navigate === 'string' ? n.navigate : FEED_LINK
    }
  } catch {
    // No data, not JSON or no notification in it: the generic notification below.
  }
  if (title === '') {
    title = 'Weaver'
    body = GENERIC_BODY
    tag = undefined
    navigate = FEED_LINK
  }
  event.waitUntil(
    self.registration.showNotification(title, { body, tag, icon: ICON, data: { navigate } }),
  )
})

self.addEventListener('notificationclick', (event) => {
  event.notification.close()
  event.waitUntil(openLink(event.notification.data && event.notification.data.navigate))
})

// Sends an open window to the link, or opens one. A link to another origin (a BASE_URL that is not the
// address the app was installed from) opens the Feed on this worker's own origin: never the foreign one.
async function openLink(link) {
  let url
  try {
    url = new URL(link || FEED_LINK, self.location.origin)
  } catch {
    return
  }
  if (url.origin !== self.location.origin) url = new URL(FEED_LINK, self.location.origin)
  const target = url.href

  const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
  if (windows.length > 0) {
    const client = windows[0]
    try {
      await client.navigate(target)
      await client.focus()
      return
    } catch {
      // The window cannot navigate (an installed app's window may not): open a new one.
    }
  }
  await self.clients.openWindow(target)
}
