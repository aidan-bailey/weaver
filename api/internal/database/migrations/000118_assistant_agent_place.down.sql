-- A session agent has no place in a schema without places: soft-delete it
-- first, so no chat-only code meets it as a chat agent. A built-in is never
-- deleted (assistant_agents_builtin_kept) and is always a chat agent.
UPDATE assistant_agents SET deleted_at = now(), updated_at = now()
WHERE place = 'session' AND deleted_at IS NULL AND NOT builtin;

ALTER TABLE assistant_agents
    DROP CONSTRAINT assistant_agents_session_fields,
    DROP CONSTRAINT assistant_agents_place_check,
    DROP COLUMN permission_mode,
    DROP COLUMN account,
    DROP COLUMN place;
