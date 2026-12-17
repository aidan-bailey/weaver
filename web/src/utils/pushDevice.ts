/** Registers the notification-only service worker (`web/public/sw.js`). A browser without service workers, or a refused registration, leaves the app as it was. */
export function registerServiceWorker(): void {
  if (typeof navigator === 'undefined' || !navigator.serviceWorker) return
  navigator.serviceWorker.register('/sw.js').catch(() => {})
}
