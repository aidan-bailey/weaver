import type { Frame, Page, Request, Response } from '@playwright/test';

/** A user preference as `GET /user/preferences` lists it. */
export interface SavedPreference {
  key: string;
  value: unknown;
}

function isPreferencesRead(r: Response): boolean {
  return r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith('/user/preferences');
}

/**
 * Reloads the page and returns the preferences its new document read. Only a read the new document
 * requested counts: a save's refetch from the old document can still be in flight when the reload
 * starts (opening the dock saves two keys, so two refetches), and a wait that matches it fails on
 * `.json()` with "No resource with given identifier" once that document is gone.
 */
export async function reloadReadingPreferences(page: Page): Promise<SavedPreference[]> {
  let navigated = false;
  const fresh = new Set<Request>();
  const onNavigated = (frame: Frame) => {
    if (frame === page.mainFrame()) navigated = true;
  };
  const onRequest = (r: Request) => {
    if (navigated) fresh.add(r);
  };
  page.on('framenavigated', onNavigated);
  page.on('request', onRequest);
  try {
    const [read] = await Promise.all([
      page.waitForResponse((r) => fresh.has(r.request()) && isPreferencesRead(r)),
      page.reload(),
    ]);
    return (await read.json()).data as SavedPreference[];
  } finally {
    page.off('framenavigated', onNavigated);
    page.off('request', onRequest);
  }
}
