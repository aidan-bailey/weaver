/**
 * Ref callback for a page header pinned with `position: sticky` that is taller
 * than a title row (the work item page's header block).
 *
 * `html`'s `scroll-padding-top` covers only the top bar, so `scrollIntoView`,
 * anchor jumps and focus scrolling would land content under such a header.
 * While the element is sticky, this publishes its height as `--page-sticky-h`
 * on `<html>`, which the `below-sticky-header` utility (`web/src/index.css`)
 * turns into a scroll margin on the content beneath the header. The variable
 * is removed while the element is not sticky (a breakpoint variant like `lg:`
 * turned it off) and when the element unmounts.
 *
 * A ResizeObserver fires once on `observe()` and on every size change, which
 * covers a wrapping title and crossing the breakpoint (the header's width
 * changes as the page's columns change). Being a module-level function, it is
 * a stable ref callback: React attaches it once and runs the returned cleanup
 * on unmount.
 */
export function trackStickyHeaderHeight(el: HTMLElement | null): (() => void) | undefined {
  if (!el) return undefined
  const root = document.documentElement.style
  const update = () => {
    if (getComputedStyle(el).position === 'sticky') {
      root.setProperty('--page-sticky-h', `${el.offsetHeight}px`)
    } else {
      root.removeProperty('--page-sticky-h')
    }
  }
  const observer = new ResizeObserver(update)
  observer.observe(el)
  return () => {
    observer.disconnect()
    root.removeProperty('--page-sticky-h')
  }
}
