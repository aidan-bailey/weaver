-- The built-in Designer (ADEVT-877). Its key, tool set and rule come from code
-- (api/internal/assistant/agents.go); its model and effort are the row's, which
-- an admin may change. A custom agent that already holds the key keeps its row,
-- chats and runs under a new key: everything points at an agent by id.
UPDATE assistant_agents
SET key = 'designer-' || substr(id::text, 1, 8), updated_at = now()
WHERE key = 'designer' AND NOT builtin AND deleted_at IS NULL;

INSERT INTO assistant_agents (key, name, description, icon, tool_set, unattended_rule, model, effort, builtin)
VALUES ('designer', 'Designer', 'Turns a work item into an approved spec', 'pen-tool', 'author', 'own_item', 'opus', 'xhigh', true);

COMMENT ON COLUMN assistant_agents.unattended_rule IS 'off, read_only, standard or own_item; a built-in agent''s comes from code';
