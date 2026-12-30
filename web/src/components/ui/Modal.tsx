import { useEffect, useId } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'
import type { ReactNode } from 'react'
import { useKeyboardShortcutContext } from '@/contexts/KeyboardShortcutContext'
import { lockPageScroll } from '@/utils/scrollLock'

interface ModalProps {
  open: boolean
  onClose: () => void
  /** Also the dialog's accessible name. Without one the modal draws no header, so no close button: name it with `label`. */
  title?: ReactNode
  /** The accessible name of a dialog without a `title`. */
  label?: string
  position?: 'center' | 'top'
  size?: 'default' | 'full' | 'wide'
  /** Rendered in the header between the title and the close button. */
  headerRight?: ReactNode
  dismissable?: boolean
  /**
   * Handles Escape instead of onClose. Use for modals that must not close
   * outright — a form that asks to confirm discarding what was typed.
   */
  onEscape?: (e: KeyboardEvent) => void
  className?: string
  containerClassName?: string
  children: ReactNode
}

// Each size's height limit is also capped to the room the overlay's padding leaves,
// calc(100dvh - var(--safe-top) - var(--safe-bottom) - var(--modal-gap, 0px)), so a tall modal
// ends below the Dynamic Island and above the home indicator. --modal-gap is the padding above a
// position="top" modal's panel besides the inset (1rem), and 0 for a centred one. With both
// insets zero that room is 100dvh, or 100dvh - 1rem for a top modal, which no limit here
// exceeds on a window taller than 160px, so a browser tab sees the plain 90dvh and 96dvh.
// The overlay also pads its sides by --safe-left and --safe-right, so in landscape a wide or full panel
// stays clear of the island's band (zero in a browser tab).
const sizeClasses: Record<NonNullable<ModalProps['size']>, string> = {
  default: 'max-w-lg w-full mx-4 p-6 max-h-[min(90dvh,calc(100dvh-var(--safe-top)-var(--safe-bottom)-var(--modal-gap,0px)))] overflow-y-auto overscroll-contain',
  full: 'w-[96vw] h-[min(96dvh,calc(100dvh-var(--safe-top)-var(--safe-bottom)-var(--modal-gap,0px)))] p-0 flex flex-col overflow-hidden',
  // A definite height (not just a cap) so the body can divide the space between
  // a scrolling fields column and a description that fills what is left.
  wide: 'max-w-[67.2rem] w-full mx-4 p-0 max-h-[min(90dvh,calc(100dvh-var(--safe-top)-var(--safe-bottom)-var(--modal-gap,0px)))] md:h-[min(90dvh,56rem,calc(100dvh-var(--safe-top)-var(--safe-bottom)-var(--modal-gap,0px)))] flex flex-col overflow-hidden',
}

export function Modal({ open, onClose, title, label, position = 'center', size = 'default', headerRight, dismissable = true, onEscape, className, containerClassName, children }: ModalProps) {
  const { t } = useTranslation()
  const titleId = useId()
  const { incrementModalOpen, decrementModalOpen } = useKeyboardShortcutContext()

  useEffect(() => {
    if (!open) return
    incrementModalOpen()
    const unlock = lockPageScroll()
    return () => {
      decrementModalOpen()
      unlock()
    }
  }, [open, incrementModalOpen, decrementModalOpen])

  useEffect(() => {
    if (!open) return
    const handler = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      if (onEscape) onEscape(e)
      else if (dismissable) onClose()
    }
    document.addEventListener('keydown', handler)
    return () => document.removeEventListener('keydown', handler)
  }, [open, onClose, onEscape, dismissable])

  if (!open) return null

  return createPortal(
    <div className={`fixed inset-0 z-50 flex justify-center pb-(--safe-bottom) pl-(--safe-left) pr-(--safe-right) ${position === 'top' ? 'items-start pt-[calc(1rem+var(--safe-top))] [--modal-gap:1rem]' : 'items-center pt-(--safe-top)'} ${containerClassName ?? ''}`}>
      <div className="fixed inset-0 bg-black/50" onClick={dismissable ? onClose : undefined} />
      <div role="dialog" aria-modal="true" aria-labelledby={title ? titleId : undefined} aria-label={title ? undefined : label} className={`relative bg-white dark:bg-gray-800/40 dark:backdrop-blur-sm rounded-lg shadow-xl ${sizeClasses[size]} ${className ?? ''}`}>
        {title && (
          // 'wide' owns its own padding and separates the header with a rule so
          // the body can scroll under a pinned header and footer.
          <div className={`flex items-center gap-3 ${size === 'wide' ? 'shrink-0 border-b border-gray-200 dark:border-gray-700 px-6 py-4' : 'mb-4'}`}>
            {/* Beside headerRight the title takes half the row only from sm up: on a phone half a row is
                too narrow for it, so it keeps its own width and headerRight follows it. */}
            <h2 id={titleId} className={`${headerRight ? 'sm:flex-1 truncate' : 'flex-1 line-clamp-2 text-balance break-words'} min-w-0 text-lg font-semibold text-gray-900 dark:text-gray-100`}>{title}</h2>
            {headerRight}
            {/* Matching flex-1 on both sides centres headerRight in the row. */}
            <div className={headerRight ? 'flex flex-1 justify-end' : 'shrink-0'}>
              <button
                onClick={onClose}
                aria-label={t('common.close')}
                className="p-1 rounded-md text-gray-400 hover:text-gray-600 hover:bg-gray-100 dark:hover:text-gray-300 dark:hover:bg-gray-700"
              >
                <X className="h-5 w-5" />
              </button>
            </div>
          </div>
        )}
        {children}
      </div>
    </div>,
    document.body,
  )
}
