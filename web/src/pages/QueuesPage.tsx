import { useState } from 'react'
import { useParams, Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQueues, useCreateQueue } from '@/hooks/useQueues'
import { useMembers } from '@/hooks/useProjects'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { Button, buttonClass } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { Badge } from '@/components/ui/Badge'
import { Tooltip } from '@/components/ui/Tooltip'
import { Plus, Check, Settings } from 'lucide-react'
import type { CreateQueueInput } from '@/api/queues'
import { getLocalizedError } from '@/utils/apiError'

const QUEUE_TYPES = ['support', 'alerts', 'feedback', 'general'] as const

export function QueuesPage() {
  const { t } = useTranslation()
  const { projectKey } = useParams<{ projectKey: string }>()
  const { p } = useNamespacePath()
  const { user } = useAuth()
  const { data: members } = useMembers(projectKey ?? '')
  const { data: queues, isLoading } = useQueues(projectKey ?? '')

  const createMutation = useCreateQueue(projectKey ?? '')

  const [createOpen, setCreateOpen] = useState(false)
  const [error, setError] = useState('')
  const [savedId, setSavedId] = useState<string | null>(null)

  const currentUserMember = members?.find((m) => m.user_id === user?.id)
  const currentUserRole = currentUserMember?.role ?? (user?.global_role === 'admin' ? 'owner' : null)
  const canManage = currentUserRole === 'owner' || currentUserRole === 'admin' || user?.global_role === 'admin'

  if (isLoading) {
    return (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  }

  function flashSaved(id: string) {
    setSavedId(id)
    setTimeout(() => setSavedId(null), 2000)
  }

  function openCreate() {
    setError('')
    setCreateOpen(true)
  }

  function closeCreate() {
    setError('')
    setCreateOpen(false)
  }

  function handleCreate(input: CreateQueueInput) {
    setError('')
    createMutation.mutate(input, {
      onSuccess: (data) => {
        flashSaved(data.id)
        setCreateOpen(false)
      },
      onError: (err) => {
        setError(getLocalizedError(err, t, 'queues.createError'))
      },
    })
  }

  return (
    <div className="max-w-3xl mx-auto space-y-6">
      {/* The button's words show by the row's own width: beside the sidebar it is no wider at 640px than on a phone. */}
      <div className="sticky-page-header [--page-header-gap:1.5rem] @container flex items-center justify-between gap-3">
        <div className="min-w-0">
          <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('queues.title')}</h2>
          <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('queues.description')}</p>
        </div>
        {canManage && (
          <Button onClick={openCreate} className="shrink-0 border border-transparent">
            <span className="@min-[24rem]:hidden">{t('workitems.newShort')}</span>
            <Plus className="hidden h-4 w-4 me-1 @min-[24rem]:block" />
            <span className="hidden @min-[24rem]:inline">{t('queues.create')}</span>
          </Button>
        )}
      </div>

      {error && !createOpen && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

      {(!queues || queues.length === 0) ? (
        <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">
          <p className="text-sm text-gray-500 dark:text-gray-400">{t('queues.noQueues')}</p>
          {canManage && (
            <Button size="sm" variant="secondary" className="mt-3" onClick={openCreate}>
              <Plus className="h-4 w-4 mr-1" />
              {t('queues.createFirst')}
            </Button>
          )}
        </div>
      ) : (
        <div className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">
          {queues.map((queue) => (
            <div
              key={queue.id}
              className="relative p-4 hover:bg-gray-50 dark:hover:bg-gray-800 transition-colors first:rounded-t-lg last:rounded-b-lg"
            >
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2 flex-wrap">
                    {/* Its ::after covers the card, so the whole card opens the queue. */}
                    <Link
                      to={p(`/projects/${projectKey}/queues/${queue.id}/items`)}
                      className="text-base font-semibold text-gray-900 dark:text-gray-100 after:absolute after:inset-0"
                    >
                      {queue.name}
                    </Link>
                    <Badge color="gray">{t(`queues.types.${queue.queue_type}`)}</Badge>
                    {queue.is_public && (
                      <Badge color="indigo">{t('queues.public')}</Badge>
                    )}
                  </div>
                  {queue.description && (
                    <p className="text-xs text-gray-500 dark:text-gray-400 mt-1">{queue.description}</p>
                  )}
                </div>
                <div className="flex items-center gap-1 shrink-0">
                  {savedId === queue.id && <Check className="h-5 w-5 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" />}
                  <Tooltip content={t('queues.settings')}>
                    <Link
                      to={p(`/projects/${projectKey}/queues/${queue.id}`)}
                      aria-label={t('queues.settings')}
                      className={buttonClass('ghost', 'sm')}
                    >
                      <Settings className="h-4.5 w-4.5" />
                    </Link>
                  </Tooltip>
                </div>
              </div>
            </div>
          ))}
        </div>
      )}

      {/* Create modal */}
      <Modal
        open={createOpen}
        onClose={closeCreate}
        title={t('queues.createQueue')}
      >
        <QueueCreateForm
          onSubmit={handleCreate}
          onCancel={closeCreate}
          isPending={createMutation.isPending}
          error={error}
        />
      </Modal>

    </div>
  )
}

// --- Queue Create Form ---

function QueueCreateForm({
  onSubmit,
  onCancel,
  isPending,
  error,
}: {
  onSubmit: (input: CreateQueueInput) => void
  onCancel: () => void
  isPending: boolean
  error: string
}) {
  const { t } = useTranslation()
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [queueType, setQueueType] = useState<string>('general')
  const [validationError, setValidationError] = useState('')

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault()
    setValidationError('')

    if (!name.trim()) {
      setValidationError(t('queues.nameRequired'))
      return
    }

    onSubmit({
      name: name.trim(),
      description: description || undefined,
      queue_type: queueType,
    })
  }

  return (
    <form onSubmit={handleSubmit} className="space-y-4">
      <Input
        label={t('queues.name')}
        value={name}
        onChange={(e) => setName(e.target.value)}
        placeholder={t('queues.namePlaceholder')}
        required
        autoFocus
      />
      <div>
        <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">
          {t('common.description')}
        </label>
        <textarea
          rows={3}
          className="block w-full rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-2 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500"
          value={description}
          onChange={(e) => setDescription(e.target.value)}
        />
      </div>
      <Select
        label={t('queues.type')}
        value={queueType}
        onChange={(e) => setQueueType(e.target.value)}
      >
        {QUEUE_TYPES.map((qt) => (
          <option key={qt} value={qt}>{t(`queues.types.${qt}`)}</option>
        ))}
      </Select>
      {(validationError || error) && (
        <p className="text-sm text-red-600 dark:text-red-400">{validationError || error}</p>
      )}
      <div className="flex justify-end gap-3 pt-2">
        <Button type="button" variant="secondary" onClick={onCancel}>{t('common.cancel')}</Button>
        <Button type="submit" disabled={isPending}>
          {isPending ? t('common.creating') : t('common.create')}
        </Button>
      </div>
    </form>
  )
}
