import { Fragment } from 'react'
import { Link } from 'react-router-dom'
import { ChevronRight } from 'lucide-react'
import { breadcrumbs, repoViewerPath } from '@/utils/repoCode'

const LINK_CLASS = 'text-indigo-600 hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300 hover:underline'

/** The path to the folder or file being viewed: the repo name, then one link per folder, then the current name as text. */
export function RepoBreadcrumbs({
  repoName,
  base,
  refParam,
  path,
}: {
  repoName: string
  base: string
  refParam: string | undefined
  path: string
}) {
  const segments = breadcrumbs(path)
  return (
    <nav>
      <ol className="flex flex-wrap items-center gap-x-1 gap-y-0.5 text-sm min-w-0">
        <li className="min-w-0">
          <Link to={repoViewerPath(base, 'tree', '', refParam)} className={`${LINK_CLASS} font-medium`}>{repoName}</Link>
        </li>
        {segments.map((seg, i) => {
          const last = i === segments.length - 1
          return (
            <Fragment key={seg.path}>
              <li aria-hidden="true" className="text-gray-400">
                <ChevronRight className="h-3.5 w-3.5" />
              </li>
              <li className="min-w-0 break-all">
                {last ? (
                  <span aria-current="page" className="font-medium text-gray-900 dark:text-gray-100">{seg.name}</span>
                ) : (
                  <Link to={repoViewerPath(base, 'tree', seg.path, refParam)} className={LINK_CLASS}>{seg.name}</Link>
                )}
              </li>
            </Fragment>
          )
        })}
      </ol>
    </nav>
  )
}
