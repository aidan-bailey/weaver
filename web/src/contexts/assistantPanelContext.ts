import { createContext } from 'react'

export interface AssistantPageExtras {
  savedSearchId?: string | null
}

export interface AssistantContextValue {
  open: boolean
  setOpen: (v: boolean) => void
  toggle: () => void
  available: boolean
  extras: AssistantPageExtras
  setExtras: (e: AssistantPageExtras) => void
}

/** The assistant panel's state; provided by AssistantProvider. */
export const AssistantContext = createContext<AssistantContextValue | null>(null)
