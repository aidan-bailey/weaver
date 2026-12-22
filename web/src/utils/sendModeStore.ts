// The send mode chosen since the page loaded. It lives outside React so that every message box shares it: the
// saved preference is refetched only after its save succeeds, and several boxes may be on screen.
import type { ChatSendMode } from './sendMode'

let chosen: ChatSendMode | null = null
const listeners = new Set<() => void>()

function update(next: ChatSendMode | null): void {
  chosen = next
  listeners.forEach((listener) => listener())
}

/** The mode chosen here, null when none was. */
export function getChosenSendMode(): ChatSendMode | null {
  return chosen
}

export function setChosenSendMode(mode: ChatSendMode): void {
  update(mode)
}

/** Forgets the choice, so the next person to sign in gets their own saved mode. */
export function resetChosenSendMode(): void {
  update(null)
}

export function subscribeChosenSendMode(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}
