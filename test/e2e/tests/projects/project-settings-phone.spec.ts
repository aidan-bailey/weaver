import { randomUUID } from 'crypto';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { APIRequestContext, Locator, Page } from '@playwright/test';

// A project's pages on a phone: rows that squeezed a name to a letter or two, pushed a control off the
// screen or slid the whole page sideways, and icon-only buttons with no name (ADEVT-1808).

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

const box = async (target: Locator) => (await target.boundingBox())!;

/** Whether an element that cuts its text with an ellipsis shows all of it. */
const showsWhole = (target: Locator) => target.evaluate((el) => el.scrollWidth <= el.clientWidth + 1);

const randomKey = () => `P${randomUUID().slice(0, 4).toUpperCase()}`;

/** Creates a user and adds them to a project of `ownerToken`'s user. */
async function addPerson(request: APIRequestContext, ownerToken: string, projectKey: string, displayName: string) {
  const { user } = await api.createUser(request, getAdminToken(), `phone-${randomUUID().slice(0, 8)}@test.local`, displayName);
  await api.addMember(request, ownerToken, projectKey, user.id, 'member');
  return user;
}

test.describe('Project pages on a phone', () => {
  test.use({ viewport: { width: 360, height: 740 } });

  test('a card on the Projects page keeps its role on the screen beside a long name', async ({ page, request, testUser }) => {
    const name = `Customer Web Application Platform and Services ${randomUUID().slice(0, 4)}`;
    await api.createProject(request, testUser.token, randomKey(), name);
    await page.goto('/d/projects');
    const card = page.getByRole('link').filter({ hasText: name }).filter({ visible: true });
    await expect(card).toBeVisible({ timeout: 15000 });
    await expect(card.getByText('Owner', { exact: true })).toBeInViewport({ ratio: 1 });
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });

  test('Add user finds a person by a name that can be read, and its role menu stays on the screen', async ({ page, request, testUser, testProject }) => {
    // The search lists only people who share a project with the searcher.
    const otherKey = randomKey();
    await api.createProject(request, testUser.token, otherKey, 'Other project');
    const name = `Marguerite Dupont ${randomUUID().slice(0, 4)}`;
    await addPerson(request, testUser.token, otherKey, name);

    await page.goto(`/d/projects/${testProject.key}/settings?tab=users`);
    const search = page.getByPlaceholder('Search people and agents…');
    await expect(search).toBeVisible({ timeout: 15000 });
    await search.fill(name);
    const match = page.getByRole('button', { name: new RegExp(name) });
    await expect(match).toBeVisible();
    expect(await showsWhole(match.getByText(name, { exact: true }))).toBe(true);
    await match.click();

    const role = page.getByRole('button', { name: 'Member', exact: true });
    const searchBox = await box(search);
    expect((await box(role)).y).toBeGreaterThanOrEqual(searchBox.y + searchBox.height);
    await role.click();
    await expect(page.getByRole('button', { name: /^Owner\s*Full control/ })).toBeInViewport({ ratio: 1 });
    await page.getByRole('button', { name: /^Viewer\s*Read-only/ }).click();
    await expect(page.getByRole('button', { name: 'Viewer', exact: true })).toBeVisible();
  });

  test('labels, skills and variables show their whole names above their buttons', async ({ page, request, testUser, testProject }) => {
    const label = 'needs-product-decision';
    const skill = 'triage-customer-reports';
    const variable = 'ARTIFACT_REGISTRY_CREDENTIALS_PRODUCTION';
    await api.createProjectLabel(request, testUser.token, testProject.key, { name: label, color: '#d97706' });
    await api.createAssistantSkill(request, testUser.token, `/default/projects/${testProject.key}/assistant-skills`, {
      name: skill, description: 'Sort new customer tickets by urgency', body: 'Read each ticket.',
    });
    await api.createAgentEnvVar(request, testUser.token, `/default/projects/${testProject.key}/agent-env`, {
      name: variable, value: 'x', secret: true,
    });

    for (const [tab, name] of [['labels', label], ['assistantSkills', `/${skill}`]]) {
      await page.goto(`/d/projects/${testProject.key}/settings?tab=${tab}`);
      const row = page.getByRole('listitem').filter({ hasText: name });
      await expect(row).toBeVisible({ timeout: 15000 });
      expect(await showsWhole(row.getByText(name, { exact: true })), `${name} is cut`).toBe(true);
      await expect(row.getByRole('button', { name: 'Delete', exact: true })).toBeInViewport({ ratio: 1 });
    }

    // A variable's name has no space or hyphen to break at.
    await page.goto(`/d/projects/${testProject.key}/settings?tab=agentEnv`);
    const row = page.getByRole('listitem').filter({ hasText: variable });
    await expect(row).toBeVisible({ timeout: 15000 });
    const rowBox = await box(row);
    const nameBox = await box(row.getByText(variable, { exact: true }));
    expect(nameBox.x + nameBox.width).toBeLessThanOrEqual(rowBox.x + rowBox.width);
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });

  test('the on-call calendar keeps Today on the screen, names its month arrows and ends a cut name in dots', async ({ page, request, testUser, testProject }) => {
    const name = `Aleksandra Konstantinopoulou ${randomUUID().slice(0, 4)}`;
    const person = await addPerson(request, testUser.token, testProject.key, name);
    const team = await api.createTeam(request, testUser.token, testProject.key, { name: 'Phone team' });
    await api.addTeamMember(request, testUser.token, testProject.key, team.id, testUser.id);
    await api.addTeamMember(request, testUser.token, testProject.key, team.id, person.id);
    await api.createOncallRotation(request, testUser.token, testProject.key, team.id, {
      period_days: 7,
      rotation_time: '12:00:00',
      timezone: 'UTC',
      start_date: new Date().toISOString().slice(0, 10),
      member_ids: [testUser.id, person.id],
    });

    await page.goto(`/d/projects/${testProject.key}/teams/${team.id}?tab=oncall`);
    const today = page.getByRole('button', { name: 'Today', exact: true });
    await expect(today).toBeVisible({ timeout: 15000 });
    await expect(today).toBeInViewport({ ratio: 1 });
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);

    // Next month is a full month of the rotation, whatever day the test runs on.
    const [thisMonth, nextMonth] = await page.evaluate(() => {
      const now = new Date();
      return [0, 1].map((n) =>
        new Date(now.getFullYear(), now.getMonth() + n).toLocaleDateString(undefined, { month: 'long', year: 'numeric' }));
    });
    await page.getByRole('button', { name: 'Next month', exact: true }).click();
    await expect(page.getByText(nextMonth, { exact: true })).toBeVisible();

    // text-overflow draws no dots on a flex element's own text.
    const cutNames = () =>
      page.getByText(name, { exact: true }).evaluateAll((els) =>
        els.filter((el) => el.scrollWidth > el.clientWidth + 1).map((el) => {
          const style = getComputedStyle(el);
          return style.textOverflow === 'ellipsis' && !style.display.includes('flex') ? 'dots' : 'cut mid-letter';
        }));
    await expect.poll(async () => (await cutNames()).length, { timeout: 10000 }).toBeGreaterThan(0);
    expect(await cutNames()).not.toContain('cut mid-letter');

    await page.getByRole('button', { name: 'Previous month', exact: true }).click();
    await expect(page.getByText(thisMonth, { exact: true })).toBeVisible();
  });

  test('the overview keeps a long member name in its card and gives roles in the reader\'s language', async ({ page, request, testUser, testProject }) => {
    const name = `Aleksandra Konstantinopoulou-Weber ${randomUUID().slice(0, 8)}`;
    await addPerson(request, testUser.token, testProject.key, name);
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
    await page.goto(`/d/projects/${testProject.key}`);

    const member = page.getByRole('main').getByText(name, { exact: true });
    await expect(member).toBeVisible({ timeout: 15000 });
    await expect(page.getByRole('main').getByText('Eigentümer', { exact: true })).toBeVisible();
    await expect(page.getByRole('main').getByText('Mitglied', { exact: true })).toBeVisible();
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });

  test('the icon buttons and fields of Users and Invites have names', async ({ page, request, testUser, testProject }) => {
    await addPerson(request, testUser.token, testProject.key, `Named Member ${randomUUID().slice(0, 4)}`);
    await api.createInvite(request, testUser.token, testProject.key, 'member');
    const dialog = page.getByRole('dialog');

    // The only owner's own button is disabled.
    await page.goto(`/d/projects/${testProject.key}/settings?tab=users`);
    await page.getByRole('button', { name: 'Remove Member', exact: true, disabled: false }).click();
    await expect(dialog.getByRole('heading', { name: 'Remove Member', exact: true })).toBeVisible();

    await page.goto(`/d/projects/${testProject.key}/settings?tab=invites`);
    await expect(page.getByRole('button', { name: 'Copy link', exact: true })).toBeVisible({ timeout: 15000 });
    await expect(page.getByRole('combobox', { name: 'Role', exact: true })).toHaveValue('member');
    await expect(page.getByRole('combobox', { name: 'Expires', exact: true })).toBeVisible();
    await expect(page.getByRole('spinbutton', { name: 'Max uses', exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Revoke Invite Link', exact: true }).click();
    await expect(dialog.getByRole('heading', { name: 'Revoke Invite Link', exact: true })).toBeVisible();
  });
});

test.describe('Project settings in other languages', () => {
  /** Where the text itself is drawn, which can be wider than the element that holds it. */
  const textBox = (target: Locator) =>
    target.evaluate((el) => {
      const range = document.createRange();
      range.selectNodeContents(el);
      const { left, right, top, bottom } = range.getBoundingClientRect();
      return { left, right, top, bottom };
    });

  test('on the narrowest phone the German names of the key and the name are drawn apart', async ({ page, testProject }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
    await page.goto(`/d/projects/${testProject.key}/settings`);
    const key = page.locator('label').filter({ hasText: /^Projektschlüssel$/ });
    const name = page.locator('label').filter({ hasText: /^Projektname$/ });
    await expect(name).toBeVisible({ timeout: 15000 });
    const [a, b] = [await textBox(key), await textBox(name)];
    expect(a.right <= b.left || a.bottom <= b.top, `the key at ${JSON.stringify(a)}, the name at ${JSON.stringify(b)}`).toBe(true);
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);

    // With room for both, they stand side by side as before.
    await page.setViewportSize({ width: 768, height: 1024 });
    await expect.poll(async () => (await textBox(name)).top - (await textBox(key)).top).toBe(0);
  });

  test('in Arabic the mark that says a row is you stands off your name', async ({ page, testUser, testProject }) => {
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'ar'));
    await page.goto(`/d/projects/${testProject.key}/settings?tab=users`);
    const row = page.getByTestId(`member-row-${testUser.id}`);
    const mark = row.getByText('(أنت)', { exact: true });
    await expect(mark).toBeVisible({ timeout: 15000 });
    // The name is bare text just before the mark.
    const gap = await mark.evaluate((you) => {
      const name = document.createRange();
      name.selectNode(you.previousSibling!);
      return { name: name.toString(), px: name.getBoundingClientRect().left - you.getBoundingClientRect().right };
    });
    expect(gap.name).toBe(testUser.displayName);
    expect(gap.px).toBeGreaterThanOrEqual(3);
  });

  test('in Arabic the arrow beside a long row of escalation recipients stands where the row goes on', async ({ page, request, testUser, testProject }) => {
    const teams = [];
    for (const team of ['Customer Support', 'Platform Engineering', 'Site Reliability', 'Account Management', 'Incident Response']) {
      teams.push(await api.createTeam(request, testUser.token, testProject.key, { name: team }));
    }
    await api.createEscalationList(request, testUser.token, testProject.key, {
      name: 'Everyone',
      levels: [{ threshold_pct: 100, user_ids: [], team_ids: teams.map((team) => team.id) }],
    });
    await page.setViewportSize({ width: 360, height: 740 });
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'ar'));
    await page.goto(`/d/projects/${testProject.key}/workflows`);
    await page.getByRole('main').getByRole('button', { name: 'التصعيد', exact: true }).click({ timeout: 15000 });
    await page.getByRole('button', { name: /Everyone/ }).first().click();

    const left = page.getByRole('button', { name: 'التمرير إلى اليسار', exact: true });
    const right = page.getByRole('button', { name: 'التمرير إلى اليمين', exact: true });
    await expect(left).toBeVisible();
    await expect(right).toHaveCount(0);
    // The row of names stands beside its arrow, and starts at its right end.
    const names = left.locator('..').locator('> div');
    const scrolled = () => names.evaluate((row) => Math.round(row.scrollLeft));
    expect((await box(left)).x).toBeLessThan((await box(names)).x);
    expect(await scrolled()).toBe(0);

    await left.click();
    // One press moves it 120 px, and the row, narrower by the arrow that comes, counts that as moved too.
    await expect.poll(scrolled).toBeLessThanOrEqual(-120);
    await expect(right).toBeVisible();
    expect((await box(right)).x).toBeGreaterThan((await box(names)).x);

    // So the way back can take a second press.
    await expect(async () => {
      if (await right.isVisible()) await right.click();
      await expect(right).toHaveCount(0, { timeout: 1000 });
    }).toPass({ timeout: 10000 });
    expect(await scrolled()).toBe(0);
  });
});

test.describe('The on-call page and the invites at other widths and in other languages', () => {
  /** A team of the test user's with an on-call rotation that started on 1 January 2026. */
  async function teamOnCall(request: APIRequestContext, token: string, projectKey: string, ...userIds: string[]) {
    const team = await api.createTeam(request, token, projectKey, { name: 'Wide team' });
    for (const userId of userIds) await api.addTeamMember(request, token, projectKey, team.id, userId);
    await api.createOncallRotation(request, token, projectKey, team.id, {
      period_days: 7,
      rotation_time: '12:00:00',
      timezone: 'UTC',
      start_date: '2026-01-01',
      member_ids: userIds,
    });
    return team;
  }

  /** Moves the rotation's start to each of these days in January. Each restarts it, which writes one entry of the history; a page of that is 10. */
  async function restartRotation(request: APIRequestContext, token: string, projectKey: string, teamId: string, firstDay: number, lastDay: number, memberIds?: string[]) {
    for (let day = firstDay; day <= lastDay; day++) {
      const moved = await request.patch(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/oncall`, {
        headers: { Authorization: `Bearer ${token}` },
        data: { start_date: `2026-01-${String(day).padStart(2, '0')}`, ...(memberIds && { member_ids: memberIds }) },
      });
      expect(moved.ok(), `PATCH start_date: ${moved.status()}`).toBe(true);
    }
  }

  test('Load more adds to the rotation history and keeps the entries already shown', async ({ page, request, testUser, testProject }) => {
    const team = await teamOnCall(request, testUser.token, testProject.key, testUser.id);
    const restart = (firstDay: number, lastDay: number) =>
      restartRotation(request, testUser.token, testProject.key, team.id, firstDay, lastDay);

    await restart(2, 10);
    await page.goto(`/d/projects/${testProject.key}/teams/${team.id}?tab=oncall`);
    // An entry's dates; the running one says Current, and is the newest, so it is on the first page.
    const entries = page.getByText(/^\d+\/\d+\/\d{4} - /);
    const current = page.getByText(/^\d+\/\d+\/\d{4} - Current$/);
    await expect(entries).toHaveCount(10, { timeout: 15000 });
    await expect(current).toHaveCount(1);
    const more = page.getByRole('button', { name: 'Load more', exact: true });
    // One full page and nothing after it.
    await expect(more).toHaveCount(0);

    await restart(11, 13);
    await page.reload();
    await expect(more).toBeVisible({ timeout: 15000 });
    await expect(entries).toHaveCount(10);

    // The next page fails, and again when it is asked for once more a second later: the page says so, and keeps the
    // entries and the button.
    let failing = true;
    await page.route(/\/oncall\/history\?.*offset=10/, (route) => (failing ? route.fulfill({ status: 500 }) : route.continue()));
    await more.click();
    await expect(page.getByRole('alert')).toHaveText("Couldn't load the history", { timeout: 15000 });
    await expect(entries).toHaveCount(10);

    failing = false;
    await more.click();
    // One entry from making the rotation and one from each restart, none lost or shown twice where the pages meet.
    await expect(entries).toHaveCount(13);
    await expect(current).toHaveCount(1);
    await expect(more).toHaveCount(0);
    await expect(page.getByRole('alert')).toHaveCount(0);
  });

  test('Load more pressed while the history refetches waits for it, and the newest entry shows', async ({ page, request, testUser, testProject }) => {
    const name = `Next On Call ${randomUUID().slice(0, 4)}`;
    const next = await addPerson(request, testUser.token, testProject.key, name);
    const team = await teamOnCall(request, testUser.token, testProject.key, testUser.id);
    await api.addTeamMember(request, testUser.token, testProject.key, team.id, next.id);
    await restartRotation(request, testUser.token, testProject.key, team.id, 2, 12);
    await page.goto(`/d/projects/${testProject.key}/teams/${team.id}?tab=oncall`);
    // The entry that runs, with its person's name above its dates.
    const current = page.getByText(/^\d+\/\d+\/\d{4} - Current$/).locator('..');
    await expect(current).toContainText(testUser.displayName, { timeout: 15000 });
    const more = page.getByRole('button', { name: 'Load more', exact: true });
    await expect(more).toBeVisible();

    // The other person takes over, and the page, looked at again, waits for the first page of the new history.
    await restartRotation(request, testUser.token, testProject.key, team.id, 13, 13, [next.id]);
    let answer = () => {};
    const held = new Promise<void>((resolve) => { answer = resolve; });
    await page.route(/\/oncall\/history\?.*offset=0/, async (route) => {
      await held;
      await route.fallback();
    });
    const refetch = page.waitForRequest(/\/oncall\/history\?.*offset=0/);
    await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')));
    await refetch;
    await more.click();
    answer();
    await expect(more).toHaveCount(0);
    await expect(current).toHaveCount(1);
    await expect(current).toContainText(name);
  });

  test('the page fits in German, and an override keeps its buttons inside its card', async ({ page, request, testUser, testProject }) => {
    const team = await teamOnCall(request, testUser.token, testProject.key, testUser.id);
    await api.createOncallOverride(request, testUser.token, testProject.key, team.id, {
      override_user_id: testUser.id,
      start_at: new Date(Date.now() + 60 * 60 * 1000).toISOString(),
      end_at: new Date(Date.now() + 25 * 60 * 60 * 1000).toISOString(),
      reason: 'Vertretung',
    });
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
    for (const width of [320, 1024, 1280]) {
      await page.setViewportSize({ width, height: 800 });
      await page.goto(`/d/projects/${testProject.key}/teams/${team.id}?tab=oncall`);
      const add = page.getByRole('button', { name: 'Überschreibung hinzufügen', exact: true });
      await expect(add, `no buttons at ${width}`).toBeVisible({ timeout: 15000 });
      const remove = page.getByRole('button', { name: 'Überschreibung abbrechen', exact: true });
      await expect(page.getByText('Vertretung', { exact: true })).toBeVisible();
      expect(await sidewaysRange(page), `the page pans at ${width}`).toBeLessThanOrEqual(0);
      // The column of buttons ends where the cards below it do.
      const column = await box(add);
      const bin = await box(remove);
      expect(bin.x + bin.width, `the bin at ${width}`).toBeLessThan(column.x + column.width);
    }
  });

  test("in Arabic the calendar names its month in Arabic, keeps the month's buttons at the row's end and mirrors its bars", async ({ page, request, testUser, testProject }) => {
    // Two people in turn: the shifts of one person alone join into one bar.
    const other = await addPerson(request, testUser.token, testProject.key, 'Second Person');
    const team = await teamOnCall(request, testUser.token, testProject.key, testUser.id, other.id);
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'ar'));
    await page.goto(`/d/projects/${testProject.key}/teams/${team.id}?tab=oncall`);
    const today = page.getByRole('button', { name: 'اليوم', exact: true });
    await expect(today).toBeVisible({ timeout: 15000 });
    const month = await page.evaluate(() => new Date().toLocaleDateString('ar', { month: 'long', year: 'numeric' }));
    await expect(page.getByText(month, { exact: true })).toBeVisible();
    // Right to left, the row ends on the left: the title is on the right, and Today is nearer the left edge than it.
    const title = await box(page.getByRole('heading', { name: 'التقويم', exact: true }));
    expect(title.x - (await box(today)).x).toBeGreaterThan(400);

    // A shift lasts from Thursday to Thursday, so its bar begins inside a week and goes on past the week's last day,
    // on the left: it is round where it begins and square where it goes on. A Latin name reads from its own start.
    const bars = () => page.getByText(testUser.displayName, { exact: true }).or(page.getByText('Second Person', { exact: true })).evaluateAll((names) =>
      names.filter((name) => name.parentElement!.style.gridColumn !== '').map((name) => {
        const bar = name.parentElement!;
        const week = bar.parentElement!.getBoundingClientRect();
        const { left, right } = bar.getBoundingClientRect();
        const { borderTopLeftRadius, borderTopRightRadius } = getComputedStyle(bar);
        return {
          goesOn: left - week.left < 2 && week.right - right > 2,
          left: borderTopLeftRadius,
          right: borderTopRightRadius,
          direction: getComputedStyle(name).direction,
        };
      }));
    await expect.poll(async () => (await bars()).filter((bar) => bar.goesOn).length).toBeGreaterThan(1);
    const shown = await bars();
    expect(shown.filter((bar) => bar.goesOn && bar.right === '0px'), 'bars square where a shift begins').toEqual([]);
    expect(shown.filter((bar) => bar.goesOn && bar.left === '0px').length, 'bars square where a shift goes on').toBeGreaterThan(1);
    expect(shown.map((bar) => bar.direction)).not.toContain('rtl');
  });

  test("an invite shows its maker's whole name where the row has room", async ({ page, request, testUser, testProject }) => {
    await api.createInvite(request, testUser.token, testProject.key, 'member');
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/d/projects/${testProject.key}/settings?tab=invites`);
    const maker = page.getByRole('main').getByText(testUser.displayName, { exact: true });
    await expect(maker).toBeVisible({ timeout: 15000 });
    expect(await showsWhole(maker)).toBe(true);
  });
});
