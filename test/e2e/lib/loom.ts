import { expect, type APIRequestContext } from '@playwright/test';
import * as api from './api';
import { getAdminToken, type TestProject, type TestUser } from './fixtures';
import { randomUUID } from 'crypto';

// The loom stub (test/e2e/stubs/loom/server.mjs) and the API's LOOM_* settings in docker-compose.e2e.yml.
export const LOOM_AGENT_EMAIL = 'loom-agent@e2e.test';
export const LOOM_WORKSPACE = 'weaver-e2e';
/** A stub workspace whose launch-defaults answers 404, as a loom older than ADEVT-402 does: the Start dialog offers no account. */
export const LOOM_LEGACY_WORKSPACE = 'weaver-e2e-legacy';
export const LOOM_STUB_URL = process.env.LOOM_STUB_URL || 'http://localhost:7421';
/** The integration token the stub checks (LOOM_TOKEN in docker-compose.e2e.yml). */
export const LOOM_STUB_TOKEN = 'e2e-loom-token';

/** The web app's origin, which serves the API under /api/v1. */
export const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const PASSWORD = 'TestPass123!';

/** The bot user LOOM_AGENT_USER names: created once, shared by every spec (never deactivated). */
export async function ensureLoomAgent(request: APIRequestContext, adminToken: string): Promise<string> {
  const find = async () => (await api.listUsers(request, adminToken)).find((u) => u.email === LOOM_AGENT_EMAIL);
  const existing = await find();
  if (existing) return existing.id;
  try {
    return (await api.createUser(request, adminToken, LOOM_AGENT_EMAIL, 'Loom Agent')).user.id;
  } catch (err) {
    // Another spec created it first.
    const raced = await find();
    if (raced) return raced.id;
    throw err;
  }
}

/** A fresh user with a known password and a token, as the testUser fixture makes one. */
export async function createLoggedInUser(request: APIRequestContext, adminToken: string, email: string, displayName: string) {
  const created = await api.createUser(request, adminToken, email, displayName);
  const temp = await api.login(request, email, created.temporary_password);
  await api.changePassword(request, temp.token, created.temporary_password, PASSWORD);
  const final = await api.login(request, email, PASSWORD);
  await api.setPreference(request, final.token, 'welcome_dismissed', true);
  return { id: final.user.id, token: final.token };
}

export interface StubSession {
  id: number;
  title: string;
  /** The git branch the stub's session reports (loom's `branch`). */
  branch: string;
  status: string;
  group: string;
  /** The `label` the stub sends for the session, as loom's groupOf or a test's override gives it; absent when it sends none. */
  label?: string;
  created: {
    workspace: string;
    title: string;
    prompt: string;
    /** The branch a continuing start asked loom to resume (loom's `branch`); absent on every other create. */
    branch?: string;
    account?: string;
    model?: string;
    effort?: string;
    /** Set only for a session that runs as an agent with a permission mode. */
    permission_mode?: string;
    mcp_servers?: Record<string, { command: string; env?: Record<string, string> }>;
  };
  answers: { ask: string; body: Record<string, unknown> }[];
  replies: string[];
  paused: boolean;
  killed: boolean;
  /** How many times loom was asked to resume the session. */
  resumes: number;
  created_at: string;
  /** Every send loom received, in order, as sent; a send with no mode has no `mode` key. */
  sends: { text: string; mode?: string }[];
  /** The messages the stub holds (`setStubState`'s `hold`) until `deliverStubMessage`. */
  undelivered: { id: string; text: string; mode: string; queued: string; held: boolean }[];
  /** How many running turns an interrupt cut. */
  interrupts: number;
  /** When the last one was cut (loom's `interrupted_at`), '' before the first. */
  interrupted_at: string;
}

/** What Weaver sent the stub, session by session. */
export async function stubSessions(request: APIRequestContext): Promise<StubSession[]> {
  const res = await request.get(`${LOOM_STUB_URL}/__stub/sessions`);
  if (!res.ok()) throw new Error(`Loom stub sessions failed (${res.status()})`);
  return res.json();
}

/**
 * Makes the stub drop the connection of creates, as loom does when it dies mid-request: the next `drop_before` creates
 * create nothing, and the `drop_after` after those create the session and answer nothing. Only a create whose title
 * starts with `title_prefix` counts, so another spec's start cannot spend the fault, and the faults of different prefixes
 * are kept apart. Zero counts clear the prefix's fault.
 */
export async function setStubCreateFaults(
  request: APIRequestContext,
  faults: { drop_before?: number; drop_after?: number; title_prefix?: string },
): Promise<void> {
  const res = await request.put(`${LOOM_STUB_URL}/__stub/create-faults`, { data: faults });
  if (!res.ok()) throw new Error(`Stub create faults failed (${res.status()}): ${await res.text()}`);
}

/**
 * Gives the sessions the stub creates from now on, whose title starts with `titlePrefix`, that git branch (they
 * have `agent/<id>` otherwise); an empty `branch` clears the prefix's. Titles start with `[<displayId>]`, so a spec
 * names its own item and no other spec's session takes the branch.
 */
export async function setStubBranch(request: APIRequestContext, titlePrefix: string, branch: string): Promise<void> {
  const res = await request.put(`${LOOM_STUB_URL}/__stub/branches`, { data: { title_prefix: titlePrefix, branch } });
  if (!res.ok()) throw new Error(`Stub branch failed (${res.status()}): ${await res.text()}`);
}

/** Pauses the stub's session as loom's pause does (POST /api/v1/sessions/{id}/pause). */
export async function pauseStubSession(request: APIRequestContext, id: number): Promise<void> {
  const res = await request.post(`${LOOM_STUB_URL}/api/v1/sessions/${id}/pause`, {
    headers: { Authorization: `Bearer ${LOOM_STUB_TOKEN}` },
  });
  if (!res.ok()) throw new Error(`Stub pause failed (${res.status()}): ${await res.text()}`);
}

/**
 * Kills the stub's session as loom's kill does (POST /api/v1/sessions/{id}/kill): loom then answers 404 for it, as it does
 * for a session that is gone, and Weaver's next read of the session ends its row.
 */
export async function killStubSession(request: APIRequestContext, id: number): Promise<void> {
  const res = await request.post(`${LOOM_STUB_URL}/api/v1/sessions/${id}/kill`, {
    headers: { Authorization: `Bearer ${LOOM_STUB_TOKEN}` },
  });
  if (!res.ok()) throw new Error(`Stub kill failed (${res.status()}): ${await res.text()}`);
}

/** The memory sync connection Weaver last gave the stub (PUT /api/v1/weaver), nulls before the first. */
export interface StubWeaver {
  url: string | null;
  api_key: string | null;
  puts: number;
}

export async function stubWeaver(request: APIRequestContext): Promise<StubWeaver> {
  const res = await request.get(`${LOOM_STUB_URL}/__stub/weaver`);
  if (!res.ok()) throw new Error(`Loom stub weaver failed (${res.status()})`);
  return res.json();
}

/** What the stub lists as a workspace's `origin`: a kind (`other` is a checkout not on Weaver), or the whole object. */
export type StubOrigin = 'weaver' | 'other' | 'none' | 'unknown' | { kind: string; repository_id: string };

/** Adds a workspace to the stub's list (POST /__stub/workspaces); it stays for the life of the stub, so name it uniquely. */
export async function addStubWorkspace(request: APIRequestContext, name: string, origin: StubOrigin): Promise<void> {
  const res = await request.post(`${LOOM_STUB_URL}/__stub/workspaces`, { data: { name, origin } });
  if (!res.ok()) throw new Error(`Stub workspace add failed (${res.status()}): ${await res.text()}`);
}

/**
 * Scripts how the stub answers one repository (POST /__stub/setups), replacing any script before it: `fail` makes the
 * workspace route answer `failed` with that text until a call carries `retry: true`, `refuse` makes it a 409 with that
 * text, `moveRefuse` makes the origin route a 409 with that text, and `moveUnconfirmed` makes the origin route make the move
 * and then answer 503, so Weaver reports it as unconfirmed.
 */
export async function scriptStubSetup(
  request: APIRequestContext,
  repoId: string,
  script: { fail?: string; refuse?: string; moveRefuse?: string; moveUnconfirmed?: boolean },
): Promise<void> {
  const res = await request.post(`${LOOM_STUB_URL}/__stub/setups`, { data: { repository_id: repoId, ...script } });
  if (!res.ok()) throw new Error(`Stub setup script failed (${res.status()}): ${await res.text()}`);
}

/** A call of the stub's workspace or origin route; `body` is what Weaver sent. */
export interface StubWorkspaceCall {
  route: 'workspace' | 'origin';
  repository_id: string;
  body: { retry?: boolean; workspace?: string; target?: string } | null;
}

/** Every call the stub's two Weaver routes received, in order. */
export async function stubWorkspaceCalls(request: APIRequestContext): Promise<StubWorkspaceCall[]> {
  const res = await request.get(`${LOOM_STUB_URL}/__stub/workspace-calls`);
  if (!res.ok()) throw new Error(`Loom stub workspace calls failed (${res.status()})`);
  return res.json();
}

/** The loom session behind the item's agent session (GET .../agent-session as testUser). */
export async function loomSessionId(
  request: APIRequestContext,
  testUser: TestUser,
  projectKey: string,
  itemNumber: number,
  namespace = 'default',
): Promise<number> {
  return (await loomSession(request, testUser, projectKey, itemNumber, namespace)).id;
}

/** The loom session behind the item's agent session and the session's title, from one read of .../agent-session as testUser. */
export async function loomSession(
  request: APIRequestContext,
  testUser: TestUser,
  projectKey: string,
  itemNumber: number,
  namespace = 'default',
): Promise<{ id: number; title: string }> {
  const res = await request.get(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/agent-session`, {
    headers: { Authorization: `Bearer ${testUser.token}` },
  });
  if (!res.ok()) throw new Error(`Agent session read failed (${res.status()}): ${await res.text()}`);
  const session = (await res.json()).data.session;
  if (!session?.loom_session_id) throw new Error(`${projectKey}-${itemNumber} has no loom session`);
  return { id: session.loom_session_id, title: session.title };
}

/** Gives the stub's session a brainstorm companion screen, changed now; `refuse` makes loom refuse to serve its page (409). */
export async function setStubMockup(
  request: APIRequestContext,
  id: number,
  mockup: { screen: string; html: string; refuse?: string },
): Promise<void> {
  const res = await request.put(`${LOOM_STUB_URL}/__stub/sessions/${id}/mockup`, { data: mockup });
  if (!res.ok()) throw new Error(`Stub mockup set failed (${res.status()}): ${await res.text()}`);
}

/** Takes the stub session's brainstorm companion away. */
export async function clearStubMockup(request: APIRequestContext, id: number): Promise<void> {
  const res = await request.delete(`${LOOM_STUB_URL}/__stub/sessions/${id}/mockup`);
  if (!res.ok()) throw new Error(`Stub mockup clear failed (${res.status()}): ${await res.text()}`);
}

/** One document of a stub flow: loom's markdown tree (`null` blocks is a document with no text). */
export interface StubFlowDoc {
  blocks: unknown[] | null;
  cut?: boolean;
}

/** A flow of the stub session; `stage` defaults to "design" when `plan` equals `spec`, else "draft". */
export interface StubFlow {
  plan: string;
  spec?: string;
  title?: string;
  stage?: string;
  unreadable?: string;
  docs?: { spec?: StubFlowDoc; plan?: StubFlowDoc };
}

/** Sets the stub session's flows, each stamped changed now, so a second call is a change the worker copies again. */
export async function setStubFlows(request: APIRequestContext, id: number, flows: StubFlow[]): Promise<void> {
  const res = await request.put(`${LOOM_STUB_URL}/__stub/sessions/${id}/flows`, { data: { flows } });
  if (!res.ok()) throw new Error(`Stub flows set failed (${res.status()}): ${await res.text()}`);
}

/** Takes the stub session's flows away. */
export async function clearStubFlows(request: APIRequestContext, id: number): Promise<void> {
  const res = await request.delete(`${LOOM_STUB_URL}/__stub/sessions/${id}/flows`);
  if (!res.ok()) throw new Error(`Stub flows clear failed (${res.status()}): ${await res.text()}`);
}

/** A document of one heading and one paragraph, as loom's tree. */
export function stubDoc(heading: string, text: string): StubFlowDoc {
  return {
    blocks: [
      { t: 'h', level: 2, c: [{ t: 'text', v: heading }] },
      { t: 'p', c: [{ t: 'text', v: text }] },
    ],
  };
}

/** The base commit the stub's patch is against when a test names none. */
export const STUB_BASE = '0123456789abcdef0123456789abcdef01234567';

/**
 * Gives the stub's session a worktree patch (loom's GET /sessions/{id}/diff): `files` are loom's file objects, and the
 * session's diff counts are their sums; `head` is the commit the patch was read at (a loom that reports none sends no
 * `head`, and then refuses a land that names one); `refuse` makes loom refuse to serve the patch (409) with that reason.
 * `uncommitted` (file objects too) makes the session a loom with the uncommitted-only mode: a read against the head
 * answers them, with `against: 'head'`; without it the stub answers `files` with no `against`, as an older loom.
 */
export async function setStubDiff(
  request: APIRequestContext,
  id: number,
  patch: { base?: string; head?: string; files?: unknown[]; refuse?: string; uncommitted?: unknown[] },
): Promise<void> {
  const res = await request.put(`${LOOM_STUB_URL}/__stub/sessions/${id}/diff`, { data: patch });
  if (!res.ok()) throw new Error(`Stub diff set failed (${res.status()}): ${await res.text()}`);
}

/** The head a stub land reports when the session's diff carries none. */
export const STUB_HEAD = 'fedcba9876543210fedcba9876543210fedcba98';

/** The head a stub diff that carries one moves to after a successful push (loom commits a dirty worktree before it pushes). */
export const STUB_PUSHED_HEAD = '1111111111111111111111111111111111111111';

/**
 * Sets how the stub session's land (loom's POST /sessions/{id}/land) answers: `refuse` makes loom refuse it (409) with
 * that reason, `base` names the branch it lands on (default main), `delay_ms` holds the answer, `notices` are loom's own.
 */
export async function setStubLand(
  request: APIRequestContext,
  id: number,
  land: { refuse?: string; base?: string; delay_ms?: number; notices?: { text: string; error: boolean; at: string }[] },
): Promise<void> {
  const res = await request.put(`${LOOM_STUB_URL}/__stub/sessions/${id}/land`, { data: land });
  if (!res.ok()) throw new Error(`Stub land set failed (${res.status()}): ${await res.text()}`);
}

/** Every land the stub session received, in order; `head` is what the body named, null for a body with none. */
export async function stubLandCalls(request: APIRequestContext, id: number): Promise<{ head: string | null }[]> {
  const res = await request.get(`${LOOM_STUB_URL}/__stub/sessions/${id}/land`);
  if (!res.ok()) throw new Error(`Stub land calls failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).calls;
}

/**
 * Loom's push state on a session (`StubPush`, defined below with the branch facts), as `setStubPush` takes it: a field
 * left out takes that hook's default (auto true, the rest '').
 */
export type StubPushState = Partial<StubPush>;

/**
 * Sets how the stub session's push (loom's POST /sessions/{id}/push) answers: `status` makes loom answer that status
 * (a 503 is loom's token timeout), else `refuse` makes it refuse (409) with that reason; `delay_ms` holds the answer,
 * `notices` are loom's own. `state` makes the session a loom with push-on-commit: it reports `push`, and its push
 * never commits, records a refusal as the state's error, and on success sets the state's head to the branch's head.
 */
export async function setStubPush(
  request: APIRequestContext,
  id: number,
  push: {
    refuse?: string;
    status?: number;
    delay_ms?: number;
    notices?: { text: string; error: boolean; at: string }[];
    state?: StubPushState;
  },
): Promise<void> {
  const res = await request.put(`${LOOM_STUB_URL}/__stub/sessions/${id}/push`, { data: push });
  if (!res.ok()) throw new Error(`Stub push set failed (${res.status()}): ${await res.text()}`);
}

/** How many pushes the stub session received. */
export async function stubPushCalls(request: APIRequestContext, id: number): Promise<number> {
  const res = await request.get(`${LOOM_STUB_URL}/__stub/sessions/${id}/push`);
  if (!res.ok()) throw new Error(`Stub push calls failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).calls;
}

/** Loom's push block (ADEVT-1168): whether the workspace pushes on commit, the last head pushed and when, the latest failure and when. */
export interface StubPush {
  auto: boolean;
  head: string;
  at: string;
  error: string;
  error_at: string;
}

/**
 * The branch facts loom reports on a session (ADEVT-688); a field left out takes the stub's default (head '', ahead 0,
 * parity known, no PR, no push block). A `push` (its own fields left out are false or '') makes the session a loom with
 * push-on-commit, the same push state `setStubPush`'s `state` sets.
 */
export interface StubWhereabouts {
  head?: string;
  ahead?: number;
  parity_known?: boolean;
  pr?: { number: number; state: string; checks: string; url?: string } | null;
  push?: Partial<StubPush>;
}

/**
 * Gives the stub's session branch facts (head, commits ahead of its base, pull request). A land then sets `ahead` to 0,
 * and a push moves a set `head` to STUB_PUSHED_HEAD (unless `setStubPush` gave a push state: that push never commits),
 * as loom's own answers follow them.
 */
export async function setStubWhereabouts(request: APIRequestContext, id: number, facts: StubWhereabouts): Promise<void> {
  const res = await request.put(`${LOOM_STUB_URL}/__stub/sessions/${id}/branch`, { data: facts });
  if (!res.ok()) throw new Error(`Stub whereabouts set failed (${res.status()}): ${await res.text()}`);
}

/** Takes the stub session's patch away. */
export async function clearStubDiff(request: APIRequestContext, id: number): Promise<void> {
  const res = await request.delete(`${LOOM_STUB_URL}/__stub/sessions/${id}/diff`);
  if (!res.ok()) throw new Error(`Stub diff clear failed (${res.status()}): ${await res.text()}`);
}

/** A job the stub is given: any of loom's Job fields, the id required; the rest take loom's defaults (queued, empty). */
export interface StubJobIn {
  id: number;
  state?: string;
  description?: string;
  command?: string;
  agent?: string;
  submitted?: string;
  started?: string;
  ended?: string;
  exit?: { code: number; signal?: string } | null;
  failure?: string;
  cancel_reason?: string;
  waiting?: string;
  paused?: boolean;
  forced?: boolean;
}

/**
 * Gives the stub's session loom jobs (replacing its jobs): `focus` is the session's jobs_focus, `logs` maps a job id to
 * its log text (merged into the logs held), `refuse` lists jobs whose log loom refuses (409), and `missing` makes the
 * log route answer 404, as a loom older than it does.
 */
export async function setStubJobs(
  request: APIRequestContext,
  id: number,
  hook: { jobs: StubJobIn[]; focus?: number; logs?: Record<number, string>; refuse?: number[]; missing?: boolean },
): Promise<void> {
  const res = await request.put(`${LOOM_STUB_URL}/__stub/sessions/${id}/jobs`, { data: hook });
  if (!res.ok()) throw new Error(`Stub jobs set failed (${res.status()}): ${await res.text()}`);
}

/** Appends text to a job's log in the stub. */
export async function appendStubJobLog(request: APIRequestContext, id: number, job: number, text: string): Promise<void> {
  const res = await request.post(`${LOOM_STUB_URL}/__stub/sessions/${id}/jobs/${job}/log`, { data: { text } });
  if (!res.ok()) throw new Error(`Stub job log append failed (${res.status()}): ${await res.text()}`);
}

/** Adds a turn to the stub session ("Pushed: <text>") without changing its status, last message or since. */
export async function pushStubTurn(request: APIRequestContext, id: number, text: string): Promise<void> {
  const res = await request.post(`${LOOM_STUB_URL}/__stub/sessions/${id}/turns`, { data: { text } });
  if (!res.ok()) throw new Error(`Stub turn push failed (${res.status()}): ${await res.text()}`);
}

/**
 * Delivers a message the stub session holds (`setStubState`'s `hold`), taking it off the undelivered list: `turn` adds
 * it as a turn, as loom does for one the agent reads when its turn ends; `step` adds none, as for one read mid-turn.
 */
export async function deliverStubMessage(request: APIRequestContext, id: number, msg: string, as: 'turn' | 'step'): Promise<void> {
  const res = await request.post(`${LOOM_STUB_URL}/__stub/sessions/${id}/deliver`, { data: { id: msg, as } });
  if (!res.ok()) throw new Error(`Stub deliver failed (${res.status()}): ${await res.text()}`);
}

/**
 * Sets whichever of the stub session's status, group and verdict it is given; `ask: true` reopens its question and
 * `ask: false` clears its asks. A reply never clears an open ask, so a test that needs none clears it here. The stub
 * sends the `label` loom would for the status, group and verdict; `label` overrides it: a string is sent as is, and
 * `null` makes the session send no label at all (a loom that has none). `hold: true` makes the stub hold each later
 * send in its undelivered list instead of turning it into a turn, and `legacy: true` makes the session a loom without
 * that list, whose send answers no id and which has neither interrupt nor cancel. `interrupt_refuse` is the text the
 * stub refuses an interrupt with. It also refuses one while an ask is open, whatever the status, as loom does.
 * `run_commands: true` gives each waiting slash command its turn and leaves the session Running, as while Claude works
 * on it.
 */
export async function setStubState(
  request: APIRequestContext,
  id: number,
  state: { status?: string; group?: string; verdict?: string; ask?: boolean; label?: string | null; hold?: boolean; legacy?: boolean; interrupt_refuse?: string; run_commands?: boolean },
): Promise<void> {
  const res = await request.put(`${LOOM_STUB_URL}/__stub/sessions/${id}/state`, { data: state });
  if (!res.ok()) throw new Error(`Stub state set failed (${res.status()}): ${await res.text()}`);
}

/** A slash command the stub's session lists; what a chat may do with it follows from its name and source, as in loom. */
export interface StubCommand {
  name: string;
  description?: string;
  /** Default `user`. A `builtin` other than compact, clear, model and reload-skills is one loom doesn't run. */
  source?: 'builtin' | 'plugin' | 'user' | 'project' | 'mcp';
  plugin?: string;
}

/**
 * Sets the slash commands the stub's session lists, changed now. Without `commands` they are the stub's own: compact,
 * clear, model (which needs an argument), review (a plugin's) and help (which loom doesn't run). `refuse` is why loom
 * has no list: it answers 409 with it for the list and for every command sent. For a loom without the list's route, set
 * `legacy` with `setStubState`.
 */
export async function setStubCommands(
  request: APIRequestContext,
  id: number,
  hook: { commands?: StubCommand[]; refuse?: string },
): Promise<void> {
  const res = await request.put(`${LOOM_STUB_URL}/__stub/sessions/${id}/commands`, { data: hook });
  if (!res.ok()) throw new Error(`Stub commands set failed (${res.status()}): ${await res.text()}`);
}

/** Takes the stub session's jobs and logs away. */
export async function clearStubJobs(request: APIRequestContext, id: number): Promise<void> {
  const res = await request.delete(`${LOOM_STUB_URL}/__stub/sessions/${id}/jobs`);
  if (!res.ok()) throw new Error(`Stub jobs clear failed (${res.status()}): ${await res.text()}`);
}

/** Replies to the item's agent session as the user does (POST .../agent-session/send). */
export async function sendAgentReply(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  text: string,
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/agent-session/send`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { text },
  });
  if (!res.ok()) throw new Error(`Agent reply failed (${res.status()}): ${await res.text()}`);
}

/**
 * Ends a started agent's turn in the default namespace: the stub starts a session with a question open (status
 * Prompting, group needs_you), and Weaver keeps Land and Push disabled mid-turn. A reply leaves it Ready; this reads
 * the item's session until its row shows your_turn, so a page opened next finds Land and Push on offer.
 */
export async function endAgentTurn(request: APIRequestContext, testUser: TestUser, projectKey: string, itemNumber: number): Promise<void> {
  await sendAgentReply(request, testUser.token, projectKey, itemNumber, 'go on');
  const url = `${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/agent-session`;
  const deadline = Date.now() + 15000;
  for (;;) {
    const res = await request.get(url, { headers: { Authorization: `Bearer ${testUser.token}` } });
    if (res.ok() && (await res.json()).data.session.session_group === 'your_turn') return;
    if (Date.now() > deadline) throw new Error(`Agent on ${projectKey}-${itemNumber} never reached your_turn`);
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
}

/** Answers the stub agent's first question ("Which approach should I take?") with its first option, as the Answer button does. */
export async function answerAgentQuestion(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/agent-session/asks/ask-1/answer`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { answers: { 'Which approach should I take?': { labels: ['Small fix'] } } },
  });
  if (!res.ok()) throw new Error(`Agent answer failed (${res.status()}): ${await res.text()}`);
}

/**
 * Closes a started session (its first question still open) the way a person does without skipping the wrap-up, and
 * holds the close where it waits on a question: the agent's question answered so its turn ends, the close asked, the
 * worker's next tick sending the wrap-up (the stub records the message), then the stub's session set to `Prompting`
 * before the tick after it can see the turn end and move the close on. Returns once Weaver's row shows the close at
 * `wrapping_up` with the wrap-up sent and loom's status `Prompting`. The close stays there (the wrap-up's own
 * timeout is ten minutes) until the wrap-up is skipped.
 */
export async function closeWaitingOnQuestion(
  request: APIRequestContext,
  testUser: TestUser,
  projectKey: string,
  itemNumber: number,
): Promise<void> {
  const url = `${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/agent-session`;
  const headers = { Authorization: `Bearer ${testUser.token}` };
  const read = async () => (await (await request.get(url, { headers })).json()).data.session;
  await answerAgentQuestion(request, testUser.token, projectKey, itemNumber);
  const id = await loomSessionId(request, testUser, projectKey, itemNumber);
  await expect.poll(async () => (await read()).session_group, { timeout: 15000 }).toBe('your_turn');

  const closed = await request.post(`${url}/close`, { headers });
  if (!closed.ok()) throw new Error(`Agent close failed (${closed.status()}): ${await closed.text()}`);

  // The worker's loom.close task ticks every 30 s: one tick sends the wrap-up.
  await expect
    .poll(async () => (await stubSessions(request)).find((x) => x.id === id)?.replies.some((r) => r.includes('Rulings I made')) ?? false, {
      timeout: 90000,
      intervals: [500],
    })
    .toBe(true);
  await setStubState(request, id, { status: 'Prompting', group: 'needs_you' });
  // Each read stores loom's state on the row, as the worker's sync would.
  await expect
    .poll(
      async () => {
        const session = await read();
        return { step: session.close_step, sent: !!session.close_wrap_up_sent_at, status: session.status };
      },
      { timeout: 15000 },
    )
    .toEqual({ step: 'wrapping_up', sent: true, status: 'Prompting' });
}

/** Makes the loom agent bot a member of the project, so an agent can be started on its items. */
export async function addAgentBot(
  request: APIRequestContext,
  testUser: TestUser,
  project: { key: string },
  namespace = 'default',
): Promise<void> {
  const botId = await ensureLoomAgent(request, getAdminToken());
  await api.addMemberInNamespace(request, testUser.token, project.key, botId, 'member', namespace);
}

/** A repository mapped to a loom workspace (the stub's by default) and assigned to the project. */
export async function createWorkspaceRepo(
  request: APIRequestContext,
  testUser: TestUser,
  project: { key: string },
  namespace = 'default',
  workspace = LOOM_WORKSPACE,
) {
  const adminToken = getAdminToken();
  const suffix = randomUUID().slice(0, 8);
  const repo = await api.createNamespaceRepository(request, adminToken, namespace, {
    url: `https://git.example.test/e2e/agent-${suffix}`,
    name: `agent-repo-${suffix}`,
  });
  await api.updateNamespaceRepository(request, adminToken, namespace, repo.id, { loom_workspace: workspace });
  await api.assignProjectRepository(request, testUser.token, project.key, repo.id, namespace);
  return repo;
}

/**
 * A repository mapped to the stub's workspace, assigned to the project, the bot a member, and an item linked to it
 * and assigned to testUser (only the assignee may start an agent). `namespace` is the project's namespace.
 */
export async function setUpAgentItem(
  request: APIRequestContext,
  testUser: TestUser,
  project: { key: string },
  namespace = 'default',
  workspace = LOOM_WORKSPACE,
) {
  await addAgentBot(request, testUser, project, namespace);
  const repo = await createWorkspaceRepo(request, testUser, project, namespace, workspace);
  const item = await api.createWorkItem(request, testUser.token, project.key, {
    title: 'Fix login redirect', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
  }, namespace);
  return { repo, item, displayId: `${project.key}-${item.item_number}`, namespace };
}

/** The branch setUpMergedAgentItem gives the session: the one merged.git (test/e2e/fixtures/git/make-fixture.sh) merges into main. */
export const MERGED_BRANCH = 'e2e/merged-work';

/** The repository token of the GitHub stub's `send-*` repositories: any non-empty credential lets Weaver send and call the pull routes. */
export const SEND_REPOSITORY_TOKEN = 'ghp_e2e_send_repository_token';

/** The branch setUpPullRequestItem gives the session: the one pulls.git has, one commit ("pull work") ahead of main. */
export const PULL_BRANCH = 'e2e/pull-work';

/**
 * A repository mapped to the stub's workspace and mirrored from `<bare>.git` (the git stub serves it for every
 * repository `weaver-e2e/<prefix>-*`), assigned to the project, the bot a member, and an item linked to it and
 * assigned to testUser. It waits for the mirror's first sync, which both the merge scan and a pull request's compare
 * need, and sets the stub's branch for the item's session to `branch` before any start, since the first read of the
 * session from loom stores it. With a `token` the repository has a credential, as Send to GitHub needs.
 */
async function setUpMirroredAgentItem(
  request: APIRequestContext,
  testUser: TestUser,
  project: { key: string },
  prefix: 'merged' | 'pulls' | 'send-pulls',
  branch: string,
  token?: string,
) {
  await addAgentBot(request, testUser, project);
  const adminToken = getAdminToken();
  const suffix = randomUUID().slice(0, 8);
  const repo = await api.createNamespaceRepository(request, adminToken, 'default', {
    url: `weaver-e2e/${prefix}-${suffix}`,
    name: `${prefix}-${suffix}`,
    ...(token ? { token } : {}),
  });
  // The callers delete the repository only once this returns, so a step that throws deletes it here.
  try {
    await api.updateNamespaceRepository(request, adminToken, 'default', repo.id, { loom_workspace: LOOM_WORKSPACE });
    await api.assignProjectRepository(request, testUser.token, project.key, repo.id, 'default');
    const deadline = Date.now() + 30000;
    for (;;) {
      const res = await request.get(`${BASE_URL}/api/v1/namespaces/default/repositories`, {
        headers: { Authorization: `Bearer ${adminToken}` },
      });
      const status = res.ok() ? (await res.json()).data.find((r: { id: string }) => r.id === repo.id)?.mirror?.status : null;
      if (status === 'ok') break;
      if (Date.now() > deadline) throw new Error(`The mirror of ${repo.id} never reached ok (last: ${status})`);
      await new Promise((resolve) => setTimeout(resolve, 500));
    }
    const item = await api.createWorkItem(request, testUser.token, project.key, {
      title: 'Fix login redirect', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
    });
    const displayId = `${project.key}-${item.item_number}`;
    await setStubBranch(request, `[${displayId}]`, branch);
    return { repo, item, displayId, suffix };
  } catch (err) {
    // The step's error is the one reported; a failed delete is only logged.
    await api.deleteNamespaceRepository(request, adminToken, 'default', repo.id).catch((cleanupErr) => {
      console.error(`setUpMirroredAgentItem: deleting ${repo.id} failed after a set-up step had failed: ${cleanupErr}`);
    });
    throw err;
  }
}

/**
 * setUpAgentItem on a repository the worker mirrors from merged.git, the stub's branch for the item's session set to
 * MERGED_BRANCH: once the agent has started and the worker's merge scan has run, the session shows its branch merged.
 */
export async function setUpMergedAgentItem(request: APIRequestContext, testUser: TestUser, project: { key: string }) {
  const { repo, item, displayId } = await setUpMirroredAgentItem(request, testUser, project, 'merged', MERGED_BRANCH);
  return { repo, item, displayId };
}

/**
 * setUpAgentItem on a repository the worker mirrors from pulls.git, the stub's branch for the item's session set to
 * PULL_BRANCH: once the agent has started, a pull request opened from the session compares that branch with main, one
 * commit ("pull work", adding src/pull.go) ahead. The repository is named `pulls-<suffix>`, and `suffix` is returned.
 */
export async function setUpPullRequestItem(request: APIRequestContext, testUser: TestUser, project: { key: string }) {
  return setUpMirroredAgentItem(request, testUser, project, 'pulls', PULL_BRANCH);
}

/**
 * setUpPullRequestItem on a repository the GitHub stub also takes pushes to (`send-pulls-<suffix>`, a copy of pulls.git),
 * with a repository token so Weaver has a credential to send with.
 */
export async function setUpSendPullRequestItem(request: APIRequestContext, testUser: TestUser, project: { key: string }) {
  return setUpMirroredAgentItem(request, testUser, project, 'send-pulls', PULL_BRANCH, SEND_REPOSITORY_TOKEN);
}

/**
 * Starts the item's agent as testUser (POST .../agent-session) and waits until loom shows it waiting on its question.
 * The poll's GET stores loom's state on the row, as the worker's sync would, so the user's agent lists are fresh.
 */
export async function startAgentAndWait(
  request: APIRequestContext,
  testUser: TestUser,
  projectKey: string,
  itemNumber: number,
  namespace = 'default',
): Promise<void> {
  const url = `${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/agent-session`;
  const headers = { Authorization: `Bearer ${testUser.token}` };
  const started = await request.post(url, { headers, data: {} });
  if (started.status() !== 201) throw new Error(`Start agent failed (${started.status()}): ${await started.text()}`);
  const deadline = Date.now() + 15000;
  for (;;) {
    const res = await request.get(url, { headers });
    if (res.ok() && (await res.json()).data.session.session_group === 'needs_you') return;
    if (Date.now() > deadline) throw new Error(`Agent on ${projectKey}-${itemNumber} never reached needs_you`);
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
}

/**
 * Moves a started session as loom would: `working` (a reply that leaves the agent mid-turn), `finished`
 * (a reply that finishes it) or `paused` (paused in loom itself, through the stub's own endpoint). Then
 * reads the item's session as testUser until the row shows it; each read stores loom's state on the row,
 * as the worker's sync would.
 */
export async function driveAgent(
  request: APIRequestContext,
  testUser: TestUser,
  projectKey: string,
  itemNumber: number,
  to: 'working' | 'finished' | 'paused',
): Promise<void> {
  const url = `${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/agent-session`;
  const headers = { Authorization: `Bearer ${testUser.token}` };
  type Row = { loom_session_id: number | null; session_group: string | null; verdict: string | null };
  const read = async (): Promise<Row | null> => {
    const res = await request.get(url, { headers });
    return res.ok() ? (await res.json()).data.session : null;
  };
  if (to === 'paused') {
    const id = (await read())?.loom_session_id;
    if (!id) throw new Error(`${projectKey}-${itemNumber} has no loom session to pause`);
    const res = await request.post(`${LOOM_STUB_URL}/api/v1/sessions/${id}/pause`, {
      headers: { Authorization: `Bearer ${LOOM_STUB_TOKEN}` },
    });
    if (!res.ok()) throw new Error(`Stub pause failed (${res.status()}): ${await res.text()}`);
  } else {
    await sendAgentReply(request, testUser.token, projectKey, itemNumber, to === 'working' ? '[e2e] busy' : '[e2e] finish');
  }
  const reached = (s: Row) =>
    to === 'working' ? s.session_group === 'working' : to === 'finished' ? s.verdict === 'done' : s.session_group === 'paused';
  const deadline = Date.now() + 15000;
  for (;;) {
    const s = await read();
    if (s && reached(s)) return;
    if (Date.now() > deadline) throw new Error(`Agent on ${projectKey}-${itemNumber} never reached ${to}`);
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
}
