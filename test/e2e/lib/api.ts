import { APIRequestContext, APIResponse } from '@playwright/test';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

interface LoginResponse {
  data: {
    token: string;
    user: { id: string; email: string; display_name: string; global_role: string };
    force_password_change: boolean;
  };
}

interface CreateUserResponse {
  data: {
    user: { id: string; email: string; display_name: string };
    temporary_password: string;
  };
}

export async function login(request: APIRequestContext, email: string, password: string): Promise<LoginResponse['data']> {
  const res = await request.post(`${BASE_URL}/api/v1/auth/login`, {
    data: { email, password },
  });
  if (!res.ok()) throw new Error(`Login failed (${res.status()}): ${await res.text()}`);
  const body: LoginResponse = await res.json();
  return body.data;
}

export async function createUser(
  request: APIRequestContext,
  adminToken: string,
  email: string,
  displayName: string,
): Promise<CreateUserResponse['data']> {
  const res = await request.post(`${BASE_URL}/api/v1/admin/users`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: { email, display_name: displayName },
  });
  if (!res.ok()) throw new Error(`Create user failed (${res.status()}): ${await res.text()}`);
  const body: CreateUserResponse = await res.json();
  return body.data;
}

export async function changePassword(
  request: APIRequestContext,
  token: string,
  oldPassword: string,
  newPassword: string,
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/auth/change-password`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { old_password: oldPassword, new_password: newPassword },
  });
  if (!res.ok()) throw new Error(`Change password failed (${res.status()}): ${await res.text()}`);
}

export async function createProject(
  request: APIRequestContext,
  token: string,
  key: string,
  name: string,
  namespace = 'default',
): Promise<{ id: string; key: string; name: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { key, name },
  });
  if (!res.ok()) throw new Error(`Create project failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

/** Sets some of a project's "agents need a person to" switches; one left out stays as it is. */
export async function setAgentWalls(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  walls: Partial<Record<'merge' | 'push' | 'done' | 'delete', boolean>>,
): Promise<void> {
  const res = await request.patch(`${BASE_URL}/api/v1/default/projects/${projectKey}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { agent_walls: walls },
  });
  if (!res.ok()) throw new Error(`Set agent walls failed (${res.status()}): ${await res.text()}`);
}

export async function listUsers(
  request: APIRequestContext,
  adminToken: string,
): Promise<{ id: string; email: string; is_active: boolean }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/users`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`List users failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function setMaxProjects(
  request: APIRequestContext,
  adminToken: string,
  userId: string,
  maxProjects: number,
): Promise<void> {
  const res = await request.patch(`${BASE_URL}/api/v1/admin/users/${userId}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: { max_projects: maxProjects },
  });
  if (!res.ok()) throw new Error(`Set max projects failed (${res.status()}): ${await res.text()}`);
}

export async function setMaxNamespaces(
  request: APIRequestContext,
  adminToken: string,
  userId: string,
  maxNamespaces: number,
): Promise<void> {
  const res = await request.patch(`${BASE_URL}/api/v1/admin/users/${userId}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: { max_namespaces: maxNamespaces },
  });
  if (!res.ok()) throw new Error(`Set max namespaces failed (${res.status()}): ${await res.text()}`);
}

export async function deactivateUser(
  request: APIRequestContext,
  adminToken: string,
  userId: string,
): Promise<void> {
  const res = await request.patch(`${BASE_URL}/api/v1/admin/users/${userId}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: { is_active: false },
  });
  if (!res.ok()) throw new Error(`Deactivate user failed (${res.status()}): ${await res.text()}`);
}

export async function addMember(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  userId: string,
  role: string,
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/members`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { user_id: userId, role },
  });
  if (!res.ok()) throw new Error(`Add member failed (${res.status()}): ${await res.text()}`);
}

export async function updateMemberRole(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  userId: string,
  role: string,
): Promise<void> {
  const res = await request.patch(`${BASE_URL}/api/v1/default/projects/${projectKey}/members/${userId}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { role },
  });
  if (!res.ok()) throw new Error(`Update member role failed (${res.status()}): ${await res.text()}`);
}

export async function removeMember(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  userId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/default/projects/${projectKey}/members/${userId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Remove member failed (${res.status()}): ${await res.text()}`);
}

export async function setProjectUserSetting(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  key: string,
  value: unknown,
): Promise<void> {
  const res = await request.put(`${BASE_URL}/api/v1/default/projects/${projectKey}/user-settings/${key}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { value },
  });
  if (!res.ok()) throw new Error(`Set project user setting failed (${res.status()}): ${await res.text()}`);
}

export async function createWorkItem(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  data: { title: string; type: string; description?: string; priority?: string; complexity?: string | null; assignee_id?: string; watcher_ids?: string[]; queue_id?: string; repository_ids?: string[] },
  namespace = 'default',
): Promise<{ id: string; item_number: number; display_id: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create work item failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function updateWorkItem(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  data: Record<string, unknown> & { complexity?: string | null },
  namespace = 'default',
): Promise<void> {
  const res = await request.patch(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Update work item failed (${res.status()}): ${await res.text()}`);
}

export async function getWorkItem(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  namespace = 'default',
): Promise<{
  id: string;
  display_id: string;
  item_number: number;
  title: string;
  status: string;
  priority?: string;
  /** A level (`low`, `medium`, `high`, `xhigh`); left out when unset. */
  complexity?: string;
  /** Left out when unset. */
  assignee_id?: string;
  description: string | null;
  blocker_summary: { open: number };
  sub_item_summary?: { total: number; completed: number; blocked: number } | null;
}> {
  const res = await request.get(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Get work item failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listAttachments(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
): Promise<Array<{ id: string; filename: string; size_bytes: number }>> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/attachments`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List attachments failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function addComment(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  body: string,
  namespace = 'default',
): Promise<{ id: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/comments`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { body },
  });
  if (!res.ok()) throw new Error(`Add comment failed (${res.status()}): ${await res.text()}`);
  const json = await res.json();
  return json.data;
}

export async function updateComment(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  commentId: string,
  body: string,
): Promise<void> {
  const res = await request.patch(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/comments/${commentId}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { body },
  });
  if (!res.ok()) throw new Error(`Update comment failed (${res.status()}): ${await res.text()}`);
}

interface CommentAnchorResponse {
  revision_id: string;
  revision_number: number;
  start_line: number;
  start_col: number;
  end_line: number;
  end_col: number;
  snippet: string;
  status: 'active' | 'outdated';
}

interface CommentResponse {
  id: string;
  body: string;
  anchor?: CommentAnchorResponse | null;
  parent_comment_id?: string | null;
  /** The assistant agent whose key wrote the comment; absent on anything else. */
  via_agent?: { key: string; name: string };
}

export async function addInlineComment(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  body: string,
  anchor: { start_line: number; start_col?: number; end_line: number; end_col?: number; snippet: string },
): Promise<CommentResponse> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/comments`, {
    headers: { Authorization: `Bearer ${token}` },
    data: {
      body,
      anchor: { start_col: 1, end_col: 1, ...anchor },
    },
  });
  if (!res.ok()) throw new Error(`Add inline comment failed (${res.status()}): ${await res.text()}`);
  const json = await res.json();
  return json.data;
}

export async function addInlineReply(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  body: string,
  parentCommentId: string,
): Promise<CommentResponse> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/comments`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { body, parent_comment_id: parentCommentId },
  });
  if (!res.ok()) throw new Error(`Add inline reply failed (${res.status()}): ${await res.text()}`);
  const json = await res.json();
  return json.data;
}

export async function listComments(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
): Promise<CommentResponse[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/comments`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List comments failed (${res.status()}): ${await res.text()}`);
  const json = await res.json();
  return json.data;
}

interface DescriptionRevisionResponse {
  id: string;
  revision_number: number;
  content: string;
  content_hash: string;
}

export async function listDescriptionRevisions(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
): Promise<DescriptionRevisionResponse[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/description-revisions`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List description revisions failed (${res.status()}): ${await res.text()}`);
  const json = await res.json();
  return json.data;
}

export async function createTimeEntry(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  data: { started_at: string; duration_seconds: number; description?: string },
): Promise<{ id: string; duration_seconds: number }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/time-entries`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create time entry failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listTimeEntries(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
): Promise<{ entries: { id: string; duration_seconds: number; description?: string }[]; total_logged_seconds: number }> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/time-entries`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List time entries failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteTimeEntry(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  entryId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/time-entries/${entryId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Delete time entry failed (${res.status()}): ${await res.text()}`);
}

// --- Milestones ---

export async function createMilestone(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  data: { name: string; due_date?: string },
  namespace = 'default',
): Promise<{ id: string; name: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/milestones`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create milestone failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listMilestones(
  request: APIRequestContext,
  token: string,
  projectKey: string,
): Promise<{ id: string; name: string }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/milestones`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List milestones failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

// --- Relations ---

export async function createRelation(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  data: { target_display_id: string; relation_type: string },
  namespace = 'default',
): Promise<{ id: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/relations`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create relation failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listRelations(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
): Promise<{ id: string; source_display_id: string; target_display_id: string; relation_type: string }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/relations`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List relations failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

/** POST a relation and return the status and body rather than throwing on an error status. */
export async function tryCreateRelation(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  data: { target_display_id: string; relation_type: string },
): Promise<{ status: number; body: any }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/relations`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  return { status: res.status(), body: await res.json().catch(() => null) };
}

/** PATCH a work item and return the status and body (updateWorkItem discards the body). */
export async function patchWorkItem(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  data: Record<string, unknown>,
): Promise<{ status: number; body: any }> {
  const res = await request.patch(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  return { status: res.status(), body: await res.json().catch(() => null) };
}

export async function deleteWorkItem(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Delete work item failed (${res.status()}): ${await res.text()}`);
}

// --- Inbox ---

export async function addToInbox(
  request: APIRequestContext,
  token: string,
  workItemId: string,
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/user/inbox`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { work_item_id: workItemId },
  });
  if (!res.ok()) throw new Error(`Add to inbox failed (${res.status()}): ${await res.text()}`);
}

export async function listInboxItems(
  request: APIRequestContext,
  token: string,
  params?: { search?: string; include_completed?: boolean; project?: string[] },
): Promise<{ items: { id: string; work_item_id: string; position: number; display_id: string; title: string; status: string; status_category: string; project_key: string }[]; total: number }> {
  const query = new URLSearchParams();
  if (params?.search) query.set('search', params.search);
  if (params?.include_completed) query.set('include_completed', 'true');
  if (params?.project?.length) query.set('project', params.project.join(','));
  const qs = query.toString();
  const url = `${BASE_URL}/api/v1/user/inbox${qs ? `?${qs}` : ''}`;
  const res = await request.get(url, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List inbox items failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function removeFromInbox(
  request: APIRequestContext,
  token: string,
  inboxItemId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/user/inbox/${inboxItemId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Remove from inbox failed (${res.status()}): ${await res.text()}`);
}

export async function reorderInboxItem(
  request: APIRequestContext,
  token: string,
  inboxItemId: string,
  position: number,
): Promise<void> {
  const res = await request.patch(`${BASE_URL}/api/v1/user/inbox/${inboxItemId}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { position },
  });
  if (!res.ok()) throw new Error(`Reorder inbox item failed (${res.status()}): ${await res.text()}`);
}

export async function getInboxCount(
  request: APIRequestContext,
  token: string,
): Promise<number> {
  const res = await request.get(`${BASE_URL}/api/v1/user/inbox/count`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Get inbox count failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data.count;
}

export async function clearCompletedInbox(
  request: APIRequestContext,
  token: string,
): Promise<number> {
  const res = await request.delete(`${BASE_URL}/api/v1/user/inbox/completed`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Clear completed inbox failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data.removed;
}

// --- Saved Searches ---

export async function createSavedSearch(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  data: { name: string; filters: Record<string, unknown>; view_mode: string; shared: boolean },
): Promise<{ id: string; name: string; scope: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/saved-searches`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create saved search failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listSavedSearches(
  request: APIRequestContext,
  token: string,
  projectKey: string,
): Promise<{ id: string; name: string; scope: string; filters: Record<string, unknown>; view_mode: string }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/saved-searches`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List saved searches failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteSavedSearch(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  searchId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/default/projects/${projectKey}/saved-searches/${searchId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Delete saved search failed (${res.status()}): ${await res.text()}`);
}

export async function updateSavedSearch(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  searchId: string,
  data: { name?: string; filters?: Record<string, unknown>; view_mode?: string; position?: number },
): Promise<{ id: string; name: string; scope: string; position: number }> {
  const res = await request.patch(`${BASE_URL}/api/v1/default/projects/${projectKey}/saved-searches/${searchId}`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Update saved search failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

// --- Admin Workflows ---

export interface WorkflowStatus {
  name: string;
  display_name: string;
  category: string;
  position: number;
  color?: string | null;
}

export interface WorkflowTransition {
  from_status: string;
  to_status: string;
  name?: string | null;
}

export interface CreateWorkflowInput {
  name: string;
  description?: string | null;
  statuses: WorkflowStatus[];
  transitions: WorkflowTransition[];
  /** Whether agent sessions move the workflow's items. A write that leaves it out keeps the stored value. */
  agent_moves_items?: boolean;
  /** The status key a merged pull request moves its items to; '' clears it on an update, and a write that leaves it out keeps it. */
  merged_status?: string;
}

export async function listWorkflows(
  request: APIRequestContext,
  adminToken: string,
): Promise<
  { id: string; name: string; description: string | null; is_default: boolean; agent_moves_items: boolean; merged_status: string | null }[]
> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/workflows`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`List workflows failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function getWorkflow(
  request: APIRequestContext,
  adminToken: string,
  workflowId: string,
): Promise<WorkflowDetail> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/workflows/${workflowId}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Get workflow failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listSystemStatuses(
  request: APIRequestContext,
  adminToken: string,
): Promise<{ name: string; display_name: string; category: string }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/workflows/statuses`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`List system statuses failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function getTransitionsMap(
  request: APIRequestContext,
  adminToken: string,
  workflowId: string,
): Promise<Record<string, { from_status: string; to_status: string }[]>> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/workflows/${workflowId}/transitions`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Get transitions map failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteWorkflow(
  request: APIRequestContext,
  adminToken: string,
  workflowId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/admin/workflows/${workflowId}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  // 404 is OK — may already be deleted
  if (!res.ok() && res.status() !== 404) {
    throw new Error(`Delete workflow failed (${res.status()}): ${await res.text()}`);
  }
}

export async function createWorkflow(
  request: APIRequestContext,
  adminToken: string,
  input: CreateWorkflowInput,
): Promise<{ id: string; name: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/admin/workflows`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: input,
  });
  if (!res.ok()) throw new Error(`Create workflow failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listProjectWorkflows(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  namespaceSlug = 'default',
): Promise<{ id: string; name: string; is_default: boolean; statuses: WorkflowStatusDetail[] }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/${namespaceSlug}/projects/${projectKey}/workflows`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List project workflows failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function setProjectTypeWorkflow(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  workItemType: string,
  workflowId: string,
): Promise<void> {
  const res = await request.put(
    `${BASE_URL}/api/v1/default/projects/${projectKey}/type-workflows/${workItemType}`,
    {
      headers: { Authorization: `Bearer ${token}` },
      data: { workflow_id: workflowId },
    },
  );
  if (!res.ok()) throw new Error(`Set type workflow failed (${res.status()}): ${await res.text()}`);
}

/** Sets the project's default workflow, the one its board and list page show (they don't resolve a per-type workflow). */
export async function setProjectDefaultWorkflow(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  workflowId: string,
): Promise<void> {
  const res = await request.patch(`${BASE_URL}/api/v1/default/projects/${projectKey}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { default_workflow_id: workflowId },
  });
  if (!res.ok()) throw new Error(`Set project default workflow failed (${res.status()}): ${await res.text()}`);
}

/** The project's default workflow, or null when it has none. */
export async function getProjectDefaultWorkflow(
  request: APIRequestContext,
  token: string,
  projectKey: string,
): Promise<string | null> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Get project failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data.default_workflow_id ?? null;
}

/** The workflow the project maps each work item type to. */
export async function listProjectTypeWorkflows(
  request: APIRequestContext,
  token: string,
  projectKey: string,
): Promise<{ work_item_type: string; workflow_id: string }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/type-workflows`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List type workflows failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

/** A workflow status as the API returns it. */
export interface WorkflowStatusDetail {
  name: string;
  display_name: string;
  category: string;
  position: number;
}

export interface WorkflowDetail {
  id: string;
  project_id?: string;
  name: string;
  agent_moves_items: boolean;
  merged_status: string | null;
  statuses: WorkflowStatusDetail[];
  transitions: { id: string; from_status: string; to_status: string; name?: string | null }[];
}

/** Replaces an admin workflow's statuses and transitions (PATCH /admin/workflows/:id). */
export async function updateWorkflow(
  request: APIRequestContext,
  adminToken: string,
  workflowId: string,
  input: Partial<CreateWorkflowInput>,
): Promise<WorkflowDetail> {
  const res = await request.patch(`${BASE_URL}/api/v1/admin/workflows/${workflowId}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: input,
  });
  if (!res.ok()) throw new Error(`Update workflow failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

/** Creates a project-scoped workflow and returns its detail, transitions included. */
export async function createProjectWorkflow(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  input: CreateWorkflowInput,
  namespaceSlug = 'default',
): Promise<WorkflowDetail> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespaceSlug}/projects/${projectKey}/workflows`, {
    headers: { Authorization: `Bearer ${token}` },
    data: input,
  });
  if (!res.ok()) throw new Error(`Create project workflow failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

// --- Transition actions (admin) ---

export interface TransitionAction {
  id: string;
  transition_id: string;
  action_type: 'start_session' | 'prompt_session' | 'end_session' | 'run_agent';
  /** The assistant agent's key: a chat agent on a run_agent action, a session agent on a start_session action (null for none). */
  agent: string | null;
  prompt: string | null;
  skill_name: string | null;
  context_fields: string[];
  session_policy: 'new' | 'reuse' | 'reuse_or_new' | 'end' | 'item_chat';
  post_output_as_comment: boolean;
  allow_home_repo: boolean;
  continue_branch: boolean;
  enabled: boolean;
  position: number;
  created_by: string | null;
}

export function transitionActionsUrl(workflowId: string, transitionId: string): string {
  return `${BASE_URL}/api/v1/admin/workflows/${workflowId}/transitions/${transitionId}/actions`;
}

export async function listTransitionActions(
  request: APIRequestContext,
  adminToken: string,
  workflowId: string,
  transitionId: string,
): Promise<TransitionAction[]> {
  const res = await request.get(transitionActionsUrl(workflowId, transitionId), {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`List transition actions failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

/** What a save sends. `run_assistant_skill` is the old name of `run_agent`; the API saves it as `run_agent` naming the Assistant. */
export type TransitionActionInput = Partial<Omit<TransitionAction, 'id' | 'transition_id' | 'position' | 'created_by' | 'action_type'>> & {
  action_type?: TransitionAction['action_type'] | 'run_assistant_skill';
};

export async function createTransitionAction(
  request: APIRequestContext,
  adminToken: string,
  workflowId: string,
  transitionId: string,
  input: TransitionActionInput,
): Promise<TransitionAction> {
  const res = await request.post(transitionActionsUrl(workflowId, transitionId), {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: input,
  });
  if (!res.ok()) throw new Error(`Create transition action failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

/** Changes a transition action (PATCH .../actions/:id); only the fields in `patch` change. */
export async function updateTransitionAction(
  request: APIRequestContext,
  adminToken: string,
  workflowId: string,
  transitionId: string,
  actionId: string,
  patch: TransitionActionInput,
): Promise<TransitionAction> {
  const res = await request.patch(`${transitionActionsUrl(workflowId, transitionId)}/${actionId}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: patch,
  });
  if (!res.ok()) throw new Error(`Update transition action failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

export async function deleteTransitionAction(
  request: APIRequestContext,
  adminToken: string,
  workflowId: string,
  transitionId: string,
  actionId: string,
): Promise<void> {
  const res = await request.delete(`${transitionActionsUrl(workflowId, transitionId)}/${actionId}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Delete transition action failed (${res.status()}): ${await res.text()}`);
}

// --- Preferences ---

export async function setPreference(
  request: APIRequestContext,
  token: string,
  key: string,
  value: unknown,
): Promise<void> {
  const res = await request.put(`${BASE_URL}/api/v1/user/preferences/${key}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { value },
  });
  if (!res.ok()) throw new Error(`Set preference failed (${res.status()}): ${await res.text()}`);
}

/** Deletes a user preference, so the app reads it as never set; a key never set is not an error. */
export async function deletePreference(request: APIRequestContext, token: string, key: string): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/user/preferences/${key}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok() && res.status() !== 404) throw new Error(`Delete preference failed (${res.status()}): ${await res.text()}`);
}

/** A user preference's value, or undefined when the user has never set it. */
export async function getPreference(request: APIRequestContext, token: string, key: string): Promise<unknown> {
  const res = await request.get(`${BASE_URL}/api/v1/user/preferences/${key}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (res.status() === 404) return undefined;
  if (!res.ok()) throw new Error(`Get preference failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data?.value;
}

// --- SMTP Config ---

export interface SMTPConfig {
  enabled: boolean;
  smtp_host: string;
  smtp_port: number;
  imap_host: string;
  imap_port: number;
  username: string;
  password: string;
  encryption: 'starttls' | 'tls' | 'none';
  from_address: string;
  from_name: string;
}

export async function setSMTPConfig(
  request: APIRequestContext,
  adminToken: string,
  config: SMTPConfig,
): Promise<SMTPConfig> {
  const res = await request.put(`${BASE_URL}/api/v1/admin/settings/smtp_config`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: config,
  });
  if (!res.ok()) throw new Error(`Set SMTP config failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function getSMTPConfig(
  request: APIRequestContext,
  adminToken: string,
): Promise<SMTPConfig> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/settings/smtp_config`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Get SMTP config failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteSMTPConfig(
  request: APIRequestContext,
  adminToken: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/admin/settings/smtp_config`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  // 404 is OK — means it was already gone
  if (!res.ok() && res.status() !== 404) {
    throw new Error(`Delete SMTP config failed (${res.status()}): ${await res.text()}`);
  }
}

export async function resetSMTPConfig(
  request: APIRequestContext,
  adminToken: string,
): Promise<void> {
  // Reset to a clean disabled state
  await setSMTPConfig(request, adminToken, {
    enabled: false,
    smtp_host: '',
    smtp_port: 587,
    imap_host: '',
    imap_port: 993,
    username: '',
    password: '',
    encryption: 'starttls',
    from_address: '',
    from_name: '',
  });
}

export interface ModelProviderConfig {
  provider: string;
  model: string;
  base_url: string;
  api_key: string;
  key_unreadable: boolean;
}

export async function getModelProvider(
  request: APIRequestContext,
  adminToken: string,
): Promise<ModelProviderConfig> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/settings/model_provider`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Get model provider failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function setModelProvider(
  request: APIRequestContext,
  adminToken: string,
  config: Partial<Pick<ModelProviderConfig, 'provider' | 'model' | 'base_url' | 'api_key'>>,
): Promise<ModelProviderConfig> {
  const res = await request.put(`${BASE_URL}/api/v1/admin/settings/model_provider`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: config,
  });
  if (!res.ok()) throw new Error(`Set model provider failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteModelProvider(
  request: APIRequestContext,
  adminToken: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/admin/settings/model_provider`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  // 404 is OK: it means the setting was already gone
  if (!res.ok() && res.status() !== 404) {
    throw new Error(`Delete model provider failed (${res.status()}): ${await res.text()}`);
  }
}

/**
 * One setting as the generic list route returns it, with the response's raw
 * text, so a test can assert that a secret appears nowhere in it. `value` is
 * undefined when the setting is unset.
 */
export async function getSystemSettingRaw(
  request: APIRequestContext,
  adminToken: string,
  key: string,
): Promise<{ value: any; text: string }> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/settings`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  const text = await res.text();
  if (!res.ok()) throw new Error(`List system settings failed (${res.status()}): ${text}`);
  const rows: { key: string; value: any }[] = JSON.parse(text).data;
  return { value: rows.find((r) => r.key === key)?.value, text };
}

export interface ItemChecksStatus {
  enabled: boolean;
  waiting: number;
  paused: { reason: string; message: string; since: string; retry_at: string } | null;
}

/** The Features card's state as the admin route answers it. */
export async function getItemChecksStatus(
  request: APIRequestContext,
  adminToken: string,
): Promise<ItemChecksStatus> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/item-checks`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Get item checks status failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

/**
 * The Ollama stub answers no /api/tags, so the server keeps `ollama_available` false and rewrites
 * it every 60 s, and semantic search refuses to turn on without it. Set the flag and turn the
 * switch on straight after; a probe that lands between the two makes the second call answer 400,
 * so the pair is tried up to three times.
 */
export async function enableSemanticSearch(request: APIRequestContext, adminToken: string): Promise<void> {
  let last = '';
  for (let attempt = 0; attempt < 3; attempt++) {
    await setSystemSetting(request, adminToken, 'ollama_available', true);
    const res = await request.put(`${BASE_URL}/api/v1/admin/settings/feature_semantic_search`, {
      headers: { Authorization: `Bearer ${adminToken}` },
      data: { value: true },
    });
    if (res.ok()) return;
    last = `${res.status()}: ${await res.text()}`;
    if (res.status() !== 400) break;
  }
  throw new Error(`Enable semantic search failed (${last})`);
}

export interface ItemFindingE2E {
  id: string;
  kind: string;
  confidence: string;
  dismissed_at: string | null;
  other: { display_id: string };
}

/** An item's item check findings as the item page reads them; `includeDismissed` adds the dismissed ones. */
export async function listFindings(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  opts: { includeDismissed?: boolean; namespace?: string } = {},
): Promise<ItemFindingE2E[]> {
  const namespace = opts.namespace ?? 'default';
  const query = opts.includeDismissed ? '?include_dismissed=true' : '';
  const res = await request.get(
    `${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/findings${query}`,
    { headers: { Authorization: `Bearer ${token}` } },
  );
  if (!res.ok()) throw new Error(`List findings failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

/** Restores a dismissed item check finding, as the item page's Restore does. */
export async function restoreFinding(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  findingId: string,
  namespace = 'default',
): Promise<void> {
  const res = await request.post(
    `${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/findings/${findingId}/restore`,
    { headers: { Authorization: `Bearer ${token}` } },
  );
  if (!res.ok()) throw new Error(`Restore finding failed (${res.status()}): ${await res.text()}`);
}

/** The unauthenticated settings the web app reads at load (`feature_*` switches among them). */
export async function getPublicSettings(request: APIRequestContext): Promise<Record<string, unknown>> {
  const res = await request.get(`${BASE_URL}/api/v1/settings/public`);
  if (!res.ok()) throw new Error(`Get public settings failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

/** Configure SMTP to use Mailpit (for E2E email tests). */
export async function configureMailpitSMTP(
  request: APIRequestContext,
  adminToken: string,
): Promise<void> {
  await setSMTPConfig(request, adminToken, {
    enabled: true,
    smtp_host: 'mailpit',
    smtp_port: 1025,
    imap_host: '',
    imap_port: 993,
    username: 'test@e2e.local',
    password: 'unused',
    encryption: 'none',
    from_address: 'noreply@e2e.local',
    from_name: 'Weaver E2E',
  });
}

// --- System Settings ---

export async function setSystemSetting(
  request: APIRequestContext,
  adminToken: string,
  key: string,
  value: unknown,
): Promise<void> {
  const res = await request.put(`${BASE_URL}/api/v1/admin/settings/${key}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: { value },
  });
  if (!res.ok()) throw new Error(`Set system setting failed (${res.status()}): ${await res.text()}`);
}

export async function deleteSystemSetting(
  request: APIRequestContext,
  adminToken: string,
  key: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/admin/settings/${key}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  // 404 is fine — setting may not exist yet
  if (!res.ok() && res.status() !== 404) throw new Error(`Delete system setting failed (${res.status()}): ${await res.text()}`);
}

// --- GitHub issue sync settings (instance-wide; intervals in seconds) ---

export interface IssueSyncSettings {
  enabled: boolean;
  interval_seconds: number;
  anon_interval_seconds: number;
}

/** The values in effect: the saved ones, else the environment's. */
export async function getIssueSyncSettings(
  request: APIRequestContext,
  adminToken: string,
): Promise<IssueSyncSettings> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/settings/github_issue_sync`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Get issue sync settings failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function setIssueSyncSettings(
  request: APIRequestContext,
  adminToken: string,
  settings: IssueSyncSettings,
): Promise<IssueSyncSettings> {
  const res = await request.put(`${BASE_URL}/api/v1/admin/settings/github_issue_sync`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: settings,
  });
  if (!res.ok()) throw new Error(`Set issue sync settings failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

/** Back to the environment's values (sync on). Answers 204 whether or not anything was saved. */
export async function deleteIssueSyncSettings(
  request: APIRequestContext,
  adminToken: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/admin/settings/github_issue_sync`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Delete issue sync settings failed (${res.status()}): ${await res.text()}`);
}

// --- GitHub CI sync settings (instance-wide; intervals in seconds) ---

export interface CISyncSettings {
  enabled: boolean;
  interval_seconds: number;
  active_interval_seconds: number;
  anon_interval_seconds: number;
}

/** The values in effect: the saved ones, else the environment's. */
export async function getCISyncSettings(request: APIRequestContext, adminToken: string): Promise<CISyncSettings> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/settings/github_ci_sync`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Get CI sync settings failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

export async function setCISyncSettings(
  request: APIRequestContext,
  adminToken: string,
  settings: CISyncSettings,
): Promise<CISyncSettings> {
  const res = await request.put(`${BASE_URL}/api/v1/admin/settings/github_ci_sync`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: settings,
  });
  if (!res.ok()) throw new Error(`Set CI sync settings failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

/** Back to the environment's values. Answers 204 whether or not anything was saved. */
export async function deleteCISyncSettings(request: APIRequestContext, adminToken: string): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/admin/settings/github_ci_sync`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Delete CI sync settings failed (${res.status()}): ${await res.text()}`);
}

/** Enable email auth (login + registration). Requires SMTP to be configured first. */
export async function enableEmailAuth(
  request: APIRequestContext,
  adminToken: string,
): Promise<void> {
  await setSystemSetting(request, adminToken, 'auth_email_login_enabled', true);
  await setSystemSetting(request, adminToken, 'auth_email_registration_enabled', true);
}

/** Disable email registration. */
export async function disableEmailRegistration(
  request: APIRequestContext,
  adminToken: string,
): Promise<void> {
  await setSystemSetting(request, adminToken, 'auth_email_registration_enabled', false);
}

// --- Mailpit ---

const MAILPIT_URL = process.env.MAILPIT_URL || 'http://localhost:8025';

interface MailpitMessage {
  ID: string;
  From: { Address: string; Name: string };
  To: { Address: string; Name: string }[];
  Subject: string;
  Snippet: string;
}

interface MailpitMessageDetail extends MailpitMessage {
  HTML: string;
  Text: string;
}

export async function getMailpitMessages(
  request: APIRequestContext,
): Promise<MailpitMessage[]> {
  const res = await request.get(`${MAILPIT_URL}/api/v1/messages`);
  if (!res.ok()) throw new Error(`Mailpit list failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.messages ?? [];
}

export async function getMailpitMessage(
  request: APIRequestContext,
  id: string,
): Promise<MailpitMessageDetail> {
  const res = await request.get(`${MAILPIT_URL}/api/v1/message/${id}`);
  if (!res.ok()) throw new Error(`Mailpit get failed (${res.status()}): ${await res.text()}`);
  return await res.json();
}

export async function deleteMailpitMessages(
  request: APIRequestContext,
): Promise<void> {
  await request.delete(`${MAILPIT_URL}/api/v1/messages`);
}

export async function searchMailpitMessages(
  request: APIRequestContext,
  query: string,
): Promise<MailpitMessage[]> {
  const res = await request.get(`${MAILPIT_URL}/api/v1/search`, {
    params: { query },
  });
  if (!res.ok()) throw new Error(`Mailpit search failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.messages ?? [];
}

/**
 * Poll Mailpit for a message sent to a specific email address.
 * Returns the full message detail once found, or throws after timeout.
 */
export async function waitForMailpitMessage(
  request: APIRequestContext,
  recipientEmail: string,
  { timeoutMs = 5000, intervalMs = 500 } = {},
): Promise<MailpitMessageDetail> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const messages = await searchMailpitMessages(request, `to:${recipientEmail}`);
    if (messages.length > 0) {
      return getMailpitMessage(request, messages[0].ID);
    }
    await new Promise((r) => setTimeout(r, intervalMs));
  }
  throw new Error(`No Mailpit message found for ${recipientEmail} within ${timeoutMs}ms`);
}

// --- User Search ---

export interface UserSearchResultE2E {
  id: string;
  email: string;
  display_name: string;
  global_role: string;
  namespace_slugs?: string[];
  kind?: 'person' | 'agent';
}

export async function searchUsers(
  request: APIRequestContext,
  token: string,
  query?: string,
): Promise<UserSearchResultE2E[]> {
  const params = query ? `?q=${encodeURIComponent(query)}` : '';
  const res = await request.get(`${BASE_URL}/api/v1/users${params}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Search users failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

// --- Invites ---

export async function createInvite(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  role: string,
): Promise<{ code: string; url: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/invites`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { role },
  });
  if (!res.ok()) throw new Error(`Create invite failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listInvites(
  request: APIRequestContext,
  token: string,
  projectKey: string,
): Promise<any[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/invites`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List invites failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listMembers(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  namespace = 'default',
): Promise<any[]> {
  const res = await request.get(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/members`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List members failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function createEmailInvite(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  email: string,
  role: string,
): Promise<{ code?: string; url?: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/invites`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { role, email },
  });
  if (!res.ok()) throw new Error(`Create email invite failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

// --- Watchers ---

export async function toggleWatch(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
): Promise<{ is_watching: boolean }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/watch`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Toggle watch failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function addWatcher(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  userId: string,
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/watchers`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { user_id: userId },
  });
  if (!res.ok()) throw new Error(`Add watcher failed (${res.status()}): ${await res.text()}`);
}

export async function removeWatcher(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  userId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/watchers/${userId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Remove watcher failed (${res.status()}): ${await res.text()}`);
}

export async function listWatchers(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
): Promise<unknown> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/watchers`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List watchers failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listWatchedItems(
  request: APIRequestContext,
  token: string,
  projectKeys?: string | string[],
): Promise<{ data: Array<{ id: string; title: string; item_number: number; display_id: string; project_key: string }>, meta: { total: number; has_more: boolean } }> {
  const params = new URLSearchParams({ mode: 'list' });
  if (projectKeys) {
    const keys = Array.isArray(projectKeys) ? projectKeys.join(',') : projectKeys;
    if (keys) params.set('project', keys);
  }
  const res = await request.get(`${BASE_URL}/api/v1/user/watchlist?${params}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List watched items failed (${res.status()}): ${await res.text()}`);
  return await res.json();
}

// --- Namespaces ---

export interface NamespaceResponse {
  id: string;
  slug: string;
  display_name: string;
  icon: string;
  color: string;
  is_default: boolean;
  created_at: string;
  updated_at: string;
}

export async function createNamespace(
  request: APIRequestContext,
  token: string,
  slug: string,
  displayName: string,
): Promise<NamespaceResponse> {
  const res = await request.post(`${BASE_URL}/api/v1/namespaces`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { slug, display_name: displayName },
  });
  if (!res.ok()) throw new Error(`Create namespace failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listNamespaces(
  request: APIRequestContext,
  token: string,
): Promise<NamespaceResponse[]> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List namespaces failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function getNamespace(
  request: APIRequestContext,
  token: string,
  slug: string,
): Promise<NamespaceResponse> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/${slug}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Get namespace failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function updateNamespace(
  request: APIRequestContext,
  token: string,
  slug: string,
  data: { slug?: string; display_name?: string; icon?: string; color?: string },
): Promise<NamespaceResponse> {
  const res = await request.patch(`${BASE_URL}/api/v1/namespaces/${slug}`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Update namespace failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteNamespace(
  request: APIRequestContext,
  token: string,
  slug: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/namespaces/${slug}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Delete namespace failed (${res.status()}): ${await res.text()}`);
}

export async function addNamespaceMember(
  request: APIRequestContext,
  token: string,
  slug: string,
  userId: string,
  role: string,
): Promise<{ namespace_id: string; user_id: string; role: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/namespaces/${slug}/members`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { user_id: userId, role },
  });
  if (!res.ok()) throw new Error(`Add namespace member failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listNamespaceMembers(
  request: APIRequestContext,
  token: string,
  slug: string,
): Promise<{ user_id: string; email: string; display_name: string; role: string }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/${slug}/members`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List namespace members failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function updateNamespaceMemberRole(
  request: APIRequestContext,
  token: string,
  slug: string,
  userId: string,
  role: string,
): Promise<void> {
  const res = await request.put(`${BASE_URL}/api/v1/namespaces/${slug}/members/${userId}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { role },
  });
  if (!res.ok()) throw new Error(`Update namespace member role failed (${res.status()}): ${await res.text()}`);
}

export async function removeNamespaceMember(
  request: APIRequestContext,
  token: string,
  slug: string,
  userId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/namespaces/${slug}/members/${userId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Remove namespace member failed (${res.status()}): ${await res.text()}`);
}

export async function migrateProject(
  request: APIRequestContext,
  token: string,
  fromSlug: string,
  projectKey: string,
  targetNamespace: string,
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/namespaces/${fromSlug}/projects/${projectKey}/migrate`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { target_namespace: targetNamespace },
  });
  if (!res.ok()) throw new Error(`Migrate project failed (${res.status()}): ${await res.text()}`);
}

export async function enableNamespaces(
  request: APIRequestContext,
  adminToken: string,
): Promise<void> {
  await setSystemSetting(request, adminToken, 'namespaces_enabled', true);
}

export async function createNamespaceEmailInvite(
  request: APIRequestContext,
  token: string,
  slug: string,
  email: string,
  role: string,
): Promise<{ id: string; code: string; role: string; invitee_email?: string; max_uses: number; use_count: number }> {
  const res = await request.post(`${BASE_URL}/api/v1/namespaces/${slug}/invites`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { role, email },
  });
  if (!res.ok()) throw new Error(`Create namespace invite failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listNamespaceInvites(
  request: APIRequestContext,
  token: string,
  slug: string,
): Promise<Array<{ id: string; code: string; role: string; invitee_email?: string; max_uses: number; use_count: number }>> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/${slug}/invites`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List namespace invites failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data ?? [];
}

export async function deleteNamespaceInvite(
  request: APIRequestContext,
  token: string,
  slug: string,
  inviteId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/namespaces/${slug}/invites/${inviteId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Delete namespace invite failed (${res.status()}): ${await res.text()}`);
}

export async function getInviteInfo(
  request: APIRequestContext,
  code: string,
): Promise<{ type: 'project' | 'namespace'; role: string; expired: boolean; full: boolean; project_name?: string; project_key?: string; namespace_slug?: string; namespace_display_name?: string }> {
  const res = await request.get(`${BASE_URL}/api/v1/invites/${code}`);
  if (!res.ok()) throw new Error(`Get invite info failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function acceptInvite(
  request: APIRequestContext,
  token: string,
  code: string,
): Promise<{ type: 'project' | 'namespace'; namespace_slug?: string; namespace_display_name?: string; role_not_applied?: boolean; existing_role?: string; invite_role?: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/invites/${code}/accept`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Accept invite failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function disableNamespaces(
  request: APIRequestContext,
  adminToken: string,
): Promise<void> {
  await setSystemSetting(request, adminToken, 'namespaces_enabled', false);
}

// --- System API Keys ---

export async function createSystemAPIKey(
  request: APIRequestContext,
  adminToken: string,
  name: string,
  permissions: string[],
  expiresAt?: string,
) {
  const body: Record<string, unknown> = { name, permissions }
  if (expiresAt) body.expires_at = expiresAt
  const res = await request.post(`${BASE_URL}/api/v1/admin/api-keys`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: body,
  })
  if (!res.ok()) throw new Error(`createSystemAPIKey failed: ${res.status()}`)
  const json = await res.json()
  return json.data
}

export async function listSystemAPIKeys(
  request: APIRequestContext,
  adminToken: string,
) {
  const res = await request.get(`${BASE_URL}/api/v1/admin/api-keys`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  })
  if (!res.ok()) throw new Error(`listSystemAPIKeys failed: ${res.status()}`)
  const json = await res.json()
  return json.data
}

export async function renameSystemAPIKey(
  request: APIRequestContext,
  adminToken: string,
  keyId: string,
  name: string,
) {
  const res = await request.patch(`${BASE_URL}/api/v1/admin/api-keys/${keyId}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: { name },
  })
  if (!res.ok()) throw new Error(`renameSystemAPIKey failed: ${res.status()}`)
}

export async function deleteSystemAPIKey(
  request: APIRequestContext,
  adminToken: string,
  keyId: string,
) {
  const res = await request.delete(`${BASE_URL}/api/v1/admin/api-keys/${keyId}`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  })
  if (!res.ok()) throw new Error(`deleteSystemAPIKey failed: ${res.status()}`)
}

// --- Attachments ---

export async function uploadAttachment(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  filename: string,
  content: Buffer,
  contentType: string,
  comment?: string,
): Promise<{ id: string; filename: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/attachments`, {
    headers: { Authorization: `Bearer ${token}` },
    multipart: {
      file: { name: filename, mimeType: contentType, buffer: content },
      ...(comment ? { comment } : {}),
    },
  });
  if (!res.ok()) throw new Error(`Upload attachment failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

// --- Escalation Lists ---

export interface EscalationListInput {
  name: string;
  levels: { threshold_pct: number; user_ids: string[]; team_ids?: string[] }[];
}

export interface EscalationListResponse {
  id: string;
  name: string;
  levels: { id: string; threshold_pct: number; position: number; users: { id: string; display_name: string; email: string }[]; teams: { id: string; name: string; has_oncall: boolean }[] }[];
}

export async function createEscalationList(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  input: EscalationListInput,
): Promise<EscalationListResponse> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/escalation-lists`, {
    headers: { Authorization: `Bearer ${token}` },
    data: input,
  });
  if (!res.ok()) throw new Error(`Create escalation list failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listEscalationLists(
  request: APIRequestContext,
  token: string,
  projectKey: string,
): Promise<EscalationListResponse[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/escalation-lists`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List escalation lists failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteEscalationList(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  listId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/default/projects/${projectKey}/escalation-lists/${listId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok() && res.status() !== 404) {
    throw new Error(`Delete escalation list failed (${res.status()}): ${await res.text()}`);
  }
}

export async function setEscalationMapping(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  workItemType: string,
  escalationListId: string,
): Promise<void> {
  const res = await request.put(`${BASE_URL}/api/v1/default/projects/${projectKey}/escalation-lists/mappings/${workItemType}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { escalation_list_id: escalationListId },
  });
  if (!res.ok()) throw new Error(`Set escalation mapping failed (${res.status()}): ${await res.text()}`);
}

export async function deleteEscalationMapping(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  workItemType: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/default/projects/${projectKey}/escalation-lists/mappings/${workItemType}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok() && res.status() !== 404) {
    throw new Error(`Delete escalation mapping failed (${res.status()}): ${await res.text()}`);
  }
}

// --- SLA Targets ---

export interface SLATargetInput {
  status_name: string;
  priority: string;
  target_seconds: number;
  calendar_mode?: string;
}

export async function setSLATargets(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  workItemType: string,
  workflowId: string,
  targets: SLATargetInput[],
  namespaceSlug = 'default',
): Promise<void> {
  const res = await request.put(`${BASE_URL}/api/v1/${namespaceSlug}/projects/${projectKey}/sla-targets`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { work_item_type: workItemType, workflow_id: workflowId, targets },
  });
  if (!res.ok()) throw new Error(`Set SLA targets failed (${res.status()}): ${await res.text()}`);
}

export async function listWorkItems(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  params?: Record<string, string>,
): Promise<{ data: Array<{ id: string; display_id: string; item_number: number; title: string; sla_target_at: string | null; sla?: { remaining_seconds: number; status: string }; blocker_summary?: { open: number } }>; meta: { cursor: string; has_more: boolean; total: number } }> {
  const qs = params ? '?' + new URLSearchParams(params).toString() : '';
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/items${qs}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List work items failed (${res.status()}): ${await res.text()}`);
  return res.json();
}

export async function getAdminStats(
  request: APIRequestContext,
  adminToken: string,
): Promise<{ projects: number; namespaces: number; users: number; storage_bytes: number }> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/stats`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Get admin stats failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

// --- Queue helpers ---

export async function createQueue(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  data: { name: string; queue_type: string; is_public?: boolean },
): Promise<{ id: string; name: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/queues`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create queue failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

// --- Comment with visibility ---

export async function addCommentWithVisibility(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  body: string,
  visibility: string,
): Promise<{ id: string; visibility: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/comments`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { body, visibility },
  });
  if (!res.ok()) throw new Error(`Add comment failed (${res.status()}): ${await res.text()}`);
  const json = await res.json();
  return json.data;
}

export async function updateCommentWithVisibility(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  commentId: string,
  body: string,
  visibility: string,
): Promise<void> {
  const res = await request.patch(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/comments/${commentId}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { body, visibility },
  });
  if (!res.ok()) throw new Error(`Update comment failed (${res.status()}): ${await res.text()}`);
}

// --- Portal API helpers ---

export async function createPortalTicket(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  data: { title: string; description?: string; priority?: string },
): Promise<{ id: string; item_number: number; display_id: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/portal/default/projects/${projectKey}/tickets`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create portal ticket failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listPortalTickets(
  request: APIRequestContext,
  token: string,
  projectKey: string,
): Promise<{ items: { id: string; item_number: number; display_id: string; title: string }[] }> {
  const res = await request.get(`${BASE_URL}/api/v1/portal/default/projects/${projectKey}/tickets`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List portal tickets failed (${res.status()}): ${await res.text()}`);
  return await res.json();
}

export async function listPortalComments(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
): Promise<{ id: string; body: string; author_name: string }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/portal/default/projects/${projectKey}/tickets/${itemNumber}/comments`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List portal comments failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

// --- Teams ---

export async function createTeam(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  data: { name: string; description?: string },
): Promise<{ id: string; name: string; description: string | null }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create team failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listTeams(
  request: APIRequestContext,
  token: string,
  projectKey: string,
): Promise<{ id: string; name: string; description: string | null }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List teams failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function getTeam(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
): Promise<{ id: string; name: string; description: string | null }> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Get team failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function updateTeam(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
  data: { name?: string; description?: string | null },
): Promise<{ id: string; name: string; description: string | null }> {
  const res = await request.patch(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Update team failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteTeam(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Delete team failed (${res.status()}): ${await res.text()}`);
}

export async function listTeamMembers(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
): Promise<{ user_id: string; display_name: string; email: string }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/members`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List team members failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function addTeamMember(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
  userId: string,
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/members`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { user_id: userId },
  });
  if (!res.ok()) throw new Error(`Add team member failed (${res.status()}): ${await res.text()}`);
}

export async function removeTeamMember(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
  userId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/members/${userId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Remove team member failed (${res.status()}): ${await res.text()}`);
}

// --- Oncall Rotations ---

export async function createOncallRotation(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
  data: { period_days: number; rotation_time: string; timezone: string; start_date: string; member_ids: string[] },
): Promise<{ id: string; current_user_id: string | null; members: { user_id: string; position: number; display_name: string }[] }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/oncall`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create oncall rotation failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function getOncallRotation(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
): Promise<{ id: string; period_days: number; timezone: string; current_user_id: string | null; next_rotation_at: string | null; is_override: boolean; overrides: any[]; members: { user_id: string; position: number; display_name: string }[] }> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/oncall`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Get oncall rotation failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function updateOncallRotation(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
  data: { period_days?: number; rotation_time?: string; timezone?: string; member_ids?: string[] },
): Promise<{ id: string; period_days: number; members: { user_id: string; position: number; display_name: string }[] }> {
  const res = await request.patch(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/oncall`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Update oncall rotation failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteOncallRotation(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/oncall`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Delete oncall rotation failed (${res.status()}): ${await res.text()}`);
}

export async function getOncallHistory(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
  limit = 20,
  offset = 0,
): Promise<{ id: string; user_id: string; display_name: string; started_at: string; ended_at: string | null }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/oncall/history?limit=${limit}&offset=${offset}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Get oncall history failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function createOncallOverride(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
  data: { override_user_id: string; start_at: string; end_at: string; reason?: string },
): Promise<{ id: string; rotation_id: string; override_user_id: string; start_at: string; end_at: string; reason?: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/oncall/overrides`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create oncall override failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listOncallOverrides(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
): Promise<{ id: string; override_user_id: string; override_user_name: string; start_at: string; end_at: string; reason?: string }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/oncall/overrides`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List oncall overrides failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteOncallOverride(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
  overrideId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/oncall/overrides/${overrideId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Delete oncall override failed (${res.status()}): ${await res.text()}`);
}

export async function getOncallSchedule(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  teamId: string,
  start: string,
  end: string,
) {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/teams/${teamId}/oncall?start=${start}&end=${end}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Get oncall schedule failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function uploadPortalAttachment(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  filename: string,
  content: Buffer,
  contentType: string,
): Promise<{ id: string; filename: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/portal/default/projects/${projectKey}/tickets/${itemNumber}/attachments`, {
    headers: { Authorization: `Bearer ${token}` },
    multipart: {
      file: { name: filename, mimeType: contentType, buffer: content },
    },
  });
  if (!res.ok()) throw new Error(`Upload portal attachment failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

/** Delete an attachment through the portal API and return the response status, without throwing on failure. */
export async function deletePortalAttachment(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  attachmentId: string,
): Promise<number> {
  const res = await request.delete(`${BASE_URL}/api/v1/portal/default/projects/${projectKey}/tickets/${itemNumber}/attachments/${attachmentId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  return res.status();
}

// --- Project list & delete ---

export async function listProjects(
  request: APIRequestContext,
  token: string,
  namespace = 'default',
): Promise<{ key: string; name: string; member_role?: string; member_count: number; open_count: number; in_progress_count: number }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/${namespace}/projects`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List projects failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteProject(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  namespace = 'default',
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Delete project failed (${res.status()}): ${await res.text()}`);
}

export async function getMe(
  request: APIRequestContext,
  token: string,
): Promise<{ id: string; email: string; global_role: string; portal_projects?: { project_key: string; namespace?: string }[]; total_project_count?: number; namespace_member_count?: number }> {
  const res = await request.get(`${BASE_URL}/api/v1/auth/me`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Get me failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function addMemberInNamespace(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  userId: string,
  role: string,
  namespace: string,
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/members`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { user_id: userId, role },
  });
  if (!res.ok()) throw new Error(`Add member in namespace failed (${res.status()}): ${await res.text()}`);
}

export async function removeMemberInNamespace(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  userId: string,
  namespace: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/members/${userId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Remove member in namespace failed (${res.status()}): ${await res.text()}`);
}

// --- Source repositories ---

export interface SourceRepoResponse {
  id: string;
  name: string;
  url: string;
  provider: string;
  sync_status: string;
  loom_workspace?: string | null;
  code_intelligence?: boolean;
  code_graph?: boolean;
}

type RepositoryUpdate = {
  name?: string;
  token?: string;
  loom_workspace?: string | null;
  code_intelligence?: boolean;
  code_graph?: boolean;
};

export async function createNamespaceRepository(
  request: APIRequestContext,
  token: string,
  slug: string,
  data: { url: string; name?: string; token?: string },
): Promise<SourceRepoResponse> {
  const res = await request.post(`${BASE_URL}/api/v1/namespaces/${slug}/repositories`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create repository failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteNamespaceRepository(
  request: APIRequestContext,
  token: string,
  slug: string,
  repoId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/namespaces/${slug}/repositories/${repoId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok() && res.status() !== 404) throw new Error(`Delete repository failed (${res.status()}): ${await res.text()}`);
}

export async function updateNamespaceRepository(
  request: APIRequestContext,
  token: string,
  slug: string,
  repoId: string,
  data: RepositoryUpdate,
): Promise<SourceRepoResponse> {
  const res = await request.patch(`${BASE_URL}/api/v1/namespaces/${slug}/repositories/${repoId}`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Update repository failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

/** A repository's loom state (GET .../repositories/{id}/loom): its workspace, what that is cloned from, and the set-up. */
export interface RepositoryLoomState {
  workspace: string | null;
  origin: 'weaver' | 'github' | 'other_copy' | 'none' | 'unknown' | null;
  setup: { state: 'pending' | 'cloning' | 'failed' | null; error: string | null; detail: string | null; at: string | null };
  warning: string;
}

export async function getRepositoryLoomState(
  request: APIRequestContext,
  token: string,
  slug: string,
  repoId: string,
): Promise<RepositoryLoomState> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/${slug}/repositories/${repoId}/loom`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Read repository loom state failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

/** Like updateNamespaceRepository, but returns the status and error key instead of throwing, for tests of a refusal. */
export async function tryUpdateNamespaceRepository(
  request: APIRequestContext,
  token: string,
  slug: string,
  repoId: string,
  data: RepositoryUpdate,
): Promise<{ status: number; errorKey: string | undefined }> {
  const res = await request.patch(`${BASE_URL}/api/v1/namespaces/${slug}/repositories/${repoId}`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  const body = await res.json().catch(() => ({}));
  return { status: res.status(), errorKey: body.error?.error_key };
}

export async function assignProjectRepository(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  repoId: string,
  namespace = 'default',
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/repositories`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { repository_id: repoId },
  });
  if (!res.ok()) throw new Error(`Assign repository failed (${res.status()}): ${await res.text()}`);
}

export async function unassignProjectRepository(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  repoId: string,
  namespace = 'default',
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/repositories/${repoId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Unassign repository failed (${res.status()}): ${await res.text()}`);
}

/** Links a copied GitHub issue to a work item. */
export async function linkItemIssue(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  repoId: string,
  number: number,
  namespace = 'default',
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/issues`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { repository_id: repoId, number },
  });
  if (!res.ok()) throw new Error(`Link issue failed (${res.status()}): ${await res.text()}`);
}

export async function listItemIssues(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  namespace = 'default',
): Promise<{ number: number; title: string | null; assigned: boolean; repository: { id: string } }[]> {
  const res = await request.get(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/issues`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List item issues failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

/** The mirror status of a repository in the default namespace, read as a namespace admin with `token`. */
export async function mirrorStatus(request: APIRequestContext, token: string, id: string): Promise<string> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/default/repositories`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  const body = await res.json();
  return body.data.find((r: { id: string }) => r.id === id).mirror.status;
}

/** A GET of one of a repository's code routes (`route` is the path after the repository, with its query), unchecked. */
export function codeGet(request: APIRequestContext, token: string, repoId: string, route: string): Promise<APIResponse> {
  return request.get(`${BASE_URL}/api/v1/repositories/${repoId}/${route}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
}

/** A node in an answer of the code graph routes; `group` and `comment` only where the route sends them. */
export interface CodeGraphNode {
  id: string;
  name: string;
  path: string;
  line: number;
  kind: 'file' | 'function' | 'definition';
  links: number;
  comment?: string;
  group?: { id: string; name: string; place: string };
}

/**
 * The `data` of a repository's code graph route (`route` is the path after the repository, with its query, from
 * `graph` on). Throws when the answer is not a 200.
 */
export async function codeGraphData<T>(request: APIRequestContext, token: string, repoId: string, route: string): Promise<T> {
  const res = await codeGet(request, token, repoId, route);
  if (res.status() !== 200) throw new Error(`GET ${route} failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

const GITHUB_STUB_URL = process.env.GITHUB_STUB_URL || 'http://localhost:8090';

/** Creates an API key for the user (POST /user/api-keys) and returns the key itself, shown only once. */
export async function createUserAPIKey(request: APIRequestContext, token: string, name: string): Promise<string> {
  const res = await request.post(`${BASE_URL}/api/v1/user/api-keys`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { name },
  });
  if (res.status() !== 201) throw new Error(`Create API key failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data.key;
}

/** The refs of the GitHub stand-in's copy of weaver-e2e/<name> (a `send-` repository): { refname: commit }. */
export async function getGitHubStubRefs(request: APIRequestContext, name: string): Promise<Record<string, string>> {
  const res = await request.get(`${GITHUB_STUB_URL}/__stub/git/weaver-e2e/${name}/refs`);
  if (!res.ok()) throw new Error(`GitHub stub refs of ${name} failed (${res.status()}): ${await res.text()}`);
  return res.json();
}

// --- GitHub CI (/api/v1/ci-runs) ---

export interface CIRepoE2E {
  id: string;
  name: string;
  full_name: string | null;
  default_branch: string | null;
  namespace_slug: string;
  namespace_name: string;
}

export interface CIRunE2E {
  repository: CIRepoE2E;
  run_id: number;
  name: string;
  title: string;
  run_number: number;
  event: string;
  status: string;
  conclusion: string | null;
  state: string;
  head_branch: string | null;
  head_sha: string;
  failed_jobs: string[];
  jobs_read: boolean;
}

export interface CIJobE2E {
  job_id: number;
  name: string;
  state: string;
  steps: { number: number; name: string; state: string }[];
  log: { state: string; excerpt: string | null; truncated: boolean };
}

export interface CISummaryE2E {
  repositories: {
    repository: CIRepoE2E;
    sync: { status: string; error: string | null; caught_up: boolean; anonymous: boolean; active: boolean };
    gate: CIRunE2E[];
  }[];
  sync_enabled: boolean;
}

/** Scope and filter params of the ci-runs routes: namespace, project (`<ns>/<KEY>`), repository, branch, state, run_id. */
export type CIParams = Record<string, string>;

const ciQuery = (params: CIParams) => {
  const q = new URLSearchParams(params).toString();
  return q ? `?${q}` : '';
};

/**
 * A ci-runs answer's JSON body. The API answers a refusal in JSON too, so a body that is not JSON (a proxy's error
 * page, an empty 502) throws with the status and the body, instead of leaving the caller an undefined `data`.
 */
async function ciJSON(res: APIResponse, route: string): Promise<{ data?: any; meta?: any }> {
  const text = await res.text();
  try {
    return JSON.parse(text);
  } catch {
    throw new Error(`GET ${route} answered ${res.status()} with a body that is not JSON: ${text.slice(0, 500)}`);
  }
}

/** GET /ci-runs/summary; the status as well, for a test of a refusal. */
export async function getCISummary(
  request: APIRequestContext,
  token: string,
  params: CIParams,
): Promise<{ status: number; data: CISummaryE2E }> {
  const res = await request.get(`${BASE_URL}/api/v1/ci-runs/summary${ciQuery(params)}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  const body = await ciJSON(res, '/ci-runs/summary');
  return { status: res.status(), data: body.data };
}

/** GET /ci-runs; the status as well, for a test of a refusal. */
export async function listCIRuns(
  request: APIRequestContext,
  token: string,
  params: CIParams,
): Promise<{ status: number; data: CIRunE2E[]; meta: { cursor: string; has_more: boolean } }> {
  const res = await request.get(`${BASE_URL}/api/v1/ci-runs${ciQuery(params)}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  const body = await ciJSON(res, '/ci-runs');
  return { status: res.status(), data: body.data, meta: body.meta };
}

/** GET /ci-runs/{repoId}/{runId}; the status as well, for a test of a 404. */
export async function getCIRun(
  request: APIRequestContext,
  token: string,
  repoId: string,
  runId: number | string,
): Promise<{ status: number; data: CIRunE2E & { jobs: CIJobE2E[] } }> {
  const res = await request.get(`${BASE_URL}/api/v1/ci-runs/${repoId}/${runId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  const body = await ciJSON(res, `/ci-runs/${repoId}/${runId}`);
  return { status: res.status(), data: body.data };
}

/**
 * Registers weaver-e2e/ci-<8 hex> in the namespace with a repository token (the stub serves its Actions fixtures,
 * and its job logs only with a credential), assigns it to the project, and waits up to 30 s until the summary,
 * read as `token` (a member of the project), shows its default branch and a sync that is `ok` and caught up:
 * runs, jobs and the failed job's log copied. Then runs `fn`, and deletes the repository in `finally`: a failed
 * delete fails the test when `fn` passed, and is logged when `fn` failed, so `fn`'s error is the one reported.
 * `adminToken` registers and deletes the repository; `token` assigns it, so it must be the project's owner or admin.
 */
export async function withSyncedCI(
  request: APIRequestContext,
  adminToken: string,
  token: string,
  projectKey: string,
  fn: (repo: { id: string; name: string }) => Promise<void>,
  namespace = 'default',
): Promise<void> {
  const name = `ci-${randomUUID().slice(0, 8)}`;
  const repo = await createNamespaceRepository(request, adminToken, namespace, {
    url: `weaver-e2e/${name}`,
    name,
    token: 'ghp_e2e_ci_repository_token',
  });
  let failed = false;
  try {
    await assignProjectRepository(request, token, projectKey, repo.id, namespace);
    const deadline = Date.now() + 30000;
    let last = 'no summary yet';
    for (;;) {
      const { status, data } = await getCISummary(request, token, { project: `${namespace}/${projectKey}` });
      const r = data?.repositories?.find((x) => x.repository.id === repo.id);
      last = r ? JSON.stringify({ default_branch: r.repository.default_branch, sync: r.sync }) : `summary ${status}, repository absent`;
      if (r && r.repository.default_branch && r.sync.status === 'ok' && r.sync.caught_up) break;
      if (Date.now() > deadline) throw new Error(`CI sync of ${name} did not catch up in 30 s: ${last}`);
      await new Promise((resolve) => setTimeout(resolve, 500));
    }
    await fn({ id: repo.id, name });
  } catch (err) {
    failed = true;
    throw err;
  } finally {
    // A clean-up that throws in `finally` would replace the test's own error, so after a failure it is logged.
    try {
      await deleteNamespaceRepository(request, adminToken, namespace, repo.id);
    } catch (cleanupErr) {
      if (!failed) throw cleanupErr;
      console.error(`withSyncedCI: deleting ${name} failed after the test had failed: ${cleanupErr}`);
    }
  }
}

/**
 * Sets (or, with null, clears) the project's home repository. Returns the status and error key instead of
 * throwing, so a test can assert both a success and a refusal.
 */
export async function setProjectHomeRepository(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  repoId: string | null,
  namespace = 'default',
): Promise<{ status: number; errorKey?: string }> {
  const res = await request.put(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/home-repository`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { source_repository_id: repoId },
  });
  const body = await res.json().catch(() => ({}));
  return { status: res.status(), errorKey: body.error?.error_key };
}

export async function listWorkItemRepositories(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  namespace = 'default',
): Promise<(SourceRepoResponse & { assigned: boolean })[]> {
  const res = await request.get(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/repositories`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List item repositories failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function listNamespaceRepositories(
  request: APIRequestContext,
  token: string,
  slug: string,
): Promise<SourceRepoResponse[]> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/${slug}/repositories?include_archived=true`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List repositories failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data ?? [];
}

// --- GitHub App ---

export interface GitHubInstallationResponse {
  id: string;
  installation_id: number;
  account_login: string;
  status: string;
}

export interface GitHubAppResponse {
  configured: boolean;
  install_url: string;
  installations: (GitHubInstallationResponse & { namespaces: { slug: string; name: string }[] })[];
}

export async function getGitHubApp(request: APIRequestContext, token: string): Promise<GitHubAppResponse> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/github-app`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Get GitHub App failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

export async function reconcileGitHubApp(request: APIRequestContext, token: string): Promise<GitHubAppResponse> {
  const res = await request.post(`${BASE_URL}/api/v1/admin/github-app/installations/reconcile`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Reconcile GitHub App failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

export async function grantGitHubInstallation(
  request: APIRequestContext,
  token: string,
  installationId: string,
  slug: string,
): Promise<void> {
  const res = await request.put(`${BASE_URL}/api/v1/admin/github-app/installations/${installationId}/namespaces/${slug}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Grant installation failed (${res.status()}): ${await res.text()}`);
}

export async function revokeGitHubInstallation(
  request: APIRequestContext,
  token: string,
  installationId: string,
  slug: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/admin/github-app/installations/${installationId}/namespaces/${slug}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Revoke installation failed (${res.status()}): ${await res.text()}`);
}

export async function listNamespaceGitHubInstallations(
  request: APIRequestContext,
  token: string,
  slug: string,
): Promise<GitHubInstallationResponse[]> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/${slug}/github-installations`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List namespace installations failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data ?? [];
}

// --- Sub-items ---

export interface SubItemSummary {
  total: number;
  completed: number;
}

export interface SubItemDetail {
  id: string;
  project_id: string;
  project_key: string;
  item_number: number;
  display_id: string;
  type: string;
  title: string;
  status: string;
  status_category: string;
  priority: string;
  assignee_id?: string | null;
  assignee_display_name?: string | null;
  position: number;
  sub_item_summary?: SubItemSummary | null;
}

export interface SubItemListResponse {
  data: SubItemDetail[];
  meta: SubItemSummary;
}

export async function listSubItems(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  namespace = 'default',
): Promise<SubItemListResponse> {
  const res = await request.get(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/sub-items`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List sub-items failed (${res.status()}): ${await res.text()}`);
  return await res.json();
}

export async function createSubItem(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  data: { title: string; type?: string; project_key?: string; priority?: string; description?: string; assignee_id?: string },
  namespace = 'default',
): Promise<SubItemDetail> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/sub-items`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create sub-item failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function linkSubItem(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  data: { child_display_id: string; replace_parent?: boolean },
  namespace = 'default',
): Promise<SubItemDetail> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/sub-items`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Link sub-item failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export interface AssistantSkillInput {
  name: string;
  description: string;
  body: string;
}

/** Creates an assistant skill. `path` is relative to `/api/v1` and starts with `/`, e.g. `/default/projects/KEY/assistant-skills`. */
export async function createAssistantSkill(
  request: APIRequestContext,
  token: string,
  path: string,
  input: AssistantSkillInput,
): Promise<{ id: string; name: string; description: string; body: string; version: number }> {
  const res = await request.post(`${BASE_URL}/api/v1${path}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: input,
  });
  if (!res.ok()) throw new Error(`Create assistant skill failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteAssistantSkill(request: APIRequestContext, token: string, id: string): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/assistant-skills/${id}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Delete assistant skill failed (${res.status()}): ${await res.text()}`);
}

/** Lists the assistant skills of one scope. `path` is as for createAssistantSkill, e.g. `/admin/assistant-skills` or `/user/assistant-skills`. */
export async function listAssistantSkills(
  request: APIRequestContext,
  token: string,
  path: string,
): Promise<{ id: string; name: string }[]> {
  const res = await request.get(`${BASE_URL}/api/v1${path}`, { headers: { Authorization: `Bearer ${token}` } });
  if (!res.ok()) throw new Error(`List assistant skills failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export interface AssistantAgentInput {
  key: string;
  name: string;
  description: string;
  icon: string;
  instructions: string;
  tool_set: string;
  unattended_rule?: string;
  model?: string;
  effort?: string;
  /** Where the agent runs: 'chat' (the default) or 'session', a loom session's agent. */
  place?: 'chat' | 'session';
  /** A session agent's loom account; unset takes the workspace's. */
  account?: string;
  /** A session agent's loom permission mode; unset takes the workspace's. */
  permission_mode?: string;
}

/** Creates an assistant agent through the admin API (POST /admin/assistant-agents). */
export async function createAssistantAgent(
  request: APIRequestContext,
  token: string,
  body: AssistantAgentInput,
): Promise<{ key: string; name: string; icon: string }> {
  const res = await request.post(`${BASE_URL}/api/v1/admin/assistant-agents`, {
    headers: { Authorization: `Bearer ${token}` },
    data: body,
  });
  if (!res.ok()) throw new Error(`Create assistant agent failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

/** Changes the assistant agent `key` (PATCH /admin/assistant-agents/:key); only the fields in `patch` change. */
export async function updateAssistantAgent(
  request: APIRequestContext,
  token: string,
  key: string,
  patch: Partial<AssistantAgentInput>,
): Promise<void> {
  const res = await request.patch(`${BASE_URL}/api/v1/admin/assistant-agents/${encodeURIComponent(key)}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: patch,
  });
  if (!res.ok()) throw new Error(`Update assistant agent failed (${res.status()}): ${await res.text()}`);
}

/** Deletes the assistant agent `key`, closing its chats; one that is already gone is not an error. */
export async function deleteAssistantAgent(request: APIRequestContext, token: string, key: string): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/admin/assistant-agents/${encodeURIComponent(key)}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok() && res.status() !== 404) throw new Error(`Delete assistant agent failed (${res.status()}): ${await res.text()}`);
}

/**
 * Deletes every action naming the agent in the workflows whose name starts with `workflowNamePrefix`, then
 * the agent: the API refuses to delete an agent an action names (409), so a run that died with an action
 * saved leaves an agent no later run can delete. Scanning only a spec's own workflows keeps it cheap.
 */
export async function deleteAssistantAgentAndItsActions(
  request: APIRequestContext,
  token: string,
  key: string,
  workflowNamePrefix: string,
): Promise<void> {
  for (const listed of await listWorkflows(request, token)) {
    if (!listed.name.startsWith(workflowNamePrefix)) continue;
    const workflow = await getWorkflow(request, token, listed.id);
    for (const transition of workflow.transitions) {
      for (const action of await listTransitionActions(request, token, workflow.id, transition.id)) {
        if (action.agent === key) await deleteTransitionAction(request, token, workflow.id, transition.id, action.id);
      }
    }
  }
  await deleteAssistantAgent(request, token, key);
}

/** One assistant agent as the admin API reads it (GET /admin/assistant-agents/{key}). */
export interface AssistantAgentDetail {
  key: string;
  name: string;
  description: string;
  icon: string;
  builtin: boolean;
  tool_set: string;
  unattended_rule: string;
  model: string | null;
  effort: string | null;
  /** 'chat' or 'session'. */
  place: string;
  /** A session agent's loom account and permission mode; null where it sets none. */
  account: string | null;
  permission_mode: string | null;
  instructions: string;
  instructions_default: boolean;
  default_instructions?: string;
}

/** Reads the assistant agent `key`; null when there is none (404). */
export async function getAssistantAgent(
  request: APIRequestContext,
  token: string,
  key: string,
): Promise<AssistantAgentDetail | null> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/assistant-agents/${encodeURIComponent(key)}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (res.status() === 404) return null;
  if (!res.ok()) throw new Error(`Get assistant agent failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

/** Drops a built-in agent's edited instructions (POST /admin/assistant-agents/{key}/reset-instructions). */
export async function resetAssistantAgentInstructions(request: APIRequestContext, token: string, key: string): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/admin/assistant-agents/${encodeURIComponent(key)}/reset-instructions`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Reset assistant agent instructions failed (${res.status()}): ${await res.text()}`);
}

// --- Labels ---

export interface LabelInputE2E {
  name: string;
  color: string;
  description?: string;
}

async function postLabel(request: APIRequestContext, token: string, path: string, data: LabelInputE2E): Promise<{ id: string; name: string }> {
  const res = await request.post(`${BASE_URL}/api/v1${path}`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create label failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function createGlobalLabel(request: APIRequestContext, token: string, data: LabelInputE2E) {
  return postLabel(request, token, '/admin/labels', data);
}

export async function createNamespaceLabel(request: APIRequestContext, token: string, slug: string, data: LabelInputE2E) {
  return postLabel(request, token, `/namespaces/${slug}/labels`, data);
}

export async function createRepositoryLabel(request: APIRequestContext, token: string, slug: string, repoId: string, data: LabelInputE2E) {
  return postLabel(request, token, `/namespaces/${slug}/repositories/${repoId}/labels`, data);
}

export async function createProjectLabel(request: APIRequestContext, token: string, projectKey: string, data: LabelInputE2E, namespace = 'default') {
  return postLabel(request, token, `/${namespace}/projects/${projectKey}/labels`, data);
}

/** Deletes a label of any scope; a label already gone is not an error. */
export async function deleteLabel(request: APIRequestContext, token: string, labelId: string): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/labels/${labelId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok() && res.status() !== 404) throw new Error(`Delete label failed (${res.status()}): ${await res.text()}`);
}

/** Adds and removes labels (ids or names) on an item. Returns the status and body so a spec can assert a refusal. */
export async function changeItemLabels(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  change: { add?: string[]; remove?: string[] },
  namespace = 'default',
): Promise<{ status: number; body: unknown }> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/labels`, {
    headers: { Authorization: `Bearer ${token}` },
    data: change,
  });
  return { status: res.status(), body: await res.json().catch(() => null) };
}

export async function linkItemRepository(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  repoId: string,
  namespace = 'default',
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/repositories`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { repository_id: repoId },
  });
  if (!res.ok()) throw new Error(`Link repository failed (${res.status()}): ${await res.text()}`);
}

// --- Agent environment variables ---

/** Creates a variable at `path`, the owner's route below /api/v1 (e.g. `/namespaces/x/agent-env`). */
export async function createAgentEnvVar(
  request: APIRequestContext,
  token: string,
  path: string,
  data: { name: string; value: string; secret: boolean },
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1${path}`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create agent env variable failed (${res.status()}): ${await res.text()}`);
}

/** Deletes the variable `name` at `path`; one that is already gone is not an error. */
export async function deleteAgentEnvVar(
  request: APIRequestContext,
  token: string,
  path: string,
  name: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1${path}/${encodeURIComponent(name)}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok() && res.status() !== 404) throw new Error(`Delete agent env variable failed (${res.status()}): ${await res.text()}`);
}

/** Replaces the default variable names of a repository. */
export async function setAgentEnvDefaults(
  request: APIRequestContext,
  token: string,
  slug: string,
  repoId: string,
  names: string[],
): Promise<void> {
  const res = await request.put(`${BASE_URL}/api/v1/namespaces/${slug}/repositories/${repoId}/agent-env-defaults`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { names },
  });
  if (!res.ok()) throw new Error(`Set agent env defaults failed (${res.status()}): ${await res.text()}`);
}

// --- Server activity log ---

export interface ServerLogPageResponse {
  data: any[];
  meta: { cursor: string; has_more: boolean };
}

/** One page of the system log (`GET /admin/logs`); `params` are the API's query names (`q`, `request_id`, `method`, ...). */
export async function listServerLogs(
  request: APIRequestContext,
  adminToken: string,
  params: Record<string, string> = {},
): Promise<ServerLogPageResponse> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/logs`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    params,
  });
  if (!res.ok()) throw new Error(`List server logs failed (${res.status()}): ${await res.text()}`);
  return res.json();
}

/** One page of a namespace's log (`GET /namespaces/{slug}/logs`); a plain member gets a 403. */
export async function listNamespaceServerLogs(
  request: APIRequestContext,
  token: string,
  slug: string,
  params: Record<string, string> = {},
): Promise<ServerLogPageResponse> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/${slug}/logs`, {
    headers: { Authorization: `Bearer ${token}` },
    params,
  });
  if (!res.ok()) throw new Error(`List namespace server logs failed (${res.status()}): ${await res.text()}`);
  return res.json();
}

/** The retention in effect: the saved values, else the defaults (30 days, 1024 MB). */
export async function getServerLogRetention(
  request: APIRequestContext,
  adminToken: string,
): Promise<{ max_age_days: number; max_size_mb: number }> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/settings/server_log_retention`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Get server log retention failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function setServerLogRetention(
  request: APIRequestContext,
  adminToken: string,
  v: { max_age_days: number; max_size_mb: number },
): Promise<void> {
  const res = await request.put(`${BASE_URL}/api/v1/admin/settings/server_log_retention`, {
    headers: { Authorization: `Bearer ${adminToken}` },
    data: v,
  });
  if (!res.ok()) throw new Error(`Set server log retention failed (${res.status()}): ${await res.text()}`);
}

/** Back to the defaults. */
export async function deleteServerLogRetention(
  request: APIRequestContext,
  adminToken: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/admin/settings/server_log_retention`, {
    headers: { Authorization: `Bearer ${adminToken}` },
  });
  if (!res.ok()) throw new Error(`Delete server log retention failed (${res.status()}): ${await res.text()}`);
}
