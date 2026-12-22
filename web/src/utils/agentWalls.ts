// A project's "agents need a person to" switches: which there are, and the change that flips one.
// No import of the API client, so Vitest can load it and the API types can use it.

export type AgentWallKey = 'merge' | 'push' | 'done' | 'delete'

/** The switches as a project carries them: true where an agent needs a person for the act. */
export type AgentWalls = Record<AgentWallKey, boolean>

/** The switches in the order the screen shows them. */
export const AGENT_WALL_KEYS: AgentWallKey[] = ['merge', 'push', 'done', 'delete']

/** Whether a switch is on. A missing value is on, the default. */
export function wallOn(walls: AgentWalls | undefined, key: AgentWallKey): boolean {
  return walls?.[key] ?? true
}

/** The project change that sets one switch and leaves the others as they are. */
export function wallPatch(key: AgentWallKey, on: boolean): { agent_walls: Partial<AgentWalls> } {
  return { agent_walls: { [key]: on } }
}
