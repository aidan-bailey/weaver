import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

// The CI page at namespace level, Project = All in a namespace of its own: /<slug>/ci and its run route
// /<slug>/ci/<repoId>/<runId>, the first detail route at namespace level. The file name carries "namespace", so it
// runs in the namespace project, before namespace-toggle turns namespaces off. Fixtures: see github-ci.spec.ts.
const RUN_FAILED = 9000000001;
const TITLE = 'Merge <b>bold</b> <script>window.__ci_xss=1</script>';

test.describe('GitHub CI in a namespace', () => {
  test('Project = All in the namespace lists its runs, and a row opens the run at namespace level', async ({ page, request, testUser }) => {
    test.setTimeout(90000);
    await api.enableNamespaces(request, getAdminToken());
    const suffix = randomUUID().slice(0, 6);
    const slug = `ci-ns-${suffix}`;
    await api.createNamespace(request, testUser.token, slug, `CI NS ${suffix}`);
    const project = await api.createProject(request, testUser.token, `N${suffix.slice(0, 4).toUpperCase()}`, `CI NS Project ${suffix}`, slug);
    try {
      await api.withSyncedCI(
        request,
        testUser.token,
        testUser.token,
        project.key,
        async (repo) => {
          await page.goto(`/${slug}/projects/${project.key}/ci`);
          await expect(page.getByRole('region', { name: 'Default branches', exact: true })).toContainText(repo.name);

          // From the project to Project = All through the sidebar's Projects link, then CI.
          const sidebar = page.locator('nav.hidden.sm\\:block');
          await sidebar.getByRole('link', { name: /^Projects\b/ }).click();
          await expect(page).toHaveURL(new RegExp(`/${slug}/projects$`));
          const ci = sidebar.getByRole('link', { name: 'CI', exact: true });
          await expect(ci).toHaveAttribute('href', `/${slug}/ci`);
          await ci.click();
          await expect(page).toHaveURL(new RegExp(`/${slug}/ci$`));

          const rows = page.getByRole('row').filter({ has: page.getByRole('link', { name: /#\d+$/ }) });
          await expect(rows).toHaveCount(4); // the stub's four ci-* runs, one from a fork
          await rows.filter({ has: page.getByRole('link', { name: 'CI #812', exact: true }) }).getByText(TITLE, { exact: true }).click();
          await expect(page).toHaveURL(new RegExp(`/${slug}/ci/${repo.id}/${RUN_FAILED}$`));
          await expect(page.getByRole('heading', { level: 1, name: TITLE, exact: true })).toBeVisible();
          await expect(page.getByRole('region', { name: 'Log excerpt', exact: true })).toContainText('--- FAIL: TestGate');
          await page.getByRole('link', { name: 'Back to CI', exact: true }).click();
          await expect(page).toHaveURL(new RegExp(`/${slug}/ci$`));
        },
        slug,
      );
    } finally {
      await api.deleteProject(request, testUser.token, project.key, slug).catch(() => {});
      await api.deleteNamespace(request, testUser.token, slug).catch(() => {});
    }
  });
});
