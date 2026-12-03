DROP TABLE IF EXISTS loom_session_chats;

ALTER TABLE loom_sessions
    DROP COLUMN IF EXISTS close_requested_at,
    DROP COLUMN IF EXISTS close_requested_by,
    DROP COLUMN IF EXISTS close_step,
    DROP COLUMN IF EXISTS close_error,
    DROP COLUMN IF EXISTS close_skip_jobs,
    DROP COLUMN IF EXISTS archive_zip_key,
    DROP COLUMN IF EXISTS archive_zip_bytes,
    DROP COLUMN IF EXISTS archived_at;
