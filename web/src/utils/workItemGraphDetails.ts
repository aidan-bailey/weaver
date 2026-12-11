import type { Comment } from '@/api/workitems'

/**
 * The newest top-level comment: one with no inline anchor and no parent.
 * On equal times the later in the list wins; null when there is none.
 */
export function latestComment(comments: readonly Comment[]): Comment | null {
  let latest: Comment | null = null
  for (const comment of comments) {
    if (comment.anchor || comment.parent_comment_id) continue
    if (latest === null || Date.parse(comment.created_at) >= Date.parse(latest.created_at)) latest = comment
  }
  return latest
}
