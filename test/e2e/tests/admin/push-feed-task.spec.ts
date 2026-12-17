import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

// The worker schedules `push.feed` (the check that buzzes a phone for a wait on the Feed), and the
// scheduler records each run in the server log. No Go test compiles what api/cmd/worker/main.go
// schedules, so this is the one check that the task is wired: it runs on start, then every 15 s,
// and a run with no due waits succeeds.
test('the worker runs the push.feed check and it succeeds', async ({ request }) => {
  test.setTimeout(75000);
  const token = getAdminToken();
  await expect
    .poll(
      async () => {
        const page = await api.listServerLogs(request, token, { kind: 'task', q: 'push.feed' });
        return page.data.filter((e) => e.name === 'push.feed').map((e) => e.outcome);
      },
      { timeout: 45000, message: 'no push.feed run reached the server log' },
    )
    .toContain('ok');

  const page = await api.listServerLogs(request, token, { kind: 'task', q: 'push.feed' });
  const runs = page.data.filter((e) => e.name === 'push.feed');
  expect(runs.map((e) => e.outcome)).not.toContain('error');
  expect(runs[0].trigger).toBe('schedule');
});
