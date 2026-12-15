ALTER TABLE loom_sessions
    DROP COLUMN IF EXISTS loom_push_head,
    DROP COLUMN IF EXISTS loom_push_at,
    DROP COLUMN IF EXISTS loom_push_error,
    DROP COLUMN IF EXISTS loom_push_error_at;
