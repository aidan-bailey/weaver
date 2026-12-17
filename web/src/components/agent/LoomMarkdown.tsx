// Ported from loom internal/web/ui/src/conversation/Markdown.tsx @ e68262ec.
import type { ReactElement, ReactNode } from 'react'
import type { MdNode } from '@/api/loomTypes'
import { BORDER, MUTED } from '@/components/ui/styles'

const ALIGN: Record<string, string> = { left: 'text-left', right: 'text-right', center: 'text-center' }

/** How the text is drawn: the chat's compact headings, or a document's, with a size for each level. */
type Variant = 'chat' | 'document'

/** A document's heading by level (1 to 6): the element and its classes, in the app's type scale, largest first. */
const DOCUMENT_HEADING: Record<number, { tag: 'h2' | 'h3' | 'h4' | 'h5' | 'h6'; className: string }> = {
  1: { tag: 'h2', className: 'mt-4 mb-2 text-xl font-bold text-gray-900 dark:text-gray-100' },
  2: { tag: 'h3', className: 'mt-4 mb-1.5 text-lg font-semibold text-gray-900 dark:text-gray-100' },
  3: { tag: 'h4', className: 'mt-3 mb-1 text-base font-semibold text-gray-900 dark:text-gray-100' },
  4: { tag: 'h5', className: 'mt-3 mb-1 text-sm font-semibold text-gray-900 dark:text-gray-100' },
  5: { tag: 'h6', className: 'mt-2 mb-1 text-xs font-semibold uppercase tracking-wide text-gray-600 dark:text-gray-300' },
  6: { tag: 'h6', className: 'mt-2 mb-1 text-xs font-semibold uppercase tracking-wide text-gray-600 dark:text-gray-300' },
}

function kids(node: MdNode, variant: Variant): ReactNode {
  return (node.c ?? []).map((child, i) => <Node key={i} node={child} variant={variant} />)
}

function Table({ node, variant }: { node: MdNode; variant: Variant }): ReactElement {
  const align = node.align ?? []
  const rows = (node.c ?? []).map((row, i) =>
    row === null ? null : (
      <tr key={i}>
        {(row.c ?? []).map((cell, k) => {
          if (cell === null) return null
          const cls = `border ${BORDER} px-2 py-1 ${ALIGN[align[k] ?? ''] ?? ''}`
          return cell.t === 'th' ? (
            <th key={k} className={cls}>{kids(cell, variant)}</th>
          ) : (
            <td key={k} className={cls}>{kids(cell, variant)}</td>
          )
        })}
      </tr>
    ),
  )
  return (
    <div className="my-1.5 overflow-x-auto">
      <table className="border-collapse text-[13px]">
        <tbody>{rows}</tbody>
      </table>
    </div>
  )
}

function Node({ node, variant }: { node: MdNode | null; variant: Variant }): ReactElement | null {
  if (node === null) return null
  switch (node.t) {
    case 'text':
      return <>{node.v}</>
    case 'br':
      return <br />
    case 'p':
      return <p className="my-1.5">{kids(node, variant)}</p>
    case 'ul':
      return <ul className="my-1.5 list-disc pl-5">{kids(node, variant)}</ul>
    case 'ol':
      return (
        <ol className="my-1.5 list-decimal pl-5" start={typeof node.start === 'number' ? node.start : undefined}>
          {kids(node, variant)}
        </ol>
      )
    case 'li':
      return <li>{kids(node, variant)}</li>
    case 'quote':
      return <blockquote className={`my-1.5 border-l-2 ${BORDER} pl-3 ${MUTED}`}>{kids(node, variant)}</blockquote>
    case 'hr':
      return <hr className={`my-2 ${BORDER}`} />
    case 'em':
      return <em>{kids(node, variant)}</em>
    case 'strong':
      return <strong>{kids(node, variant)}</strong>
    case 'del':
      return <del>{kids(node, variant)}</del>
    case 'code_inline':
      return <code className="font-mono text-[0.92em]">{node.v}</code>
    case 'h': {
      if (variant === 'document') {
        const level = typeof node.level === 'number' ? Math.min(6, Math.max(1, Math.round(node.level))) : 2
        const { tag: Tag, className } = DOCUMENT_HEADING[level]
        return <Tag className={className}>{kids(node, variant)}</Tag>
      }
      return node.level === 1 || node.level === 2 ? (
        <h3 className="mt-2 text-[15px] font-semibold">{kids(node, variant)}</h3>
      ) : (
        <h4 className="mt-2 text-sm font-semibold">{kids(node, variant)}</h4>
      )
    }
    case 'code':
      return (
        <pre className="my-1.5 overflow-x-auto rounded-md bg-gray-50 dark:bg-gray-800 p-2 font-mono text-[12.5px]">
          <code>{node.v}</code>
        </pre>
      )
    case 'a':
      return typeof node.href === 'string' && node.href !== '' ? (
        <a className="text-indigo-600 dark:text-indigo-400 underline" href={node.href} target="_blank" rel="noopener noreferrer">
          {kids(node, variant)}
        </a>
      ) : (
        <span>{kids(node, variant)}</span>
      )
    case 'table':
      return <Table node={node} variant={variant} />
    default:
      return <span>{kids(node, variant)}</span>
  }
}

/**
 * LoomMarkdown draws Claude's text from the tree loom builds, as elements and text nodes. It never
 * sets inner HTML: Claude's text can hold markup. The link check is loom's (`safeHref`). The `variant` changes
 * only the headings: `'chat'` (the default) draws the chat's two sizes, `'document'` draws levels 1 to 6 as
 * `h2` to `h6` (5 and 6 both `h6`), each with its own size.
 */
export function LoomMarkdown({ blocks, variant = 'chat' }: { blocks: (MdNode | null)[]; variant?: Variant }): ReactElement {
  return (
    <div>
      {blocks.map((block, i) => (
        <Node key={i} node={block} variant={variant} />
      ))}
    </div>
  )
}
