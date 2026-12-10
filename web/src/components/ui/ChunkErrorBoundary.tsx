import { Component, type ReactNode } from 'react'
import { Button } from '@/components/ui/Button'

interface Props {
  /** What the alert says, already translated. */
  message: string
  /** The Retry button's label, already translated. */
  retryLabel: string
  children: ReactNode
}

/**
 * Shows an alert with a Retry button instead of its children once they throw: a lazy chunk that
 * fails to load (a network blip, or an upgrade that removed the old hashed chunk while the tab was
 * open) or a component that throws. `web/src` has no app-wide error boundary, so without this the
 * whole app would unmount.
 */
export class ChunkErrorBoundary extends Component<Props, { failed: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  render() {
    if (!this.state.failed) return this.props.children
    return (
      <div role="alert" className="flex flex-wrap items-center justify-center gap-2 py-12 text-sm text-red-700 dark:text-red-400">
        <span>{this.props.message}</span>
        {/* A reload, not a new import(): the browser keeps a failed module import for the life of
            the page, and after an upgrade only the new page knows the new chunk's name. The
            filters are in the address, so nothing is lost. */}
        <Button size="sm" variant="secondary" onClick={() => window.location.reload()}>
          {this.props.retryLabel}
        </Button>
      </div>
    )
  }
}
