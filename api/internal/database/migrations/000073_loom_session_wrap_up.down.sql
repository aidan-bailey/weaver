ALTER TABLE loom_sessions
    DROP COLUMN IF EXISTS close_wrap_up_sent_at,
    DROP COLUMN IF EXISTS close_wrap_up_since,
    DROP COLUMN IF EXISTS close_skip_wrap_up;
