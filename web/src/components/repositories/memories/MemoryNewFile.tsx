import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { ChangedSinceModal } from '@/components/repositories/memories/ChangedSinceModal'
import { MemoryEditor } from '@/components/repositories/memories/MemoryEditor'
import { useGuardedWrite } from '@/hooks/useGuardedWrite'
import { useMemoryWrite } from '@/hooks/useMemories'
import { isMemoryTooLarge, memoryPathProblem } from '@/utils/memoryPath'

/**
 * The new-file form: a path input (checked as you type, in the server's terms) and the editor.
 * `livePaths` are the files that exist; a path that only has a deleted file is allowed and brings
 * it back with its history. `fileHref` is the address of a file, for the "edit it instead" link;
 * `onOpenExisting` runs when Create finds the path already taken and the user picks "Open file".
 * `onCreated` gets the path and whether a new version was made. The draft lives with the caller.
 */
export function MemoryNewFile({
  repoId,
  livePaths,
  path,
  text,
  canWrite,
  onPathChange,
  onTextChange,
  fileHref,
  onCreated,
  onOpenExisting,
  onCancel,
}: {
  repoId: string
  livePaths: readonly string[]
  path: string
  text: string
  /** False once the viewer lost write access (a 403 refetched the list): Create stays off. */
  canWrite: boolean
  onPathChange: (path: string) => void
  onTextChange: (text: string) => void
  fileHref: (path: string) => string
  onCreated: (path: string, created: boolean) => void
  onOpenExisting: (path: string) => void
  onCancel: () => void
}) {
  const { t } = useTranslation()
  const { checkThenPut } = useMemoryWrite(repoId)
  const write = useGuardedWrite('memories.new.failed')
  // No message for an empty field: the form just opened.
  const problem = path === '' ? null : memoryPathProblem(path, livePaths)
  const canCreate = canWrite && path !== '' && problem === null && !isMemoryTooLarge(text)

  let pathError: string | undefined
  if (problem?.kind === 'invalid') pathError = t(`errors.${problem.key}`)
  else if (problem?.kind === 'conflict') {
    pathError = t(problem.reason === 'parent_is_file' ? 'memories.pathConflictsWithFile' : 'memories.pathIsDirectory')
  }

  const create = (force: boolean) =>
    void write.attempt(() => checkThenPut(path, text, 'create', null, force), (created) => onCreated(path, created))

  return (
    <div className="space-y-3 min-w-0">
      <h3 className="text-sm font-semibold text-gray-900 dark:text-gray-100">{t('memories.new.heading')}</h3>
      <div>
        <Input
          label={t('memories.new.path')}
          value={path}
          disabled={write.busy}
          placeholder="notes/topic.md"
          autoComplete="off"
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
          className="font-mono"
          error={pathError}
          onChange={(e) => onPathChange(e.target.value)}
        />
        {problem?.kind === 'exists' && (
          <p className="mt-1 text-sm text-red-600 dark:text-red-400">
            {t('memories.new.exists')}{' '}
            <Link
              to={fileHref(path)}
              className="font-medium text-indigo-600 hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300"
            >
              {t('memories.new.editInstead')}
            </Link>
          </p>
        )}
        {!problem && <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">{t('memories.new.pathHint')}</p>}
      </div>
      <MemoryEditor value={text} onChange={onTextChange} path={path} disabled={write.busy} />
      {write.error && <p role="alert" className="text-sm text-red-700 dark:text-red-400">{write.error}</p>}
      <div className="flex gap-2">
        <Button size="sm" disabled={write.busy || !canCreate} onClick={() => create(false)}>
          {write.busy ? t('common.saving') : t('memories.new.create')}
        </Button>
        <Button size="sm" variant="secondary" disabled={write.busy} onClick={onCancel}>
          {t('common.cancel')}
        </Button>
      </div>

      {write.blocked && (
        <ChangedSinceModal
          open
          check={write.blocked}
          onOverwrite={() => {
            write.setBlocked(null)
            create(true)
          }}
          onCancel={() => {
            write.setBlocked(null)
            onOpenExisting(path)
          }}
          onDismiss={() => write.setBlocked(null)}
        />
      )}
    </div>
  )
}
