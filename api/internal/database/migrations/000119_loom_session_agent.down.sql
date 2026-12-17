DROP INDEX idx_loom_sessions_pending_keys;
ALTER TABLE agent_session_queued_starts DROP COLUMN agent_id;
ALTER TABLE loom_sessions DROP COLUMN agent_id;
