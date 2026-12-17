import type { RepoLoomState } from '@/api/repositories'

export type RepoLoomAction = 'move_to_weaver' | 'move_to_github' | 'set_up' | 'try_again' | null

export interface RepoLoomView {
  /** i18n key of the state line, and its params. */
  line: string
  params?: Record<string, string>
  /** i18n key of a second, quieter line; undefined for none. */
  hint?: string
  action: RepoLoomAction
}

/** What the repository dialog's Loom panel shows for a repository's loom state, and the one action it offers. */
export function repoLoomView(state: RepoLoomState, t: (key: string) => string): RepoLoomView {
  if (state.workspace !== null) {
    switch (state.origin) {
      case 'github':
        return { line: 'repositories.loom.originGitHub', action: 'move_to_weaver' }
      case 'weaver':
        return { line: 'repositories.loom.originWeaver', hint: 'repositories.loom.originWeaverHint', action: 'move_to_github' }
      case 'other_copy':
        return { line: 'repositories.loom.originOtherCopy', action: null }
      case 'none':
        return { line: 'repositories.loom.originNone', action: null }
      default:
        // 'unknown', or an answer that names no origin.
        return { line: 'repositories.loom.originUnknown', action: null }
    }
  }
  switch (state.setup.state) {
    case 'pending':
      return { line: 'repositories.loom.setupPending', action: null }
    case 'cloning':
      return { line: 'repositories.loom.setupCloning', action: null }
    case 'failed': {
      const reason = state.setup.detail || (state.setup.error ? t(`errors.${state.setup.error}`) : '')
      return { line: 'repositories.loom.setupFailed', params: { reason }, action: 'try_again' }
    }
    default:
      return { line: 'repositories.loom.noWorkspace', action: 'set_up' }
  }
}

/**
 * The workspace select's next value: the state's workspace when it differs
 * from what the form holds and the user has not changed the select, so a
 * dialog left open while loom's clone finishes does not save the stale empty
 * value over the workspace the worker set.
 */
export function followWorkspace(formValue: string, openedWith: string, stateWorkspace: string | null): string {
  if (stateWorkspace !== null && stateWorkspace !== formValue && formValue === openedWith) return stateWorkspace
  return formValue
}

/**
 * The state the panel may show and hand to the form: only data the API gave
 * after the panel mounted, from a read that did not fail. The query's cache
 * outlives the dialog, so on a reopen it still holds an older answer (the
 * workspace before a save, or before a clone finished), which would flip the
 * select back to a value the user had changed or cleared. A failed read keeps
 * that older data in the cache and still counts as fetched after mount, so it
 * is refused too; a later successful read (the poll, or a mutation's answer)
 * clears the failure and is used.
 */
export function freshLoomState(
  state: RepoLoomState | undefined,
  fetchedAfterMount: boolean,
  failed: boolean,
): RepoLoomState | undefined {
  return fetchedAfterMount && !failed ? state : undefined
}
