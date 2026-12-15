-- Everything that points at the built-in Planner goes or moves first, then its
-- row. The custom agent the up migration renamed keeps its new key. The rule
-- own_item and the column's comment stay: the Designer (000108) still uses them.
UPDATE comments SET via_agent_id = NULL
WHERE via_agent_id = (SELECT id FROM assistant_agents WHERE key = 'planner' AND builtin);

DELETE FROM workflow_transition_actions
WHERE agent_id = (SELECT id FROM assistant_agents WHERE key = 'planner' AND builtin);

-- A run keeps its agent_name, so it still reads "Planner".
UPDATE assistant_runs
SET agent_id = (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin)
WHERE agent_id = (SELECT id FROM assistant_agents WHERE key = 'planner' AND builtin);

-- A chat's key goes with it, as the service deletes it when a chat ends: the
-- startup sweep finds keys only through chat rows, so a key left here would
-- stay valid with nothing to revoke it.
DELETE FROM api_keys
WHERE id IN (SELECT api_key_id FROM assistant_conversations
             WHERE api_key_id IS NOT NULL
               AND agent_id = (SELECT id FROM assistant_agents WHERE key = 'planner' AND builtin));

-- Messages and screens cascade; a run's conversation_id goes NULL.
DELETE FROM assistant_conversations
WHERE agent_id = (SELECT id FROM assistant_agents WHERE key = 'planner' AND builtin);

DELETE FROM assistant_agents WHERE key = 'planner' AND builtin;
