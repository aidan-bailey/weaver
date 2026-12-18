import type { Page } from '@playwright/test';

/**
 * Moves to `path` inside the running app, as a link would: the router pushes the entry and the app stays mounted, so
 * the dock keeps what it holds. `page.goto` reloads the document and starts the dock over.
 */
export async function goWithinApp(page: Page, path: string): Promise<void> {
  await page.evaluate((to) => {
    const idx = ((window.history.state as { idx?: number } | null)?.idx ?? 0) + 1;
    window.history.pushState({ usr: null, key: Math.random().toString(36).slice(2, 10), idx }, '', to);
    window.dispatchEvent(new PopStateEvent('popstate', { state: window.history.state }));
  }, path);
}
