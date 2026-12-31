import type { JSHandle, Locator, Page, Route } from '@playwright/test';

/** A file to paste or drop, in the shape Playwright's `setInputFiles` takes. */
export interface TestFile {
  name: string;
  mimeType: string;
  buffer: Buffer;
}

/** One pixel, under the name every browser gives a picture on the clipboard. */
export const PICTURE: TestFile = {
  name: 'image.png',
  mimeType: 'image/png',
  buffer: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64'),
};

function transferOf(target: Locator, files: TestFile[], text = ''): Promise<JSHandle<DataTransfer>> {
  const sent = files.map(({ name, mimeType, buffer }) => ({ name, mimeType, base64: buffer.toString('base64') }));
  return target.page().evaluateHandle(({ list, text }) => {
    const transfer = new DataTransfer();
    if (text !== '') transfer.setData('text/plain', text);
    for (const { name, mimeType, base64 } of list) {
      const bytes = Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));
      transfer.items.add(new File([bytes], name, { type: mimeType }));
    }
    return transfer;
  }, { list: sent, text });
}

/**
 * Pastes files into `field`, with `text` beside them on the clipboard. Resolves to whether the app took them: a paste it
 * leaves to the browser is false, and puts nothing in the field, since the event is made here.
 */
export async function pasteFiles(field: Locator, files: TestFile[], text?: string): Promise<boolean> {
  const transfer = await transferOf(field, files, text);
  // Not `dispatchEvent`, which makes a plain Event of a paste, with no clipboard on it.
  return field.evaluate(
    (el, clipboardData) => !el.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true, composed: true })),
    transfer,
  );
}

/**
 * Drags files over `target` and drops them there. Resolves to whether the app took them; for a drop it leaves to the
 * browser, the browser would open the file in place of the page. As in a browser, there is no drop where the drag is not
 * allowed.
 */
export async function dropFiles(target: Locator, files: TestFile[]): Promise<boolean> {
  const transfer = await transferOf(target, files);
  return target.evaluate((el, dataTransfer) => {
    const taken = (type: string) => !el.dispatchEvent(new DragEvent(type, { dataTransfer, bubbles: true, cancelable: true, composed: true }));
    taken('dragenter');
    return taken('dragover') && taken('drop');
  }, transfer);
}

/** Keeps each upload from the server until the test continues or fails its route; the list grows as the page sends them. */
export async function holdUploads(page: Page): Promise<Route[]> {
  const held: Route[] = [];
  await page.route((url) => url.pathname.endsWith('/attachments'), async (route) => {
    if (route.request().method() === 'POST') held.push(route);
    else await route.fallback();
  });
  return held;
}
