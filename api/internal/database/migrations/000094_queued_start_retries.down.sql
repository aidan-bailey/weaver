-- Dropping pending_key_ids does not revoke the agent keys it lists: each stays
-- valid until it expires (30 days after it was minted). To revoke them, run
-- this before rolling back:
--   DELETE FROM api_keys WHERE id IN
--       (SELECT unnest(pending_key_ids) FROM loom_sessions);
DROP INDEX IF EXISTS idx_loom_sessions_queued_start;
ALTER TABLE loom_sessions
    DROP COLUMN pending_key_ids,
    DROP COLUMN queued_start_id;

-- A start with no anchor session cannot exist in the old schema.
DELETE FROM agent_session_queued_starts WHERE after_session_id IS NULL;

ALTER TABLE agent_session_queued_starts
    DROP CONSTRAINT agent_session_queued_starts_after_session_id_fkey,
    ADD CONSTRAINT agent_session_queued_starts_after_session_id_fkey
        FOREIGN KEY (after_session_id) REFERENCES loom_sessions(id) ON DELETE CASCADE;

ALTER TABLE agent_session_queued_starts
    ALTER COLUMN after_session_id SET NOT NULL,
    DROP COLUMN retry_error,
    DROP COLUMN retry_until,
    DROP COLUMN next_attempt_at,
    DROP COLUMN attempts,
    DROP COLUMN wait_for;
