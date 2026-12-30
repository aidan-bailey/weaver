// How files get into a chat's message box: by paste, by drop, and by the paperclip.
import { useState, type ClipboardEvent, type DragEvent, type HTMLAttributes } from 'react'
import type { BoxAttach } from '@/components/chat/BoxFiles'
import { filesIn, pastesFiles } from '@/utils/stagedFiles'

interface FileIntakeArgs {
  /** Absent for a chat that takes no files: nothing is handled then, and the browser does as ever. */
  attach: BoxAttach | undefined
  text: string
  /** The text is a command, which takes no files. */
  command: boolean
  /** Whether the box takes nothing now. */
  isOff: () => boolean
}

export interface FileIntake {
  /** For the box's outermost element. */
  root: HTMLAttributes<HTMLElement> | undefined
  /** Adds what the paperclip picked. */
  pick: (files: File[]) => void
  /** Files were just refused beside the command in the box. */
  refusedByCommand: boolean
  forgetRefusal: () => void
}

export function useFileIntake({ attach, text, command, isOff }: FileIntakeArgs): FileIntake {
  const [dragging, setDragging] = useState(false)
  // The command that files were refused beside: a refusal is about that text, and goes with any change of it.
  const [refusedBeside, setRefusedBeside] = useState<string | null>(null)
  if (refusedBeside !== null && refusedBeside !== text) setRefusedBeside(null)

  /** One rule for all ways in: none adds a file beside a command, or while the box takes nothing. */
  function add(files: File[], from: { pasted?: boolean; folders?: string[] }): void {
    if (!attach || files.length + (from.folders?.length ?? 0) === 0 || isOff()) return
    if (command) setRefusedBeside(text)
    else attach.onAdd(files, from)
  }

  function onPaste(e: ClipboardEvent<HTMLElement>): void {
    const found = filesIn(e.clipboardData)
    if (!pastesFiles(e.clipboardData.getData('text/plain'), found)) return
    e.preventDefault()
    add(found.files, { pasted: true, folders: found.folders })
  }

  // A drop is taken from the browser, which would open the file, also where the box can't have it now.
  function onDragOver(e: DragEvent<HTMLElement>): void {
    if (!e.dataTransfer.types.includes('Files')) return
    e.preventDefault()
    const off = isOff()
    e.dataTransfer.dropEffect = off ? 'none' : 'copy'
    setDragging(!off)
  }

  function onDragLeave(e: DragEvent<HTMLElement>): void {
    if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false)
  }

  function onDrop(e: DragEvent<HTMLElement>): void {
    setDragging(false)
    if (!e.dataTransfer.types.includes('Files')) return
    e.preventDefault()
    const { files, folders } = filesIn(e.dataTransfer)
    add(files, { folders })
  }

  const className = dragging
    ? 'rounded-md ring-2 ring-indigo-400 ring-offset-4 dark:ring-indigo-500 dark:ring-offset-gray-900'
    : undefined
  return {
    root: attach && { onPaste, onDragOver, onDragLeave, onDrop, className },
    pick: (files) => add(files, {}),
    refusedByCommand: refusedBeside === text && command,
    forgetRefusal: () => setRefusedBeside(null),
  }
}
