import { api } from './client'
import type {
  TransitionAction,
  TransitionActionInput,
  TransitionActionOptions,
  TransitionActionPatch,
} from './transitionActionTypes'

export type {
  TransitionActionType,
  SessionPolicy,
  ContextField,
  TransitionAction,
  TransitionActionInput,
  TransitionActionPatch,
  TransitionActionAgentOption,
  TransitionActionOptions,
} from './transitionActionTypes'

interface DataResponse<T> {
  data: T
}

function actionsPath(workflowId: string, transitionId: string) {
  return `/admin/workflows/${workflowId}/transitions/${transitionId}/actions`
}

export async function getTransitionActionOptions() {
  const res = await api.get<DataResponse<TransitionActionOptions>>('/admin/workflows/transition-action-options')
  return res.data.data
}

export async function listTransitionActions(workflowId: string, transitionId: string) {
  const res = await api.get<DataResponse<TransitionAction[]>>(actionsPath(workflowId, transitionId))
  return res.data.data
}

export async function createTransitionAction(
  workflowId: string,
  transitionId: string,
  input: TransitionActionInput,
) {
  const res = await api.post<DataResponse<TransitionAction>>(actionsPath(workflowId, transitionId), input)
  return res.data.data
}

export async function updateTransitionAction(
  workflowId: string,
  transitionId: string,
  actionId: string,
  patch: TransitionActionPatch,
) {
  const res = await api.patch<DataResponse<TransitionAction>>(
    `${actionsPath(workflowId, transitionId)}/${actionId}`,
    patch,
  )
  return res.data.data
}

export async function deleteTransitionAction(workflowId: string, transitionId: string, actionId: string) {
  await api.delete(`${actionsPath(workflowId, transitionId)}/${actionId}`)
}

export async function reorderTransitionActions(
  workflowId: string,
  transitionId: string,
  actionIds: string[],
) {
  const res = await api.put<DataResponse<TransitionAction[]>>(`${actionsPath(workflowId, transitionId)}/order`, {
    action_ids: actionIds,
  })
  return res.data.data
}
