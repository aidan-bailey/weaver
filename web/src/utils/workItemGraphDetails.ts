import type { Comment } from '@/api/workitems'

/** A comment's time for ordering; one that doesn't parse sorts as the oldest, since every comparison with NaN is false. */
function createdAt(comment: Comment): number {
  const time = Date.parse(comment.created_at)
  return Number.isNaN(time) ? -Infinity : time
}

/**
 * The newest top-level comment: one with no inline anchor and no parent.
 * On equal times the later in the list wins; null when there is none.
 */
export function latestComment(comments: readonly Comment[]): Comment | null {
  let latest: Comment | null = null
  for (const comment of comments) {
    if (comment.anchor || comment.parent_comment_id) continue
    if (latest === null || createdAt(comment) >= createdAt(latest)) latest = comment
  }
  return latest
}
