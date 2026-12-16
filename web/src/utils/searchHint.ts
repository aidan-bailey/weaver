/**
 * A search field's placeholder with the "/" shortcut hint after it, for a device that has a keyboard to press it on.
 * The hint is code, not part of the translated text, so a phone's placeholder never advertises a key it lacks.
 */
export function withShortcutHint(placeholder: string, hasKeyboard: boolean): string {
  return hasKeyboard ? `${placeholder} (/)` : placeholder
}
