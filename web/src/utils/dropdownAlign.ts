/**
 * Returns true when an absolutely positioned left-anchored dropdown menu
 * starting at `triggerLeft` would overflow the right edge of the viewport
 * (`viewportWidth`), indicating it should anchor with `right-0` instead.
 */
export function shouldAlignDropdownRight(
  triggerLeft: number,
  triggerWidth: number,
  minMenuWidth: number,
  viewportWidth: number,
): boolean {
  const menuWidth = Math.max(triggerWidth, minMenuWidth)
  return triggerLeft + menuWidth > viewportWidth
}
