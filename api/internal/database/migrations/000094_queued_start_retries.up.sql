-- Queued agent starts that retry when loom is unreachable (ADEVT-867).
--
-- A queued start no longer always waits for a closing session: a start that
-- waits only for loom to answer has no session to anchor to (after_session_id
-- may be NULL), and a deleted session leaves the start in place. wait_for says
-- what the row waits for: the anchor session to be closed ('closed') or to be
-- able to take a prompt ('ready'). attempts, next_attempt_at, retry_until and
-- retry_error are the retry's backoff; the worker writes them.
ALTER TABLE agent_session_queued_starts
    ALTER COLUMN after_session_id DROP NOT NULL,
    ADD COLUMN wait_for        TEXT NOT NULL DEFAULT 'closed' CHECK (wait_for IN ('closed', 'ready')),
    ADD COLUMN attempts        INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN next_attempt_at TIMESTAMPTZ,
    ADD COLUMN retry_until     TIMESTAMPTZ,
    ADD COLUMN retry_error     TEXT;

ALTER TABLE agent_session_queued_starts
    DROP CONSTRAINT agent_session_queued_starts_after_session_id_fkey,
    ADD CONSTRAINT agent_session_queued_starts_after_session_id_fkey
        FOREIGN KEY (after_session_id) REFERENCES loom_sessions(id) ON DELETE SET NULL;

-- The mark a queued start puts on the session row it creates, so a start whose
-- answer never arrived can find the session again. No foreign key: the queued
-- start may be replaced or deleted before the session row.
-- pending_key_ids are agent keys minted for a start that loom has not yet
-- confirmed; they are revoked when the session ends.
ALTER TABLE loom_sessions
    ADD COLUMN queued_start_id UUID,
    ADD COLUMN pending_key_ids UUID[] NOT NULL DEFAULT '{}';

CREATE INDEX idx_loom_sessions_queued_start ON loom_sessions (queued_start_id) WHERE queued_start_id IS NOT NULL;
