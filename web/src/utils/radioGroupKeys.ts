/**
 * Pure key handling of a custom radio group with a roving tabindex (the WAI-ARIA radio group pattern): one radio is a
 * Tab stop, and the arrow keys move the selection and the focus together.
 */

/** The index of the radio to give tabindex 0: the checked one, else the first. */
export function tabbableRadioIndex(count: number, checked: number): number {
  return checked >= 0 && checked < count ? checked : 0
}

/**
 * The index a key moves to from `current`, or null when the key is no radio-group key. Left and Up go back and Right
 * and Down go forward, both wrapping; Home and End go to the ends.
 */
export function radioKeyTarget(key: string, current: number, count: number): number | null {
  if (count <= 0) return null
  switch (key) {
    case 'ArrowLeft':
    case 'ArrowUp':
      return (current - 1 + count) % count
    case 'ArrowRight':
    case 'ArrowDown':
      return (current + 1) % count
    case 'Home':
      return 0
    case 'End':
      return count - 1
    default:
      return null
  }
}
