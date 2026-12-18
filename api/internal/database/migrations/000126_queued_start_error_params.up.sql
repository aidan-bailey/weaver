-- The params of a failed queued start's error key ({message} for loom_rejected,
-- {count}, {max}, {agent}), so the Agent tab can fill the key's placeholders.
-- NULL when the key has none; a new move clears it with the error.
ALTER TABLE agent_session_queued_starts ADD COLUMN error_params JSONB;
