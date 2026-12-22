import { randomUUID } from 'crypto';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { Locator, Page } from '@playwright/test';

// The admin pages where a phone, or a laptop's narrow column beside the sidebar, squeezed names to a letter or two,
// drew controls over each other or slid the page sideways, and controls that had no name (ADEVT-1808). The tests look
// at the pages as the setup admin and save nothing there.
const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [
        {
          origin: process.env.BASE_URL || 'http://localhost:5173',
          localStorage: [{ name: 'weaver_token', value: getAdminToken() }],
        },
      ],
    };
    await use(state as never);
  },
});

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

/** Whether an element that cuts its text with an ellipsis shows all of it. */
const showsWhole = (target: Locator) => target.evaluate((el) => el.scrollWidth <= el.clientWidth + 1);

const width = async (target: Locator) => (await target.boundingBox())!.width;

/** Searches the directory for one person and returns their name in the only row left. */
async function findUser(page: Page, name: string, searchLabel = 'Search users...') {
  await page.goto('/admin/directory');
  await page.getByPlaceholder(searchLabel, { exact: true }).fill(name);
  const shown = page.getByText(name, { exact: true }).filter({ visible: true });
  await expect(shown).toBeVisible({ timeout: 15000 });
  // The search waits for a pause in typing, so the name shows among everybody else's first. Each row shows one email.
  await expect(page.getByRole('main').getByText('@').filter({ visible: true })).toHaveCount(1);
  return shown;
}

test.describe('Admin pages on a phone', () => {
  test.use({ viewport: { width: 360, height: 740 } });

  test('the strip of sections offers Labels and Agents, and shows the one that is open', async ({ page }) => {
    for (const [path, name] of [['labels', 'Labels'], ['assistant-agents', 'Agents']]) {
      await page.goto(`/admin/${path}`);
      const link = page.getByRole('main').getByRole('navigation').getByRole('link', { name, exact: true });
      await expect(link).toHaveAttribute('aria-current', 'page', { timeout: 15000 });
      await expect(link).toBeInViewport({ ratio: 1 });
    }
  });

  test('Integrations, Features and System API Keys keep their buttons on the screen', async ({ page }) => {
    await page.goto('/admin/integrations');
    const app = page.getByRole('region', { name: 'GitHub App', exact: true });
    await expect(app.getByRole('link', { name: 'Install on GitHub', exact: true })).toBeVisible({ timeout: 15000 });
    expect(await sidewaysRange(page), 'Integrations slides sideways').toBeLessThanOrEqual(0);
    expect(await width(app.getByText(/^Let namespaces sync private repositories/))).toBeGreaterThan(200);

    await page.goto('/admin/features');
    await expect(page.getByTestId('assistant-model-input')).toBeVisible({ timeout: 15000 });
    expect(await sidewaysRange(page), 'Features slides sideways').toBeLessThanOrEqual(0);

    await page.goto('/admin/api-keys');
    const access = page.getByTestId('resource-items').getByRole('button', { name: 'Read & Write', exact: true });
    await expect(access).toBeVisible({ timeout: 15000 });
    expect(await sidewaysRange(page), 'System API Keys slides sideways').toBeLessThanOrEqual(0);
    // One line of text, not three.
    expect((await access.boundingBox())!.height).toBeLessThan(40);
  });

  test("a user's panel shows whole project names and room to pick another project", async ({ page, request }) => {
    const adminToken = getAdminToken();
    const id = randomUUID().slice(0, 4).toUpperCase();
    const person = `Panel Person ${id}`;
    const { user } = await api.createUser(request, adminToken, `panel-${id.toLowerCase()}@test.local`, person);
    const joined = { key: `J${id}`, name: `Customer Web Application Platform ${id}` };
    const other = { key: `K${id}`, name: `Billing and Invoices ${id}` };
    try {
      await api.createProject(request, adminToken, joined.key, joined.name);
      await api.addMember(request, adminToken, joined.key, user.id, 'member');
      await api.createProject(request, adminToken, other.key, other.name);

      await (await findUser(page, person)).click();
      const project = page.getByText(joined.name, { exact: true });
      await expect(project).toBeVisible();
      expect(await showsWhole(project), 'the project name is cut').toBe(true);

      const selects = page.getByRole('main').locator('select').filter({ visible: true });
      const pick = selects.filter({ has: page.locator('option', { hasText: 'Select a project...' }) });
      await expect(pick).toBeVisible();
      expect(await selects.evaluateAll((all) => all.filter((el) => (el as HTMLSelectElement).options.length === 0).length)).toBe(0);

      await pick.selectOption({ label: `${other.key} — ${other.name}` });
      // The project's roles join the form, and the project stays readable beside them.
      await expect(selects.filter({ has: page.locator('option', { hasText: 'Viewer' }) })).toHaveCount(2);
      expect(await width(pick)).toBeGreaterThan(150);
      expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
    } finally {
      await api.deleteProject(request, adminToken, joined.key).catch(() => {});
      await api.deleteProject(request, adminToken, other.key).catch(() => {});
      await api.deactivateUser(request, adminToken, user.id).catch(() => {});
    }
  });
});

test.describe('Admin pages beside the sidebar on a tablet', () => {
  test.use({ viewport: { width: 768, height: 900 } });

  test("a user's row in the directory shows the name and keeps its controls apart", async ({ page, testUser }) => {
    const name = await findUser(page, testUser.displayName);
    expect(await showsWhole(name), 'the name is cut').toBe(true);
    await expect(name).toBeInViewport({ ratio: 1 });

    // The innermost div holding both the name and the Active button is the row.
    const row = page
      .locator('div')
      .filter({ has: name })
      .filter({ has: page.getByRole('button', { name: 'Active', exact: true }) })
      .last();
    const overlapping = await row.locator('input, select, button').filter({ visible: true }).evaluateAll((controls) => {
      const boxes = controls.map((el) => el.getBoundingClientRect());
      return boxes.flatMap((a, i) =>
        boxes.slice(i + 1).filter(
          (b) =>
            Math.min(a.right, b.right) - Math.max(a.left, b.left) > 1 &&
            Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 1,
        ),
      ).length;
    });
    expect(overlapping, 'controls drawn over each other').toBe(0);
  });

  test("an agent's name is whole in the list of agents", async ({ page }) => {
    await page.goto('/admin/assistant-agents');
    const name = page.getByRole('list', { name: 'Agents', exact: true }).getByText('Assistant', { exact: true });
    await expect(name).toBeVisible({ timeout: 15000 });
    expect(await showsWhole(name)).toBe(true);
  });
});

test.describe('Names and languages on the admin pages', () => {
  test('the sign-in switches and the buttons of a user row say what they are', async ({ page, request, testUser }) => {
    await page.goto('/admin/authentication');
    for (const name of ['Email/Password Login', 'Email Registration', 'OAuth Sign-up']) {
      await expect(page.getByRole('switch', { name, exact: true })).toBeVisible({ timeout: 15000 });
    }

    // The panel offers projects only while there is one that the person is not in, and a new database has none.
    const key = `S${randomUUID().slice(0, 4).toUpperCase()}`;
    await api.createProject(request, getAdminToken(), key, `Someone else's ${key}`);
    try {
      await findUser(page, testUser.displayName);
      await expect(page.getByRole('button', { name: 'Reset Password', exact: true })).toBeVisible();
      const open = page.getByRole('button', { name: testUser.displayName, exact: true });
      await expect(open).toHaveAttribute('aria-expanded', 'false');
      await open.press('Enter');
      await expect(open).toHaveAttribute('aria-expanded', 'true');
      await expect(page.getByRole('combobox', { name: 'Add to project', exact: true })).toBeVisible();
    } finally {
      await api.deleteProject(request, getAdminToken(), key).catch(() => {});
    }
  });

  test('the last sign-in follows the language', async ({ page, testUser }) => {
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
    await findUser(page, testUser.displayName, 'Benutzer suchen...');
    // The user signed in for this test.
    await expect(page.getByText('heute', { exact: true }).filter({ visible: true })).toBeVisible();
    await expect(page.getByText('Today', { exact: true })).toHaveCount(0);
  });
});

test.describe('Admin pages that cut or ran together', () => {
  const inLanguage = (page: Page, language: string, font?: string) =>
    page.addInitScript(([lang, size]) => {
      localStorage.setItem('weaver_language', lang!);
      if (size) localStorage.setItem('weaver_font_size', size);
    }, [language, font]);

  /** The directory in French, down to one person's row. */
  async function frenchRow(page: Page, displayName: string) {
    const name = await findUser(page, displayName, 'Rechercher des utilisateurs...');
    const role = page.getByRole('combobox', { name: 'Rôle', exact: true }).filter({ visible: true });
    return { role, row: page.locator('div').filter({ has: name }).filter({ has: role }).last() };
  }

  /**
   * A person's role in French at each width of each font size: whole, and clear of the controls beside it. A header row
   * stands only over the table; where its controls would touch each other, the rows stack instead (`table` is false).
   */
  async function expectRoleClear(page: Page, displayName: string, fonts: [font: string, sizes: [width: number, table: boolean][]][]) {
    const heading = page.getByRole('main').getByText('Rôle', { exact: true }).filter({ visible: true });
    for (const [font, sizes] of fonts) {
      await inLanguage(page, 'fr', font);
      await page.setViewportSize({ width: 1280, height: 900 });
      const { role, row } = await frenchRow(page, displayName);
      for (const [width, table] of sizes) {
        await page.setViewportSize({ width, height: 900 });
        const at = `at ${width}, ${font} font`;
        await expect(heading, `the table ${at}`).toHaveCount(table ? 1 : 0);
        // As wide as the select would be with no limit on it: narrower, it cuts "Administrateur".
        const missing = await role.evaluate((el) => {
          const free = el.cloneNode(true) as HTMLElement;
          free.style.maxWidth = 'none';
          free.style.position = 'absolute';
          document.body.append(free);
          const wanted = free.getBoundingClientRect().width;
          free.remove();
          return wanted - el.getBoundingClientRect().width;
        });
        expect(missing, `the role is cut ${at}`).toBeLessThanOrEqual(1);
        const overlap = await row.locator('input, select, button').filter({ visible: true }).evaluateAll((controls) => {
          const boxes = controls.map((el) => el.getBoundingClientRect()).sort((a, b) => a.left - b.left);
          return Math.max(...boxes.slice(1).map((b, i) => boxes[i].right - b.left));
        });
        expect(overlap, `controls drawn over each other ${at}`).toBeLessThanOrEqual(0);
      }
    }
  }

  test("a user's role is whole in French and clear of the controls beside it, in the table and in the stacked rows", async ({ page, testUser }) => {
    test.setTimeout(60_000);
    await expectRoleClear(page, testUser.displayName, [['normal', [[1280, true], [1180, false]]], ['large', [[1366, true], [1280, false]]]]);
  });

  test.describe('on a touch screen, whose fields have larger text', () => {
    test.use({ hasTouch: true });

    test("a user's role is whole in French and clear of the controls beside it, and stacked rows keep the limits", async ({ page, testUser }) => {
      test.setTimeout(60_000);
      await expectRoleClear(page, testUser.displayName, [['normal', [[1440, true], [1280, false]]], ['large', [[1536, true], [1366, false]]]]);
      // At a width where a mouse has the table, with the limits in its row.
      await page.getByRole('button', { name: testUser.displayName, exact: true }).filter({ visible: true }).click();
      await expect(page.getByRole('spinbutton').filter({ visible: true }).first()).toBeVisible();
    });
  });

  test("a change in a user's row is answered with a tick that can be seen", async ({ page, testUser }) => {
    // Nothing is saved: the test user stays who they are.
    await page.route(/\/api\/v1\/admin\/users\/[^/?]+$/, (route) =>
      route.request().method() === 'PATCH' ? route.fulfill({ json: { data: {} } }) : route.fallback());
    await page.setViewportSize({ width: 1280, height: 900 });
    await inLanguage(page, 'fr');
    const { role, row } = await frenchRow(page, testUser.displayName);
    const tick = row.locator('svg.lucide-check');

    const limit = row.getByRole('spinbutton', { name: 'Max projets', exact: true });
    await limit.fill('7');
    await limit.press('Enter');
    // Beside a full column the tick was in the page, and 0 pixels wide.
    expect(await width(tick), 'the tick after a new limit').toBeGreaterThan(12);
    await expect(tick).toHaveCount(0);

    await role.selectOption('admin');
    expect(await width(tick), 'the tick after a new role').toBeGreaterThan(12);
  });

  test('the table of namespaces ends a long slug in dots, and on a tablet keeps its names and scrolls', async ({ page }) => {
    const slug = `customer-success-and-operations-${randomUUID().slice(0, 4)}`;
    await page.route(/\/api\/v1\/admin\/namespaces(\?|$)/, async (route) => {
      const answer = await route.fetch();
      const body = await answer.json();
      const row = { ...body.data[0], id: randomUUID(), slug, display_name: 'Customer Success', is_default: false };
      await route.fulfill({ response: answer, json: { ...body, data: [row] } });
    });
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto('/admin/directory?tab=namespaces');
    const shown = page.getByRole('cell').getByText(slug, { exact: true });
    await expect(shown).toBeVisible({ timeout: 15000 });
    expect(await showsWhole(shown), 'the slug is too short for this test').toBe(false);
    expect(await shown.evaluate((el) => getComputedStyle(el).textOverflow)).toBe('ellipsis');
    await shown.hover();
    await expect(page.getByRole('tooltip')).toHaveText(slug);

    await page.setViewportSize({ width: 768, height: 900 });
    // The name's column had no width left here.
    const names = page.getByRole('columnheader', { name: /^Display name/i });
    await expect.poll(() => width(names)).toBeGreaterThan(150);
    const created = page.getByRole('columnheader', { name: /^Created/ });
    await created.scrollIntoViewIfNeeded();
    await expect(created).toBeInViewport({ ratio: 0.95 });
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });

  test("the directory's headings are whole and stay apart in the longest languages, on a small laptop and at the Large font size too", async ({ page }) => {
    test.setTimeout(120_000);
    for (const [language, last] of [['de', 'Erstellt'], ['es', 'Creado'], ['pt', 'Criado'], ['fr', 'Créé']]) {
      for (const font of ['normal', 'large']) {
        await inLanguage(page, language, font);
        for (const tab of ['projects', 'namespaces']) {
          await page.goto(`/admin/directory?tab=${tab}`);
          await expect(page.getByRole('columnheader', { name: last })).toBeVisible({ timeout: 15000 });
          for (const width of [1180, 1280]) {
            await page.setViewportSize({ width, height: 900 });
            const faults = await page.getByRole('columnheader').evaluateAll((cells) => {
              const found: string[] = [];
              let before: { word: string; end: number } | undefined;
              for (const cell of cells) {
                const label = cell.querySelector('span span')!;
                const word = label.textContent!;
                const end = cell.querySelector('svg')!.getBoundingClientRect().right;
                if (label.scrollWidth > label.clientWidth) found.push(`${word} is cut`);
                if (end > cell.getBoundingClientRect().right + 0.5) found.push(`the arrow of ${word} leaves its cell`);
                if (before && label.getBoundingClientRect().left - before.end < 4) found.push(`${before.word} runs into ${word}`);
                before = { word, end };
              }
              return found;
            });
            expect(faults, `${language}, ${tab} at ${width}, ${font} font`).toEqual([]);
          }
        }
      }
    }

    // The users' headings break onto a second line, and the longest word there was still wider than its column. The
    // limit on namespaces has a column only where namespaces are on, which this answers without changing the setting.
    await page.route('**/api/v1/settings/public', async (route) => {
      const answer = await route.fetch();
      const body = await answer.json();
      await route.fulfill({ response: answer, json: { ...body, data: { ...body.data, namespaces_enabled: true } } });
    });
    for (const [font, width] of [['normal', 1280], ['large', 1366]] as const) {
      await inLanguage(page, 'de', font);
      await page.setViewportSize({ width, height: 900 });
      await page.goto('/admin/directory');
      const projects = page.getByRole('button', { name: 'Max. Projekte', exact: true });
      await expect(projects).toBeVisible({ timeout: 15000 });
      const arrow = (await projects.locator('svg').boundingBox())!;
      const namespaces = (await page.getByRole('button', { name: 'Max. Namensräume', exact: true }).locator('span').boundingBox())!;
      expect(namespaces.x - (arrow.x + arrow.width), `Projekte runs into Namensräume, ${font} font`).toBeGreaterThan(4);
    }
  });

  test('a custom range of the log says which field is From and which is To', async ({ page }) => {
    await page.goto('/admin/logs');
    await page.getByRole('combobox', { name: 'Time range', exact: true }).selectOption({ label: 'Custom range' });
    for (const name of ['From', 'To']) {
      const label = page.getByRole('main').getByText(name, { exact: true });
      await expect(label).toBeVisible({ timeout: 15000 });
      const field = (await page.getByLabel(name, { exact: true }).boundingBox())!;
      const text = (await label.boundingBox())!;
      expect(field.x - (text.x + text.width), `${name} is not beside its field`).toBeGreaterThanOrEqual(0);
      expect(field.x - (text.x + text.width), `${name} is far from its field`).toBeLessThan(40);
    }
    // The smallest phone: the label and a field of a set width were together wider than the page.
    await page.setViewportSize({ width: 320, height: 740 });
    for (const name of ['From', 'To']) {
      const field = (await page.getByLabel(name, { exact: true }).boundingBox())!;
      expect(field.x + field.width, `${name} ends past the edge`).toBeLessThanOrEqual(320);
    }
    expect(await sidewaysRange(page), 'the log slides sideways').toBeLessThanOrEqual(0);
  });

  test('a phone keeps a setting apart from its switch and the assistant card on the page', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 });
    /** The room between the text of a setting and the switch after it. */
    const gap = (control: Locator) =>
      control.evaluate((el) => {
        const text = document.createRange();
        text.selectNodeContents(el.previousElementSibling!);
        return el.getBoundingClientRect().left - Math.max(...[...text.getClientRects()].map((r) => r.right));
      });
    await page.goto('/admin/authentication');
    const signUp = page.getByRole('switch', { name: 'OAuth Sign-up', exact: true });
    await expect(signUp).toBeVisible({ timeout: 15000 });
    expect(await gap(signUp)).toBeGreaterThan(10);

    await inLanguage(page, 'de');
    await page.goto('/admin/features');
    const model = page.getByTestId('assistant-model-input');
    await expect(model).toBeVisible({ timeout: 15000 });
    expect(await width(model)).toBeGreaterThan(150);
    expect(await sidewaysRange(page), 'Features slides sideways in German').toBeLessThanOrEqual(0);

    await page.setViewportSize({ width: 320, height: 740 });
    const search = (await page.getByRole('switch', { name: 'Semantische Suche', exact: true }).boundingBox())!;
    expect(search.x + search.width, 'the Semantic Search switch ends past the edge').toBeLessThanOrEqual(320);
  });

  test('a phone types a host and a clone address as they are, without a capital', async ({ page }) => {
    await page.goto('/admin/integrations');
    await page.getByRole('heading', { name: 'SMTP' }).click();
    await expect(page.getByLabel('SMTP Host', { exact: true })).toHaveAttribute('autocapitalize', 'none');
    await page.goto('/d/settings?tab=repositories');
    await page.getByRole('button', { name: 'Add repository', exact: true }).click();
    const address = page.getByRole('dialog').getByRole('textbox', { name: 'Repository', exact: true });
    await expect(address).toHaveAttribute('autocapitalize', 'none');
  });

  test("a system key's Rename has a tooltip, and the delete dialog's text starts under its title", async ({ page, request }) => {
    const name = `padding-${randomUUID().slice(0, 8)}`;
    const key = await api.createSystemAPIKey(request, getAdminToken(), name, ['items:r']);
    try {
      await page.goto('/admin/api-keys');
      // The innermost div holding both the key's name and a Rename button is its row.
      const row = page
        .locator('div')
        .filter({ has: page.getByText(name, { exact: true }) })
        .filter({ has: page.getByRole('button', { name: 'Rename', exact: true }) })
        .last();
      await row.getByRole('button', { name: 'Rename', exact: true }).hover();
      await expect(page.getByRole('tooltip')).toHaveText('Rename');
      await row.getByRole('button', { name: 'Delete', exact: true }).click();
      const dialog = page.getByRole('dialog');
      const title = (await dialog.getByRole('heading').boundingBox())!;
      const text = (await dialog.getByRole('paragraph').filter({ hasText: name }).boundingBox())!;
      expect(Math.abs(text.x - title.x)).toBeLessThanOrEqual(1);
    } finally {
      await api.deleteSystemAPIKey(request, getAdminToken(), key.id);
    }
  });
});
