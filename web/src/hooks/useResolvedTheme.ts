import { useSyncExternalStore } from 'react'

// ThemeContext keeps the `dark` class on <html> in step with the chosen theme, resolving `system`
// through `prefers-color-scheme` and following its changes, so the class is the resolved theme.
function subscribe(onChange: () => void): () => void {
  const observer = new MutationObserver(onChange)
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] })
  return () => observer.disconnect()
}

function getSnapshot(): 'light' | 'dark' {
  return document.documentElement.classList.contains('dark') ? 'dark' : 'light'
}

/** The theme the page is drawn in right now: `light` or `dark`, never `system`. */
export function useResolvedTheme(): 'light' | 'dark' {
  return useSyncExternalStore(subscribe, getSnapshot)
}
