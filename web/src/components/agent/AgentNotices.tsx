import type { ReactElement } from 'react'
import type { Notice } from '@/api/loomTypes'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'

/** Loom's notice lines under a land's or a push's outcome. Notice text is a React text child. */
export function AgentNotices({ notices }: { notices: Notice[] }): ReactElement {
  return (
    <>
      {notices.map((notice, i) => (
        <p key={i} className={`whitespace-pre-wrap break-words text-xs ${notice.error ? ERROR_TEXT : MUTED}`}>{notice.text}</p>
      ))}
    </>
  )
}
