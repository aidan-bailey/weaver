/**
 * The text a message box holds once a send failed: the unsent message is put back, before what was typed since, so
 * neither is lost.
 */
export function putBack(unsent: string, typed: string): string {
  if (typed.trim() === '') return unsent
  return unsent.trim() === '' ? typed : `${unsent}\n\n${typed}`
}

/** Whether the text in the box can't go yet: the send before it is still out, and one goes at a time. The box says so. */
export function holdsBack(sending: boolean, text: string): boolean {
  return sending && text.trim() !== ''
}

/** Whether the text is a command that can't go for what the box holds beside it: a command takes no tags and no files. */
export function commandHeld(box: { command: boolean; tags: number; files: boolean }): boolean {
  return box.command && (box.tags > 0 || box.files)
}

/**
 * The row of a command list that is highlighted at first, and so the one Enter takes: the first, or none (-1) where every
 * row matches only loosely. Loose ones stand last, so the first tells.
 */
export function firstRow(entries: { loose?: boolean }[]): number {
  return entries[0]?.loose ? -1 : 0
}

/** The row an arrow key goes to in a list of `count`, round its ends; from none (-1) to the first, or up to the last. */
export function stepRow(row: number, step: 1 | -1, count: number): number {
  if (row < 0) return step === 1 ? 0 : count - 1
  return (row + step + count) % count
}

/**
 * Whether a field that had the focus when its box locked takes it back as the box opens. `modes`: the box offers send
 * modes, so it is open while a turn runs and locks only for a new chat. `elsewhere`: something else has the focus now.
 * `covered`: a dialog the box is not in is open, which does not take the focus itself. Without `fineHover` (a touch
 * device) the focus would raise the keyboard over the transcript.
 */
export function takesFocusBack(at: { modes: boolean; fineHover: boolean; elsewhere: boolean; covered: boolean }): boolean {
  return at.modes && at.fineHover && !at.elsewhere && !at.covered
}
