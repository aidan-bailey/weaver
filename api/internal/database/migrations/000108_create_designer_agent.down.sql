-- Everything that points at the built-in Designer goes or moves first, then its
-- row. The custom agent the up migration renamed keeps its new key.
UPDATE comments SET via_agent_id = NULL
WHERE via_agent_id = (SELECT id FROM assistant_agents WHERE key = 'designer' AND builtin);

DELETE FROM workflow_transition_actions
WHERE agent_id = (SELECT id FROM assistant_agents WHERE key = 'designer' AND builtin);

-- A run keeps its agent_name, so it still reads "Designer".
UPDATE assistant_runs
SET agent_id = (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin)
WHERE agent_id = (SELECT id FROM assistant_agents WHERE key = 'designer' AND builtin);

-- A chat's key goes with it, as the service deletes it when a chat ends: the
-- startup sweep finds keys only through chat rows, so a key left here would
-- stay valid with nothing to revoke it.
DELETE FROM api_keys
WHERE id IN (SELECT api_key_id FROM assistant_conversations
             WHERE api_key_id IS NOT NULL
               AND agent_id = (SELECT id FROM assistant_agents WHERE key = 'designer' AND builtin));

-- Messages and screens cascade; a run's conversation_id goes NULL.
DELETE FROM assistant_conversations
WHERE agent_id = (SELECT id FROM assistant_agents WHERE key = 'designer' AND builtin);

DELETE FROM assistant_agents WHERE key = 'designer' AND builtin;

-- own_item is unknown to an older build; read_only is the nearest rule it knows
-- that still runs.
UPDATE assistant_agents SET unattended_rule = 'read_only' WHERE unattended_rule = 'own_item';
-- A run records the rule it started under, and one an older build reattaches
-- would be refused every call under a rule it doesn't know.
UPDATE assistant_runs SET unattended_rule = 'read_only' WHERE unattended_rule = 'own_item';

COMMENT ON COLUMN assistant_agents.unattended_rule IS 'off, read_only or standard; a built-in agent''s comes from code';
