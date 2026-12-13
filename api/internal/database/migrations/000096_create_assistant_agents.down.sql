DROP INDEX uq_assistant_conversations_user_item_agent;
-- The old shape holds one chat per user and item: only the Assistant's stay.
DELETE FROM assistant_conversations
 WHERE agent_id <> (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin);
CREATE UNIQUE INDEX uq_assistant_conversations_user_item
    ON assistant_conversations (user_id, work_item_id) NULLS NOT DISTINCT WHERE NOT temporary;
ALTER TABLE assistant_conversations DROP COLUMN agent_id;
DROP TABLE assistant_agents;
