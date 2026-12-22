import { test, expect, getAdminToken } from '../../lib/fixtures';
import type { APIRequestContext } from '@playwright/test';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

async function waitForPageReady(page: import('@playwright/test').Page) {
  await page.waitForLoadState('domcontentloaded');
  await expect(page.locator('nav.hidden.sm\\:block')).toBeVisible({ timeout: 15000 });
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 1000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

// The state buttons sit in a labelled group: other buttons on the page start with "Open" ("Open the assistant").
const states = (page: import('@playwright/test').Page) => page.getByRole('group', { name: 'State', exact: true });

// Creates weaver-e2e/issues-<id> (the GitHub stub serves #1 open with label bug, assignee octo and
// comments First and Second; #2 closed with comment Late; #3 a pull request), assigns it to the
// project, and waits until the copy has caught up and #2's thread has been reconciled.
// With `many` it creates issues-many-<id> instead, which the stub fills with 60 open issues
// ("Bulk issue 1" to "Bulk issue 60") and no comments, so there is no thread to wait for.
async function withSyncedIssues(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  run: (repo: { id: string; name: string }) => Promise<void>,
  opts: { many?: boolean } = {},
): Promise<void> {
  const name = `${opts.many ? 'issues-many' : 'issues'}-${randomUUID().slice(0, 8)}`;
  const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
    url: `weaver-e2e/${name}`,
    name,
  });
  try {
    await api.assignProjectRepository(request, token, projectKey, repo.id);
    const path = `${BASE_URL}/api/v1/default/projects/${projectKey}/issues`;
    const get = (route: string) => request.get(`${path}${route}`, { headers: { Authorization: `Bearer ${token}` } });
    await expect
      .poll(
        async () => {
          const body = await (await get('/summary')).json();
          const r = body.data.repositories.find((x: { id: string }) => x.id === repo.id);
          return r && r.sync.caught_up ? r.sync.status : 'waiting';
        },
        { timeout: 30000 },
      )
      .toBe('ok');
    if (!opts.many) {
      await expect
        .poll(
          async () => {
            const two = await (await get(`/${repo.id}/2`)).json();
            return (two.data?.comments ?? []).map((c: { body: string }) => c.body);
          },
          { timeout: 30000 },
        )
        .toEqual(['Late']);
    }
    await run({ id: repo.id, name });
  } finally {
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
  }
}

test.describe('GitHub issues page', () => {
  test('lists open issues; Closed and All show the rest, never the pull request', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      // The API's list response, not the page's own document, whose address ends the same way.
      const listed = page.waitForResponse((r) => /\/api\/v1\/[^/]+\/projects\/[^/]+\/issues(\?|$)/.test(r.url()));
      await page.goto(`/d/projects/${testProject.key}/issues`);
      await waitForPageReady(page);
      await listed;
      await expect(page.getByRole('heading', { name: 'Issues', exact: true })).toBeVisible();
      const row = page.getByRole('row').filter({ hasText: 'Login returns 500 on expired token' });
      await expect(row).toContainText(`${repo.name}#1`);
      await expect(row).toContainText('bug');
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);

      await states(page).getByRole('button', { name: /^Closed/ }).click();
      await expect(page).toHaveURL(/state=closed/);
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toHaveCount(0);

      await states(page).getByRole('button', { name: 'All', exact: true }).click();
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();
      await expect(page.getByText('Fix login')).toHaveCount(0);
      await expect(states(page).getByRole('button', { name: /^Open/ })).toContainText('1');
      await expect(states(page).getByRole('button', { name: /^Closed/ })).toContainText('1');
    });
  });

  test('search and the label and assignee filters narrow the list and survive a reload', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      await page.goto(`/d/projects/${testProject.key}/issues?state=all`);
      await waitForPageReady(page);
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();

      await page.getByRole('textbox', { name: 'Search issues', exact: true }).fill('expired');
      await expect(page).toHaveURL(/q=expired/);
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();

      await page.getByRole('textbox', { name: 'Search issues', exact: true }).fill('');
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();
      await expect(page.getByText(/^Synced /)).toBeVisible();

      // A filter change must not take the counts and the sync line away while the summary reloads:
      // record, after every DOM change, whether either was missing.
      await page.evaluate(() => {
        const w = window as unknown as { __filterRowGaps: string[] };
        w.__filterRowGaps = [];
        new MutationObserver(() => {
          const synced = [...document.querySelectorAll('span')].some((el) => /^Synced /.test(el.textContent ?? ''));
          const counts = document.querySelector('[role="group"][aria-label="State"] .tabular-nums');
          if (!synced) w.__filterRowGaps.push('sync line');
          if (!counts) w.__filterRowGaps.push('counts');
        }).observe(document.body, { childList: true, subtree: true, characterData: true });
      });
      await page.getByRole('combobox', { name: 'Label', exact: true }).focus();
      await page.getByRole('combobox', { name: 'Label', exact: true }).selectOption('bug');
      await expect(page).toHaveURL(/label=bug/);
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);
      await expect(page.getByRole('combobox', { name: 'Label', exact: true })).toBeFocused();
      await expect(page.getByText(/^Synced /)).toBeVisible();
      expect(await page.evaluate(() => (window as unknown as { __filterRowGaps: string[] }).__filterRowGaps)).toEqual([]);

      await page.reload();
      await waitForPageReady(page);
      await expect(page.getByRole('combobox', { name: 'Label', exact: true })).toHaveValue('bug');
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();

      await page.getByRole('combobox', { name: 'Label', exact: true }).selectOption('');
      await page.getByRole('combobox', { name: 'Assignee', exact: true }).selectOption('octo');
      await expect(page).toHaveURL(/assignee=octo/);
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();
    });
  });

  test('the sync line shows the last sync, and Sync now asks the API', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      await page.goto(`/d/projects/${testProject.key}/issues`);
      await waitForPageReady(page);
      await expect(page.getByText(/^Synced /)).toBeVisible();
      const asked = page.waitForResponse((r) => r.url().endsWith(`/projects/${testProject.key}/issues/sync`) && r.request().method() === 'POST');
      await page.getByRole('button', { name: 'Sync now', exact: true }).click();
      expect((await asked).status()).toBe(202);
    });
  });

  test('a project with no GitHub repository gets the empty state and a way to add one', async ({ page, testProject }) => {
    // The list and the filter options have nothing to ask for: collect them before the page loads.
    const stray: string[] = [];
    page.on('request', (r) => {
      const path = new URL(r.url()).pathname;
      // Not the page's own document, whose path ends the same way.
      if (!path.startsWith('/api/')) return;
      if (path.endsWith(`/projects/${testProject.key}/issues`) || path.endsWith(`/projects/${testProject.key}/issues/filters`)) {
        stray.push(path);
      }
    });
    const summary = page.waitForResponse((r) => r.url().includes(`/projects/${testProject.key}/issues/summary`));
    await page.goto(`/d/projects/${testProject.key}/issues`);
    await waitForPageReady(page);
    await summary;
    await expect(page.getByText('This project has no GitHub repository, so there are no issues to show.')).toBeVisible();
    await expect(page.getByText('No issues match these filters.')).toHaveCount(0);
    await page.waitForTimeout(2000); // a stray query starts just after the empty state shows
    expect(stray).toEqual([]);
    await expect(page.getByRole('link', { name: 'Manage repositories', exact: true })).toHaveAttribute(
      'href',
      `/d/projects/${testProject.key}/settings?tab=repositories`,
    );
    await expect(page.getByRole('button', { name: 'Sync now', exact: true })).toHaveCount(0);
  });

  test('a repository in the address that is not the project\'s is dropped, and the issues show', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      await page.goto(`/d/projects/${testProject.key}/issues?repository=${randomUUID()}`);
      await waitForPageReady(page);
      await expect(page).not.toHaveURL(/repository=/);
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();
      await expect(page.getByRole('alert')).toHaveCount(0);
    });
  });

  test('Back to issues keeps the filters', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      await page.goto(`/d/projects/${testProject.key}/issues?state=all&label=bug`);
      await waitForPageReady(page);
      await page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true }).click();
      await expect(page.getByRole('heading', { level: 1, name: 'Login returns 500 on expired token' })).toBeVisible();
      await page.getByRole('link', { name: 'Back to issues', exact: true }).click();
      await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/issues\\?state=all&label=bug$`));
      await expect(page.getByRole('combobox', { name: 'Label', exact: true })).toHaveValue('bug');
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();
    });
  });

  test('Load more shows the next page, and a failed one keeps the table and can be retried', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(
      request,
      testUser.token,
      testProject.key,
      async () => {
        await page.goto(`/d/projects/${testProject.key}/issues`);
        await waitForPageReady(page);
        const titles = page.getByRole('link', { name: /^Bulk issue / });
        await expect(titles).toHaveCount(50);

        // The second page fails once: the loaded rows and the button stay, with the error above them.
        let failing = true;
        await page.route(
          (url) => url.pathname.endsWith(`/projects/${testProject.key}/issues`) && url.searchParams.has('cursor'),
          (route) =>
            failing ? route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"boom"}' }) : route.continue(),
        );
        await page.getByRole('button', { name: 'Load more', exact: true }).click();
        await expect(page.getByRole('alert')).toBeVisible();
        await expect(titles).toHaveCount(50);
        await expect(page.getByRole('button', { name: 'Load more', exact: true })).toBeVisible();

        failing = false;
        await page.getByRole('button', { name: 'Load more', exact: true }).click();
        await expect(titles).toHaveCount(60);
        await expect(page.getByRole('button', { name: 'Load more', exact: true })).toHaveCount(0);
      },
      { many: true },
    );
  });

  test('at 1280px the title is not cut', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      await page.goto(`/d/projects/${testProject.key}/issues`);
      await waitForPageReady(page);
      const title = page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true });
      await expect(title).toBeInViewport({ ratio: 1 });
      // Not cut either way: the link ends inside its cell, and has no hidden overflow of its own.
      const cell = page.getByRole('cell').filter({ has: title });
      const t = (await title.boundingBox())!;
      const c = (await cell.boundingBox())!;
      expect(t.x + t.width).toBeLessThanOrEqual(c.x + c.width);
      expect(await title.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
    });
  });

  test('beside the open dock, and in German at the Large font size, a laptop shows the title', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      const path = `/d/projects/${testProject.key}/issues`;
      const title = page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true });
      const isWhole = () => title.evaluate((el) => el.scrollWidth <= el.clientWidth + 1 && el.scrollHeight <= el.clientHeight + 1);

      // The dock takes its room from the table, which the window's width doesn't tell: the title had none left.
      await api.setPreference(request, testUser.token, 'agent_dock_open', true);
      await page.goto(path);
      await expect(page.getByRole('complementary', { name: 'Agents', exact: true })).toBeVisible({ timeout: 15000 });
      await expect(title).toBeAttached({ timeout: 15000 });
      for (const width of [1100, 1280, 1366, 1440, 1536]) {
        await page.setViewportSize({ width, height: 900 });
        expect((await title.boundingBox())!.width, `the title at ${width}`).toBeGreaterThan(120);
        expect(await isWhole(), `the title is cut at ${width}`).toBe(true);
      }

      await api.setPreference(request, testUser.token, 'agent_dock_open', false);
      await api.setPreference(request, testUser.token, 'fontSize', 'large');
      await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
      await page.setViewportSize({ width: 1280, height: 900 });
      await page.goto(path);
      await expect(page.getByRole('columnheader', { name: 'Status', exact: true })).toBeVisible({ timeout: 15000 });
      await expect.poll(() => page.evaluate(() => getComputedStyle(document.documentElement).fontSize)).toBe('19.4px');
      expect((await title.boundingBox())!.width).toBeGreaterThan(200);
    });
  });

  test('on a phone and a tablet each row shows the number, the whole title and the state', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      await page.goto(`/d/projects/${testProject.key}/issues`);
      const title = page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true });
      const row = page.getByRole('row').filter({ has: title });
      await expect(row).toBeVisible({ timeout: 15000 });
      // Beside the sidebar the columns of fixed width took the whole table up to about 850px, and the title had none.
      for (const width of [360, 640, 768, 900, 1024, 1279]) {
        await page.setViewportSize({ width, height: 900 });
        expect((await title.boundingBox())!.width, `the title at ${width}`).toBeGreaterThan(90);
        expect(await title.evaluate((el) => el.scrollWidth <= el.clientWidth + 1 && el.scrollHeight <= el.clientHeight + 1), `the title is cut at ${width}`).toBe(true);
        await expect(row.getByText(`${repo.name}#1`, { exact: true }), `the number at ${width}`).toBeInViewport({ ratio: 1 });
        await expect(row.getByText('Open', { exact: true }), `the state at ${width}`).toBeInViewport({ ratio: 1 });
      }
    });
  });

  test('the sidebar opens Issues', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await waitForPageReady(page);
    await page.locator('nav.hidden.sm\\:block').getByRole('link', { name: 'Issues', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/issues$`));
    await expect(page.getByRole('heading', { name: 'Issues', exact: true })).toBeVisible();
  });

  test("a customer and a stranger cannot read the project's issues", async ({ request, testUser, testProject }) => {
    const suffix = randomUUID().slice(0, 8);
    const customer = await api.createUser(request, getAdminToken(), `e2e-cust-${suffix}@test.local`, `E2E Customer ${suffix}`);
    const stranger = await api.createUser(request, getAdminToken(), `e2e-stranger-${suffix}@test.local`, `E2E Stranger ${suffix}`);
    try {
      await api.addMember(request, testUser.token, testProject.key, customer.user.id, 'customer');
      await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
        const path = `${BASE_URL}/api/v1/default/projects/${testProject.key}/issues`;
        for (const [label, email, password] of [
          ['customer', customer.user.email, customer.temporary_password],
          ['stranger', stranger.user.email, stranger.temporary_password],
        ]) {
          // Same sign-in as the testUser fixture: change the temporary password first.
          const temp = await api.login(request, email, password);
          await api.changePassword(request, temp.token, password, 'E2eTestPass123!');
          const { token } = await api.login(request, email, 'E2eTestPass123!');
          for (const route of ['', '/summary', '/filters', `/${repo.id}/1`]) {
            const res = await request.get(`${path}${route}`, { headers: { Authorization: `Bearer ${token}` } });
            expect(res.status(), `${label} GET issues${route}`).toBe(404);
          }
        }
      });
    } finally {
      await api.deactivateUser(request, getAdminToken(), customer.user.id).catch(() => {});
      await api.deactivateUser(request, getAdminToken(), stranger.user.id).catch(() => {});
    }
  });

  test('an issue page shows the issue, its thread and a link to GitHub', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      await page.goto(`/d/projects/${testProject.key}/issues`);
      await waitForPageReady(page);
      await page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true }).click();
      await expect(page).toHaveURL(new RegExp(`/issues/${repo.id}/1$`));
      await expect(page.getByRole('heading', { level: 1, name: 'Login returns 500 on expired token' })).toBeVisible();
      await expect(page.getByText(`${repo.name}#1`, { exact: true })).toBeVisible();
      await expect(page.getByText('Open', { exact: true })).toBeVisible();
      const gh = page.getByRole('link', { name: 'Open on GitHub', exact: true });
      await expect(gh).toHaveAttribute('href', `https://github.com/weaver-e2e/${repo.name}/issues/1`);
      await expect(gh).toHaveAttribute('target', '_blank');
      await expect(page.getByRole('listitem').filter({ hasText: 'Wait for the token to expire' })).toBeVisible();
      await expect(page.locator('strong', { hasText: 'Expected:' })).toBeVisible();
      await expect(page.getByText('A read-only copy. Reply or edit on GitHub.')).toBeVisible();
      await expect(page.getByRole('heading', { level: 2, name: '2 comments' })).toBeVisible();
      await expect(page.getByRole('article')).toHaveText([/First/, /Second/]);

      await page.getByRole('link', { name: 'Back to issues', exact: true }).click();
      await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/issues$`));

      await page.goto(`/d/projects/${testProject.key}/issues/${repo.id}/2`);
      await expect(page.getByRole('heading', { level: 1, name: 'Dark mode toggle' })).toBeVisible();
      await expect(page.getByText('Closed', { exact: true })).toBeVisible();
      await expect(page.getByRole('heading', { level: 2, name: '1 comment', exact: true })).toBeVisible();
      await expect(page.getByRole('article')).toHaveText([/Late/]);
    });
  });

  test("issue text can't use the reader's login or run script", async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const probes: string[] = [];
      page.on('request', (r) => {
        if (r.url().includes('issue-body-probe') || r.url().includes('evil.example')) probes.push(r.url());
      });
      page.on('dialog', (d) => { probes.push(`dialog: ${d.message()}`); void d.dismiss(); });
      await page.goto(`/d/projects/${testProject.key}/issues/${repo.id}/1`);
      await expect(page.getByRole('listitem').filter({ hasText: 'Wait for the token to expire' })).toBeVisible();
      await expect(page.getByText('a local path')).toBeVisible();
      await expect(page.getByText('a protocol-relative link')).toBeVisible();
      await expect(page.getByText('probe image')).toBeVisible();
      await expect(page.getByText('click me')).toBeVisible();
      await page.getByText('click me').click();

      // Nothing was fetched, and nothing but the docs link is a link.
      await page.waitForTimeout(2000); // a stray fetch starts just after the body shows
      expect(probes).toEqual([]);
      await expect(page.locator('img[alt="probe image"], img[alt="html probe"]')).toHaveCount(0);
      await expect(page.locator('a[href^="javascript:"], a[href^="/api/"], a[href^="//"]')).toHaveCount(0);

      const docs = page.getByRole('link', { name: 'the docs', exact: true });
      await expect(docs).toHaveAttribute('href', 'https://example.com/docs');
      await expect(docs).toHaveAttribute('rel', /noopener/);
      await expect(docs).toHaveAttribute('target', '_blank');
      await expect(page.getByRole('link', { name: 'a local path' })).toHaveCount(0);
      await expect(page.getByRole('link', { name: 'a protocol-relative link' })).toHaveCount(0);
    });
  });

  test('an unknown issue and a malformed address show not found', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const missing = page.waitForResponse((r) => r.url().includes('/api/v1/') && r.url().endsWith(`/issues/${repo.id}/999`));
      await page.goto(`/d/projects/${testProject.key}/issues/${repo.id}/999`);
      expect((await missing).status()).toBe(404);
      await expect(page.getByText('Issue not found.')).toBeVisible();
      await expect(page.getByRole('link', { name: 'Back to issues', exact: true })).toBeVisible();

      const asked: string[] = [];
      page.on('request', (r) => { if (r.url().includes('/issues/not-a-uuid')) asked.push(r.url()); });
      await page.goto(`/d/projects/${testProject.key}/issues/not-a-uuid/1`);
      await expect(page.getByText('Issue not found.')).toBeVisible();
      await page.waitForTimeout(2000);
      expect(asked.filter((u) => u.includes('/api/'))).toEqual([]);
    });
  });
});
