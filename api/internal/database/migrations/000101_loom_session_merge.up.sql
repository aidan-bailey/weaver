-- Whether an agent session's branch was merged into its repository's default branch.
--   branch       the branch loom reported for the session; written once, never overwritten
--   merged_at    when Weaver first saw the branch merged; NULL until then
--   merge_commit the commit on the default branch that holds the merge; NULL until merged_at is set
ALTER TABLE loom_sessions
    ADD COLUMN branch       TEXT,
    ADD COLUMN merged_at    TIMESTAMPTZ,
    ADD COLUMN merge_commit TEXT;

-- The sessions still waiting to be checked for a merge, by repository.
CREATE INDEX idx_loom_sessions_pending_merge ON loom_sessions (source_repository_id, created_at)
    WHERE branch IS NOT NULL AND merged_at IS NULL;
