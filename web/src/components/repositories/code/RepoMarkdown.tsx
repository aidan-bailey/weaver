import { Link } from 'react-router-dom'
import ReactMarkdown from 'react-markdown'
import type { Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { repoViewerPath, resolveRepoLink } from '@/utils/repoCode'

/**
 * A markdown file from a repository. Relative links open in the viewer at the same ref; relative images
 * show their alt text, because the API has no route that serves a repository's raw files.
 */
export function RepoMarkdown({
  content,
  dir,
  base,
  refParam,
  resolveLink,
}: {
  content: string
  /** The folder holding the file; relative links resolve against it. */
  dir: string
  base: string
  refParam: string | undefined
  /** Claims a link before the code viewer does: returns the in-app path to open, or null to leave the link to the viewer. */
  resolveLink?: (href: string) => string | null
}) {
  const components: Components = {
    a: ({ href, children }) => {
      if (!href) return <a>{children}</a>
      const claimed = resolveLink?.(href)
      if (claimed) return <Link to={claimed}>{children}</Link>
      const link = resolveRepoLink(href, dir)
      switch (link.kind) {
        case 'external':
          return <a href={link.href} target="_blank" rel="noopener noreferrer">{children}</a>
        case 'anchor':
          return <a href={link.href}>{children}</a>
        case 'repo':
          return <Link to={repoViewerPath(base, 'blob', link.path, refParam, link.line)}>{children}</Link>
      }
    },
    img: ({ src, alt }) =>
      typeof src === 'string' && /^https:\/\//i.test(src) ? (
        <img src={src} alt={alt ?? ''} />
      ) : (
        <span className="italic text-gray-500 dark:text-gray-400">{alt}</span>
      ),
  }

  return (
    <div className="prose prose-sm dark:prose-invert max-w-none text-gray-700 dark:text-gray-300 break-words">
      <ReactMarkdown remarkPlugins={[remarkGfm]} components={components}>{content}</ReactMarkdown>
    </div>
  )
}
