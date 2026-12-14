DROP INDEX IF EXISTS idx_loom_sessions_pending_merge;
ALTER TABLE loom_sessions
    DROP COLUMN IF EXISTS merge_commit,
    DROP COLUMN IF EXISTS merged_at,
    DROP COLUMN IF EXISTS branch;
