/**
 * The text a message box holds once a send failed: the unsent message is put back, before what was typed since, so
 * neither is lost.
 */
export function putBack(unsent: string, typed: string): string {
  if (typed.trim() === '') return unsent
  return unsent.trim() === '' ? typed : `${unsent}\n\n${typed}`
}
