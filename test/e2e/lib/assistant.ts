import { expect, type APIRequestContext, type Locator } from '@playwright/test';
import * as api from './api';

// The assistant runner stub (test/e2e/stubs/assistant/server.mjs) and the API's
// ASSISTANT_* settings in docker-compose.e2e.yml.
export const ASSISTANT_STUB_URL = process.env.ASSISTANT_STUB_URL || 'http://localhost:7431';
const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

/**
 * One line the stub received (a message sent on its own, or one that waited), with the email of the Weaver key it
 * acted with, which is set once a turn has taken the line in.
 */
export interface StubTurn {
  conversation_id: string;
  text: string;
  system_prompt: string;
  resume_session_id: string;
  /** The assistant_model and assistant_effort settings sent with the turn; '' when unset. */
  model: string;
  effort: string;
  /** The assistant_auth setting sent with the turn ('subscription' or 'api_key'); '' from an older API. */
  auth: string;
  /** The assistant_context7 setting sent with the turn: whether a process it starts gets Context7's lookups. */
  context7: boolean;
  /** The turn's tool set; '' means the assistant set. */
  toolset: string;
  /** Whether this turn started a process (none was running for the conversation). */
  started: boolean;
  key_email: string;
}

/**
 * A line as the stub's runner follows it: queued until a turn takes it in, and ended or cancelled when it is over. A
 * process that ended before it read the line leaves it forgotten: the runner no longer knows it.
 */
export interface StubLine {
  line_id: string;
  text: string;
  /** Written to the running process: a message that waited. */
  steer: boolean;
  state: 'queued' | 'started' | 'ended' | 'cancelled' | 'forgotten';
}

/** What Weaver sent the stub, turn by turn, since the last reset. */
export async function stubTurns(request: APIRequestContext): Promise<StubTurn[]> {
  const res = await request.get(`${ASSISTANT_STUB_URL}/__stub/turns`);
  if (!res.ok()) throw new Error(`Assistant stub turns failed (${res.status()})`);
  return res.json();
}

/** The lines the stub was given for one chat since the last reset, in the order they came. */
export async function stubLines(request: APIRequestContext, conversationId: string): Promise<StubLine[]> {
  const res = await request.get(`${ASSISTANT_STUB_URL}/__stub/lines`, { params: { conversation: conversationId } });
  if (!res.ok()) throw new Error(`Assistant stub lines failed (${res.status()})`);
  return res.json();
}

/**
 * Makes the stub an older runner, which takes no message while a turn runs and can't stop one, or a current one again.
 * A page reads it when it loads a chat.
 */
export async function setStubSteer(request: APIRequestContext, on: boolean): Promise<void> {
  const res = await request.post(`${ASSISTANT_STUB_URL}/__stub/steer`, { data: { on } });
  if (!res.ok()) throw new Error(`Assistant stub steer failed (${res.status()})`);
}

/** Ends the process of a chat in the stub, as a crash of Claude Code does. */
export async function crashStubProcess(request: APIRequestContext, conversationId: string): Promise<void> {
  const res = await request.post(`${ASSISTANT_STUB_URL}/__stub/crash`, { params: { conversation: conversationId } });
  if (!res.ok()) throw new Error(`Assistant stub crash failed (${res.status()})`);
}

/** Has the stub take the next message it is sent and cut the connection in place of an answer, once. */
export async function loseStubAnswer(request: APIRequestContext): Promise<void> {
  const res = await request.post(`${ASSISTANT_STUB_URL}/__stub/lose-answer`);
  if (!res.ok()) throw new Error(`Assistant stub lose-answer failed (${res.status()})`);
}

/** The IDs of the conversations the stub has a running process for. */
export async function stubLive(request: APIRequestContext): Promise<string[]> {
  const res = await request.get(`${ASSISTANT_STUB_URL}/__stub/live`);
  if (!res.ok()) throw new Error(`Assistant stub live failed (${res.status()})`);
  return res.json();
}

/** Forgets the stub's recorded turns, and makes it a current runner again (its conversations stay). */
export async function resetStub(request: APIRequestContext): Promise<void> {
  const res = await request.post(`${ASSISTANT_STUB_URL}/__stub/reset`);
  if (!res.ok()) throw new Error(`Assistant stub reset failed (${res.status()})`);
}

/**
 * Holds the stub's next turn that ends on a reply (a plain message's "Stub reply.") until `releaseStubRuns`, so its
 * chat stays busy as long as a spec needs.
 */
export async function holdStubReply(request: APIRequestContext): Promise<void> {
  const res = await request.post(`${ASSISTANT_STUB_URL}/__stub/hold-reply`);
  if (!res.ok()) throw new Error(`Assistant stub hold-reply failed (${res.status()})`);
}

/**
 * Lets every held turn go on (a "stub-run-hold" run, a "hold tool" message's tool call, a reply `holdStubReply` held);
 * resolves to how many there were.
 */
export async function releaseStubRuns(request: APIRequestContext): Promise<number> {
  const res = await request.post(`${ASSISTANT_STUB_URL}/__stub/release`);
  if (!res.ok()) throw new Error(`Assistant stub release failed (${res.status()})`);
  return (await res.json()).released;
}

/**
 * Sets the screen the stub's next "show screen" turn posts to the chat, once.
 * Without it the turn shows "Pick a layout" with two choices, a and b.
 */
export async function setStubScreen(request: APIRequestContext, screen: { title: string; html: string }): Promise<void> {
  const res = await request.post(`${ASSISTANT_STUB_URL}/__stub/next-screen`, { data: screen });
  if (!res.ok()) throw new Error(`Assistant stub next-screen failed (${res.status()})`);
}

/**
 * Waits until no turn runs in the chat `panel` shows and none is about to (the dock, or the temp chat's dialog). The
 * message box says nothing of it: it stays open while the assistant replies.
 */
export async function untilIdle(panel: Locator, timeout = 15000): Promise<void> {
  await expect(panel.getByTestId('assistant-messages')).toHaveAttribute('aria-busy', 'false', { timeout });
}

/** Turns the assistant panel on or off for the instance. */
export async function setAssistantEnabled(request: APIRequestContext, adminToken: string, on: boolean): Promise<void> {
  await api.setSystemSetting(request, adminToken, 'assistant_enabled', on);
}

const PASSWORD = 'TestPass123!';

/**
 * A fresh system admin for the assistant spec. The assistant keeps one
 * conversation and the panel's open state per user, so the spec never shares
 * them with the setup admin that the other admin specs drive in parallel.
 */
export async function createAssistantAdmin(request: APIRequestContext, adminToken: string, email: string, displayName: string) {
  const created = await api.createUser(request, adminToken, email, displayName);
  const temp = await api.login(request, email, created.temporary_password);
  await api.changePassword(request, temp.token, created.temporary_password, PASSWORD);
  const res = await request.patch(`${BASE_URL}/api/v1/admin/users/${created.user.id}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: { global_role: 'admin' },
  });
  if (!res.ok()) throw new Error(`Promote user failed (${res.status()}): ${await res.text()}`);
  const final = await api.login(request, email, PASSWORD);
  await api.setPreference(request, final.token, 'welcome_dismissed', true);
  return { id: final.user.id, email, token: final.token };
}

/**
 * Closes the user's dock and forgets its view and width: deletes the dock's own preferences and saves
 * the two old docks' keys closed, so nothing carries over (web/src/utils/dock.ts `dockPrefs`). The dock
 * then opens on the view of whichever button opens it, at the default width.
 */
export async function resetDock(request: APIRequestContext, token: string): Promise<void> {
  for (const key of ['dock_open', 'dock_view', 'dock_width', 'dock_pin_folded']) await api.deletePreference(request, token, key);
  await api.setPreference(request, token, 'assistant_open', false);
  await api.setPreference(request, token, 'agent_dock_open', false);
}
