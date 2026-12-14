DROP INDEX IF EXISTS idx_assistant_conversations_api_key;
ALTER TABLE comments DROP COLUMN IF EXISTS via_agent_id;
