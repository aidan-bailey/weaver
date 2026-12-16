/** A notice that shows a value and puts `empty` back after `ms`, unless it is shown again, reset or disposed first. */
export interface TransientNotice<T> {
  /** Shows the value and restarts the countdown. */
  show: (value: T) => void
  /** Puts `empty` back at once and stops the countdown. */
  reset: () => void
  /** Stops the countdown without touching the shown value, for when the owner goes away. */
  dispose: () => void
}

export function createTransientNotice<T>(empty: T, ms: number, onChange: (value: T) => void): TransientNotice<T> {
  let timer: ReturnType<typeof setTimeout> | undefined
  const stop = () => {
    if (timer !== undefined) clearTimeout(timer)
    timer = undefined
  }
  return {
    show(value) {
      stop()
      onChange(value)
      timer = setTimeout(() => {
        timer = undefined
        onChange(empty)
      }, ms)
    },
    reset() {
      stop()
      onChange(empty)
    },
    dispose: stop,
  }
}
