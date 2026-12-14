-- "via <agent>" (ADEVT-918). A comment names the assistant agent that wrote it;
-- the agent's rows are soft-deleted only, so the mark outlives a delete.
ALTER TABLE comments ADD COLUMN via_agent_id UUID REFERENCES assistant_agents(id);

-- AuthService.ValidateAPIKey looks up, on every request a user key makes,
-- whether an assistant chat holds the key.
CREATE INDEX idx_assistant_conversations_api_key ON assistant_conversations (api_key_id) WHERE api_key_id IS NOT NULL;
