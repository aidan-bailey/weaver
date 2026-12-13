import type { APIRequestContext } from '@playwright/test';

// The Serena supervisor's stub (test/e2e/stubs/serena/server.mjs) and the API's SERENA_* settings in docker-compose.e2e.yml.
export const SERENA_STUB_URL = process.env.SERENA_STUB_URL || 'http://localhost:9140';

/**
 * Lists the repository with the stub and sets how it answers. `state` is `ready`, `starting`, `preparing`, `error`
 * or `unsupported`; `delay_ms` holds every tool call that long (a later call is held too, so set it back to 0 once
 * the held call is no longer wanted).
 */
export async function setSerenaRepo(
  request: APIRequestContext,
  id: string,
  settings: { state: string; commit: string; delay_ms?: number },
): Promise<void> {
  const res = await request.put(`${SERENA_STUB_URL}/__stub/repos/${id}`, { data: settings });
  if (!res.ok()) throw new Error(`Set serena repo failed (${res.status()}): ${await res.text()}`);
}

/** Unlists the repository: the stub answers 404 for it, as the supervisor does for one it does not list. */
export async function clearSerenaRepo(request: APIRequestContext, id: string): Promise<void> {
  const res = await request.delete(`${SERENA_STUB_URL}/__stub/repos/${id}`);
  if (!res.ok()) throw new Error(`Clear serena repo failed (${res.status()}): ${await res.text()}`);
}
