-- The built-in Planner (ADEVT-952). Its key, tool set and rule come from code
-- (api/internal/assistant/agents.go); its model and effort are the row's, which
-- an admin may change. A custom agent that already holds the key keeps its row,
-- chats and runs under a new key: everything points at an agent by id.
UPDATE assistant_agents
SET key = 'planner-' || substr(id::text, 1, 8), updated_at = now()
WHERE key = 'planner' AND NOT builtin AND deleted_at IS NULL;

INSERT INTO assistant_agents (key, name, description, icon, tool_set, unattended_rule, model, effort, builtin)
VALUES ('planner', 'Planner', 'Turns an approved spec into an implementation plan', 'clipboard-list', 'author', 'own_item', 'opus', 'xhigh', true);
