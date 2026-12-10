import ReactMarkdown from 'react-markdown'
import type { Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { safeImageSrc, safeLinkHref } from '@/utils/githubIssues'

// Issue text is written by third parties, so it never goes through the shared markdown components: their
// images are fetched with the reader's login (`AuthImage`) and their `/api/` links are downloaded with it.
// Raw HTML is dropped (`skipHtml`), a link must be an absolute http(s) URL and an image an absolute https
// one; anything else shows as its text. No other override, so a `mermaid` block stays a plain code block.
const components: Components = {
  a: ({ href, children }) => {
    const safe = safeLinkHref(href)
    if (!safe) return <span>{children}</span>
    return (
      <a href={safe} target="_blank" rel="noopener noreferrer nofollow">
        {children}
      </a>
    )
  },
  img: ({ src, alt }) => {
    const safe = typeof src === 'string' ? safeImageSrc(src) : null
    if (!safe) return <span className="italic text-gray-500 dark:text-gray-400">{alt}</span>
    return <img src={safe} alt={alt ?? ''} loading="lazy" referrerPolicy="no-referrer" className="max-w-full" />
  },
}

/** The only renderer of an issue's body and comments. */
export function IssueMarkdown({ content }: { content: string }) {
  return (
    <div className="prose prose-sm dark:prose-invert max-w-none text-gray-900 dark:text-gray-100 break-words">
      <ReactMarkdown remarkPlugins={[remarkGfm]} skipHtml components={components}>
        {content}
      </ReactMarkdown>
    </div>
  )
}
