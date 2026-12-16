-- The assistant agent a loom session runs as (ADEVT-950), and the one a queued
-- start will run as. NULL: no agent, as every session so far. The reference is
-- plain: an agent is soft-deleted (deleted_at), never removed, so a session
-- that ran as a deleted agent still names it.
ALTER TABLE loom_sessions ADD COLUMN agent_id UUID REFERENCES assistant_agents(id);
ALTER TABLE agent_session_queued_starts ADD COLUMN agent_id UUID REFERENCES assistant_agents(id);

-- The lookup of the active sessions that still hold a pending agent key.
CREATE INDEX idx_loom_sessions_pending_keys ON loom_sessions USING gin (pending_key_ids) WHERE ended_at IS NULL;
