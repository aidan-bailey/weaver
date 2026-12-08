import type { APIRequestContext } from '@playwright/test';
import * as api from './api';
import { getAdminToken, type TestProject, type TestUser } from './fixtures';
import { randomUUID } from 'crypto';

// The loom stub (test/e2e/stubs/loom/server.mjs) and the API's LOOM_* settings in docker-compose.e2e.yml.
export const LOOM_AGENT_EMAIL = 'loom-agent@e2e.test';
export const LOOM_WORKSPACE = 'weaver-e2e';
/** A stub workspace whose launch-defaults answers 404, as a loom older than ADEVT-402 does: the Start dialog offers no account. */
export const LOOM_LEGACY_WORKSPACE = 'weaver-e2e-legacy';
export const LOOM_STUB_URL = process.env.LOOM_STUB_URL || 'http://localhost:7421';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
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
  status: string;
  group: string;
  created: {
    workspace: string;
    title: string;
    prompt: string;
    account?: string;
    model?: string;
    effort?: string;
    mcp_servers?: Record<string, { command: string; env?: Record<string, string> }>;
  };
  answers: { ask: string; body: Record<string, unknown> }[];
  replies: string[];
  paused: boolean;
  killed: boolean;
}

/** What Weaver sent the stub, session by session. */
export async function stubSessions(request: APIRequestContext): Promise<StubSession[]> {
  const res = await request.get(`${LOOM_STUB_URL}/__stub/sessions`);
  if (!res.ok()) throw new Error(`Loom stub sessions failed (${res.status()})`);
  return res.json();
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
  const adminToken = getAdminToken();
  const botId = await ensureLoomAgent(request, adminToken);
  await api.addMemberInNamespace(request, testUser.token, project.key, botId, 'member', namespace);
  const suffix = randomUUID().slice(0, 8);
  const repo = await api.createNamespaceRepository(request, adminToken, namespace, {
    url: `https://git.example.test/e2e/agent-${suffix}`,
    name: `agent-repo-${suffix}`,
  });
  await api.updateNamespaceRepository(request, adminToken, namespace, repo.id, { loom_workspace: workspace });
  await api.assignProjectRepository(request, testUser.token, project.key, repo.id, namespace);
  const item = await api.createWorkItem(request, testUser.token, project.key, {
    title: 'Fix login redirect', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
  }, namespace);
  return { repo, item, displayId: `${project.key}-${item.item_number}`, namespace };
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
