ALTER TABLE repository_sends DROP COLUMN IF EXISTS pull_request_id;

DROP TABLE IF EXISTS github_pull_syncs;

DROP INDEX IF EXISTS pull_requests_github_number;

ALTER TABLE pull_requests
    DROP COLUMN IF EXISTS github_next_attempt_at,
    DROP COLUMN IF EXISTS github_attempts,
    DROP COLUMN IF EXISTS github_error_head,
    DROP COLUMN IF EXISTS github_error_detail,
    DROP COLUMN IF EXISTS github_error_key,
    DROP COLUMN IF EXISTS github_synced_at,
    DROP COLUMN IF EXISTS github_updated_at,
    DROP COLUMN IF EXISTS github_checked_base,
    DROP COLUMN IF EXISTS github_mergeable_state,
    DROP COLUMN IF EXISTS github_mergeable,
    DROP COLUMN IF EXISTS github_head,
    DROP COLUMN IF EXISTS github_url,
    DROP COLUMN IF EXISTS github_number;
