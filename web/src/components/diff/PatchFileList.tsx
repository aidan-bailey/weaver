import { ChevronDown, ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { Hunk, PatchFile } from '@/api/loomTypes'
import { BORDER, MUTED } from '@/components/agent/styles'
import { ChangeCounts } from '@/components/agent/ChangeCounts'
import {
  fileNote,
  fileSubline,
  hunkHeaderParts,
  lineKind,
  splitPath,
  statusKey,
  type LineKind,
} from '@/utils/agentChanges'
import { patchFileKeys } from '@/utils/patchKeys'

// MemoryDiffView's add and delete tints; a context line has none, and a "\ No newline" marker is muted.
const LINE_STYLE: Record<LineKind, string> = {
  add: 'bg-green-50 text-green-900 dark:bg-green-900/20 dark:text-green-200',
  del: 'bg-red-50 text-red-900 dark:bg-red-900/20 dark:text-red-200',
  meta: MUTED,
  context: 'text-gray-700 dark:text-gray-300',
}

const STATUS_COLOR: Record<string, string> = {
  A: 'text-green-700 dark:text-green-400',
  D: 'text-red-700 dark:text-red-400',
  R: 'text-indigo-600 dark:text-indigo-400',
  C: 'text-indigo-600 dark:text-indigo-400',
}

/** One hunk: its header (the range in indigo, the section heading muted), then its lines, which never wrap. */
export function HunkView({ hunk }: { hunk: Hunk }) {
  const parts = hunkHeaderParts(hunk.header)
  const cut = new Set(hunk.cut ?? [])
  return (
    <div>
      <div className="whitespace-pre bg-gray-50 px-2 dark:bg-gray-800/60">
        {parts ? (
          <>
            <span className="text-indigo-600 dark:text-indigo-400">{parts.range}</span>
            <span className={MUTED}>{parts.rest}</span>
          </>
        ) : (
          <span className={MUTED}>{hunk.header}</span>
        )}
      </div>
      {(hunk.lines ?? []).map((line, i) => (
        <div key={i} className={`min-h-5 whitespace-pre px-2 ${LINE_STYLE[lineKind(line)]}`}>
          {line}
          {cut.has(i) && <span className={MUTED}>…</span>}
        </div>
      ))}
    </div>
  )
}

/** A file's body: why it has no hunks, or its hunks in one box that scrolls sideways. */
export function FileBody({ file }: { file: PatchFile }) {
  const { t } = useTranslation()
  const note = fileNote(file)
  if (note) {
    let text: string
    switch (note.kind) {
      case 'lines': text = t('agentChanges.note.lines', { lines: note.lines }); break
      case 'budget': text = t('agentChanges.note.budget'); break
      case 'other': text = t('agentChanges.note.other', { reason: note.reason }); break
      case 'binary': text = t('agentChanges.note.binary'); break
      case 'empty': text = t('agentChanges.note.empty'); break
    }
    return <p className={`px-3 py-2 text-xs ${MUTED}`}>{text}</p>
  }
  return (
    <div className={`overflow-x-auto overscroll-x-contain border-t font-mono text-xs leading-5 ${BORDER}`}>
      <div className="w-max min-w-full">
        {(file.hunks ?? []).map((hunk, i) => (
          <HunkView key={i} hunk={hunk} />
        ))}
      </div>
    </div>
  )
}

/**
 * A patch's files as a list of folds, each opening to its hunks: the Agents workspace's Changes view and a pull
 * request's Files tab draw it. The open files are the parent's, as keys from `patchFileKeys`, so two files that
 * share a path stay distinct. Every path and line is a React text child.
 */
export function PatchFileList({
  files,
  open,
  onToggle,
}: {
  files: PatchFile[]
  open: Set<string>
  onToggle: (key: string) => void
}) {
  const { t } = useTranslation()
  const keys = patchFileKeys(files)
  return (
    <ul className="space-y-2">
      {files.map((file, i) => {
        const key = keys[i]
        const isOpen = open.has(key)
        const sub = fileSubline(file)
        const word = statusKey(file.status)
        return (
          <li key={key} className={`min-w-0 rounded-lg border ${BORDER}`}>
            <button
              type="button"
              aria-expanded={isOpen}
              onClick={() => onToggle(key)}
              className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left hover:bg-gray-50 focus:outline-none focus:ring-2 focus:ring-inset focus:ring-indigo-500 dark:hover:bg-gray-800/60"
            >
              {isOpen ? <ChevronDown className="h-4 w-4 shrink-0 text-gray-400" aria-hidden /> : <ChevronRight className="h-4 w-4 shrink-0 text-gray-400" aria-hidden />}
              <span aria-hidden className={`w-4 shrink-0 text-center font-mono text-xs font-semibold ${STATUS_COLOR[file.status] ?? MUTED}`}>{file.status}</span>
              {word && <span className="sr-only">{t(word)}</span>}
              <span className="min-w-0 flex-1">
                <span className="block truncate font-mono text-sm text-gray-900 dark:text-gray-100">{splitPath(file.path).name}</span>
                <span className={`block truncate text-xs ${MUTED}`}>
                  {sub.kind === 'from' ? t('agentChanges.from', { path: sub.path }) : sub.dir}
                </span>
              </span>
              {file.binary ? (
                <span className={`shrink-0 text-xs ${MUTED}`}>{t('agentChanges.binary')}</span>
              ) : (
                <ChangeCounts added={file.added} removed={file.removed} className="shrink-0 text-xs font-medium" />
              )}
            </button>
            {isOpen && <FileBody file={file} />}
          </li>
        )
      })}
    </ul>
  )
}
