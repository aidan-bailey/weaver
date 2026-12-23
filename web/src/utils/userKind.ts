// What tells an agent's user from a person in the web app, and the rules that follow from it.
// No import of the API client, so Vitest can load it and the API types can use it.

export type UserKind = 'person' | 'agent'

/** A user as a response marks one. `agent_icon` is the agent's icon name, absent for a person. */
export interface MarkedUser {
  kind?: UserKind
  agent_icon?: string
}

export function isAgent(u?: MarkedUser | null): boolean {
  return u?.kind === 'agent'
}

/** The users a picker of a person offers: every one but the agents, in order. */
export function pickablePeople<T extends MarkedUser>(users: T[]): T[] {
  return users.filter((u) => !isAgent(u))
}

/** The project role to add a user with: an agent can only be a member. */
export function memberRoleFor(u: MarkedUser, chosen: string): string {
  return isAgent(u) ? 'member' : chosen
}

/** Whether a disabled user can be enabled: the API refuses an agent whose agent was deleted. */
export function canEnable(u: MarkedUser & { agent_deleted?: boolean }): boolean {
  return !(isAgent(u) && u.agent_deleted)
}
