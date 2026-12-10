// Wire types of the label API. Kept free of `./client` so pure modules (and their tests) can import them.

export type LabelScope = 'global' | 'namespace' | 'project' | 'repository'

/** A label as it rides on a work item (`label_details`). */
export interface ItemLabel {
  id: string
  name: string
  color: string
  description: string
  scope: LabelScope
  repository_id?: string
  repository_name?: string
}

/** A label record, as the label collections return it. */
export interface Label extends ItemLabel {
  namespace?: string
  project_key?: string
  item_count: number
  can_manage: boolean
  created_at: string
  updated_at: string
}

/** Where a label collection lives: one of the four scopes. */
export type LabelScopeRef =
  | { scope: 'global' }
  | { scope: 'namespace'; namespace: string }
  | { scope: 'repository'; namespace: string; repositoryId: string }
  | { scope: 'project'; namespace?: string; projectKey: string }

export interface LabelInput {
  name: string
  color: string
  description: string
}

/** Labels (IDs or names) to attach to and detach from one item. */
export interface LabelChange {
  add?: string[]
  remove?: string[]
}
