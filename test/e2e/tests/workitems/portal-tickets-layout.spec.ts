import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { entityRows, paletteInput } from '../../lib/palette';
import type { TestProject, TestUser } from '../../lib/fixtures';
import type { APIRequestContext, Locator, Page, Route } from '@playwright/test';
import { randomUUID } from 'crypto';

// The support portal a customer sees, on a phone and a tablet: titles and buttons that stay in reach,
// long texts that stay in the page, and failures that say so (ADEVT-1808).

const TEST_PASSWORD = 'TestPass123!';
const LONG_LINK = 'https://billing.example.com/invoices/2026/11/download?customer=8f3c2a9e41b74d0c9a7e&token=eyJhbGciOiJIUzI1NiJ9';

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

/** A customer of the project, signed in on the page, and a public queue so that they can create tickets. */
async function signInCustomer(page: Page, request: APIRequestContext, owner: TestUser, project: TestProject): Promise<string> {
  await api.createQueue(request, owner.token, project.key, { name: 'Portal Support', queue_type: 'support', is_public: true });
  const id = randomUUID().slice(0, 8);
  const email = `customer-${id}@test.local`;
  const created = await api.createUser(request, getAdminToken(), email, `Customer ${id}`);
  const first = await api.login(request, email, created.temporary_password);
  await api.changePassword(request, first.token, created.temporary_password, TEST_PASSWORD);
  const { token, user } = await api.login(request, email, TEST_PASSWORD);
  await api.setPreference(request, token, 'welcome_dismissed', true);
  await api.addMember(request, owner.token, project.key, user.id, 'customer');
  // Runs after the fixture's stored token is in place, so it replaces the owner's on every load.
  await page.addInitScript((t) => localStorage.setItem('weaver_token', t), token);
  return token;
}

const fail = (route: Route) =>
  route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'internal server error' } } });

test.describe('Support portal on a tablet', () => {
  test.use({ viewport: { width: 768, height: 1024 }, hasTouch: true });

  test('the list shows ticket titles and Create Ticket, and neither page pans sideways', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    const ticket = await api.createPortalTicket(request, token, testProject.key, { title: 'Invoice download fails', priority: 'critical' });

    await page.goto(`/d/projects/${testProject.key}/support`);
    const title = page.getByText('Invoice download fails', { exact: true }).filter({ visible: true });
    // In view means drawn, not only placed: a title squeezed to nothing is clipped away.
    await expect(title).toBeInViewport({ ratio: 0.99, timeout: 15000 });
    await expect(page.getByRole('button', { name: 'Create Ticket' })).toBeInViewport({ ratio: 0.99 });
    expect((await page.getByPlaceholder('Search...').filter({ visible: true }).boundingBox())!.width).toBeGreaterThan(150);
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);

    await page.setViewportSize({ width: 640, height: 800 });
    await page.goto(`/d/projects/${testProject.key}/support/${ticket.item_number}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Invoice download fails' })).toBeVisible();
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });
});

test.describe('Support portal on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

  test('a long link and a long file name stay inside the page', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    const ticket = await api.createPortalTicket(request, token, testProject.key, {
      title: 'The link in your mail', description: `It does not work:\n${LONG_LINK}`,
    });
    await api.addCommentWithVisibility(request, testUser.token, testProject.key, ticket.item_number, `Please try ${LONG_LINK} instead.`, 'public');
    const filename = 'Screenshot 2026-12-20 at 10.41.22 invoice download error page.txt';
    await api.uploadPortalAttachment(request, token, testProject.key, ticket.item_number, filename, Buffer.from('shot'), 'text/plain');

    await page.goto(`/d/projects/${testProject.key}/support/${ticket.item_number}`);
    await expect(page.getByText('It does not work:')).toBeVisible({ timeout: 15000 });
    await expect(page.getByText('Please try')).toBeVisible();
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);

    await page.getByRole('button', { name: /^Attachments/ }).click();
    const file = page.getByRole('button', { name: filename, exact: true });
    await expect(file).toBeVisible();
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
    // The name scrolls in a box that ends before the row's buttons, so it isn't drawn over them.
    const nameEnd = await file.evaluate((el) => {
      let right = el.getBoundingClientRect().right;
      for (let p = el.parentElement; p; p = p.parentElement) {
        if (getComputedStyle(p).overflowX !== 'visible') right = Math.min(right, p.getBoundingClientRect().right);
      }
      return right;
    });
    const edit = page.getByRole('button', { name: 'Edit description', exact: true });
    expect(nameEnd).toBeLessThanOrEqual((await edit.boundingBox())!.x);
    await expect(page.getByRole('button', { name: 'Download', exact: true })).toBeInViewport({ ratio: 0.99 });
  });

  test('a comment or an edit that could not be saved says so and keeps the text', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    const ticket = await api.createPortalTicket(request, token, testProject.key, { title: 'Unsaved ticket' });
    await page.route('**/api/v1/portal/**', (route) => (route.request().method() === 'GET' ? route.fallback() : fail(route)));
    await page.goto(`/d/projects/${testProject.key}/support/${ticket.item_number}`);
    const heading = page.getByRole('heading', { level: 1, name: 'Unsaved ticket' });
    await expect(heading).toBeVisible({ timeout: 15000 });

    const message = page.getByPlaceholder('Type your message...');
    await message.fill('Any news?');
    await page.getByRole('button', { name: 'Add Comment', exact: true }).click();
    await expect(page.getByText('Failed to add your comment. Please try again.')).toBeVisible();
    await expect(message).toHaveValue('Any news?');

    const updateFailed = page.getByText('Failed to update. Please try again.');
    await heading.click();
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(updateFailed).toBeVisible();
    // The next edit starts without the last one's error.
    await page.getByRole('button', { name: 'Cancel', exact: true }).click();
    await page.getByText('No description. Click to add one.').click();
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeVisible();
    await expect(updateFailed).toHaveCount(0);
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(updateFailed).toBeVisible();
  });

  test('what is typed on one ticket does not show on the next', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    const first = await api.createPortalTicket(request, token, testProject.key, { title: 'Printer jams' });
    const second = await api.createPortalTicket(request, token, testProject.key, { title: 'Scanner offline' });
    await page.goto(`/d/projects/${testProject.key}/support/${first.item_number}`);
    await page.getByRole('heading', { level: 1, name: 'Printer jams' }).click({ timeout: 15000 });
    await page.getByRole('main').getByRole('textbox').first().fill('Printer jams on page two');
    const message = page.getByPlaceholder('Type your message...');
    await message.fill('It is the printer in the hall.');

    // The palette goes straight to the other ticket, on the same route.
    await page.getByRole('button', { name: 'Search', exact: true }).filter({ visible: true }).click();
    await paletteInput(page).fill('Scanner offline');
    await entityRows(page).filter({ hasText: 'Scanner offline' }).click();
    await expect(page).toHaveURL(new RegExp(`/support/${second.item_number}$`));
    // The title is a heading, not a field that holds the first ticket's text.
    await expect(page.getByRole('heading', { level: 1, name: 'Scanner offline' })).toBeVisible();
    await expect(message).toHaveValue('');
  });

  test('a comment, a title or a description sent twice is saved once, and its field takes no text meanwhile', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    const ticket = await api.createPortalTicket(request, token, testProject.key, { title: 'Slow ticket', description: 'As sent.' });
    const sent: unknown[] = [];
    let answer = () => {};
    await page.route('**/api/v1/portal/**', async (route) => {
      if (route.request().method() === 'GET') return route.fallback();
      sent.push(route.request().postDataJSON());
      await new Promise<void>((resolve) => { answer = resolve; });
      await route.fallback();
    });
    const sendTwice = async (field: Locator, text: string, key: string) => {
      await field.fill(text);
      await field.press(key);
      await field.press(key);
      await expect(field).not.toBeEditable();
      await field.pressSequentially(' and more');
      await expect(field).toHaveValue(text);
      await expect.poll(() => sent.length).toBeGreaterThan(0);
      answer();
    };

    await page.goto(`/d/projects/${testProject.key}/support/${ticket.item_number}`);
    const heading = page.getByRole('heading', { level: 1 });
    await expect(heading).toHaveText('Slow ticket', { timeout: 15000 });
    const message = page.getByPlaceholder('Type your message...');
    await sendTwice(message, 'Any news?', 'Control+Enter');
    await expect(message).toHaveValue('');
    await expect(page.getByText('Any news?', { exact: true })).toHaveCount(1);
    expect(sent.splice(0)).toEqual([{ body: 'Any news?' }]);

    const field = page.getByRole('main').getByRole('textbox').first();
    await heading.click();
    await sendTwice(field, 'Slower ticket', 'Enter');
    await expect(heading).toHaveText('Slower ticket');
    expect(sent.splice(0)).toEqual([{ title: 'Slower ticket' }]);

    await page.getByText('As sent.', { exact: true }).click();
    await sendTwice(field, 'As changed.', 'Control+Enter');
    await expect(page.locator('p').filter({ hasText: 'As changed.' })).toBeVisible();
    expect(sent).toEqual([{ description: 'As changed.' }]);
  });

  test('a description sent while the title still saves is saved too', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    const ticket = await api.createPortalTicket(request, token, testProject.key, { title: 'Two fields', description: 'As sent.' });
    let answer = () => {};
    const held = new Promise<void>((resolve) => { answer = resolve; });
    await page.route('**/api/v1/portal/**', async (route) => {
      if (route.request().method() !== 'GET' && 'title' in route.request().postDataJSON()) await held;
      await route.fallback();
    });
    await page.goto(`/d/projects/${testProject.key}/support/${ticket.item_number}`);
    const heading = page.getByRole('heading', { level: 1 });
    await expect(heading).toHaveText('Two fields', { timeout: 15000 });
    await heading.click();
    await page.getByRole('main').getByRole('textbox').first().fill('Two fields, both new');
    await page.keyboard.press('Enter');
    await page.getByText('As sent.', { exact: true }).click();
    await page.keyboard.press('Control+A');
    await page.keyboard.type('As changed.');
    await page.keyboard.press('Control+Enter');
    await expect(page.locator('p').filter({ hasText: 'As changed.' })).toBeVisible();
    answer();
    await expect(heading).toHaveText('Two fields, both new');
  });

  test('an attachment\'s description or deletion that could not be saved says so', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    const ticket = await api.createPortalTicket(request, token, testProject.key, { title: 'Attached ticket' });
    await api.uploadPortalAttachment(request, token, testProject.key, ticket.item_number, 'error-page.txt', Buffer.from('shot'), 'text/plain');
    await page.route('**/api/v1/portal/**', (route) => (route.request().method() === 'GET' ? route.fallback() : fail(route)));
    await page.goto(`/d/projects/${testProject.key}/support/${ticket.item_number}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Attached ticket' })).toBeVisible({ timeout: 15000 });
    await page.getByRole('button', { name: /^Attachments/ }).click();

    await page.getByRole('button', { name: 'Edit description', exact: true }).click();
    const field = page.getByRole('textbox', { name: 'Edit description', exact: true });
    await field.fill('The page I saw');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByText('Failed to update. Please try again.')).toBeVisible();
    await expect(field).toHaveValue('The page I saw');
    await page.getByRole('button', { name: 'Cancel', exact: true }).click();

    const remove = page.getByRole('button', { name: 'Delete', exact: true });
    await remove.click();
    const dialog = page.getByRole('dialog');
    const deleteFailed = dialog.getByText('Could not delete the attachment.');
    await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
    await expect(deleteFailed).toBeVisible();
    // Asked again, the dialog starts without the last failure.
    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await remove.click();
    await expect(dialog.getByText('error-page.txt')).toBeVisible();
    await expect(deleteFailed).toHaveCount(0);
  });

  test('a ticket that failed to load is not called missing, and one that is missing is', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    const ticket = await api.createPortalTicket(request, token, testProject.key, { title: 'Unread ticket' });
    const missing = page.getByText('Work item not found.');

    await page.route(new RegExp(`/api/v1/portal/.*/tickets/${ticket.item_number}$`), fail);
    await page.goto(`/d/projects/${testProject.key}/support/${ticket.item_number}`);
    await expect(page.getByText('Could not load this ticket.')).toBeVisible({ timeout: 15000 });
    await expect(missing).toHaveCount(0);

    await page.goto(`/d/projects/${testProject.key}/support/99999`);
    await expect(missing).toBeVisible({ timeout: 15000 });

    // Offline the request waits, with no answer and no error.
    await page.goto(`/d/projects/${testProject.key}/support`);
    const card = page.getByRole('link').filter({ hasText: 'Unread ticket' });
    await expect(card).toBeVisible({ timeout: 15000 });
    await page.context().setOffline(true);
    await card.click();
    await expect(page.getByText('Could not load this ticket.')).toBeVisible();
    await expect(missing).toHaveCount(0);
    await page.context().setOffline(false);
  });

  test('on an Arabic page a long Latin title and description are cut at their end', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    await api.setPreference(request, token, 'language', 'ar');
    const title = 'Invoice download fails for every customer in the northern region since Monday';
    await api.createPortalTicket(request, token, testProject.key, { title, description: `Seen by everyone: ${title}` });
    for (const width of [390, 1280]) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(`/d/projects/${testProject.key}/support`);
      await expect(page.locator('html')).toHaveAttribute('dir', 'rtl', { timeout: 15000 });
      for (const text of width < 1280 ? [title, `Seen by everyone: ${title}`] : [title]) {
        const line = page.locator('p').filter({ hasText: text }).filter({ visible: true }).first();
        await expect(line).toBeVisible({ timeout: 15000 });
        // A clipped line hides what runs past its box: the first letter must be inside it, the overflow on the right.
        const seen = await line.evaluate((el) => {
          const first = document.createTreeWalker(el, NodeFilter.SHOW_TEXT).nextNode()!;
          const range = document.createRange();
          range.setStart(first, 0);
          range.setEnd(first, 1);
          const letter = range.getBoundingClientRect();
          const box = el.getBoundingClientRect();
          return { cut: el.scrollWidth > el.clientWidth, firstIn: letter.left >= box.left - 1 && letter.right <= box.right + 1 };
        });
        expect(seen, `${width}: ${text.slice(0, 20)}`).toEqual({ cut: true, firstIn: true });
      }
    }
  });

  test('a ticket\'s card shows both its times whole and its description without Markdown', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    await api.createPortalTicket(request, token, testProject.key, {
      title: 'Export stopped', description: '**Since Monday** the `Export` button does nothing.',
    });
    // Too narrow for both times on one line.
    await page.setViewportSize({ width: 320, height: 640 });
    await page.goto(`/d/projects/${testProject.key}/support`);
    const card = page.getByRole('link').filter({ hasText: 'Export stopped' });
    await expect(card.getByText('Since Monday the Export button does nothing.', { exact: true }).filter({ visible: true })).toBeVisible({ timeout: 15000 });
    for (const icon of ['calendar-plus', 'history']) {
      const time = card.locator(`svg.lucide-${icon}`).filter({ visible: true }).locator('..');
      await expect(time, icon).toBeInViewport({ ratio: 0.99 });
    }
  });

  test('the list tells a failed load and a search without a match from having no tickets', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    await api.createPortalTicket(request, token, testProject.key, { title: 'Open ticket' });
    const none = page.getByText('No tickets yet.');
    const listUrl = /\/api\/v1\/portal\/.*\/tickets(\?|$)/;

    await page.route(listUrl, fail);
    await page.goto(`/d/projects/${testProject.key}/support`);
    await expect(page.getByText('Could not load your tickets.')).toBeVisible({ timeout: 15000 });
    await expect(none).toHaveCount(0);

    await page.unroute(listUrl);
    await page.getByRole('button', { name: 'Refresh', exact: true }).click();
    await expect(page.getByText('Open ticket', { exact: true }).filter({ visible: true })).toBeVisible();
    await page.getByPlaceholder('Search...').filter({ visible: true }).fill('zzqqzz');
    await expect(page.getByText('No tickets match these filters.')).toBeVisible();
    await expect(none).toHaveCount(0);
  });

  test('Back to tickets opens the list from a ticket opened by its link', async ({ page, request, testUser, testProject }) => {
    const token = await signInCustomer(page, request, testUser, testProject);
    const ticket = await api.createPortalTicket(request, token, testProject.key, { title: 'Linked ticket' });
    await page.goto(`/d/projects/${testProject.key}/support/${ticket.item_number}`);
    await page.getByText('Back to tickets', { exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/support$`));
    await expect(page.getByRole('heading', { level: 1, name: 'My Tickets' })).toBeVisible();
  });
});
