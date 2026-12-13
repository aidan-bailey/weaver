-- Assistant agents (ADEVT-915): the named profiles Weaver's assistant runner
-- runs. A built-in agent's key, tool set and unattended rule come from code
-- (api/internal/assistant/agents.go), and its instructions are stored only
-- once an admin edits them. Everything that points at an agent stores its id.
CREATE TABLE assistant_agents (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    key             TEXT NOT NULL,
    name            TEXT NOT NULL,
    description     TEXT NOT NULL,
    icon            TEXT NOT NULL,
    instructions    TEXT,
    tool_set        TEXT NOT NULL,
    unattended_rule TEXT NOT NULL DEFAULT 'off',
    model           TEXT,
    effort          TEXT,
    builtin         BOOLEAN NOT NULL DEFAULT false,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at      TIMESTAMPTZ,
    CONSTRAINT assistant_agents_custom_has_instructions CHECK (builtin OR instructions IS NOT NULL),
    CONSTRAINT assistant_agents_builtin_kept CHECK (NOT builtin OR deleted_at IS NULL)
);

-- A deleted agent frees its key.
CREATE UNIQUE INDEX uq_assistant_agents_key ON assistant_agents (key) WHERE deleted_at IS NULL;

COMMENT ON COLUMN assistant_agents.instructions IS 'NULL: a built-in agent running its default instructions from code';
COMMENT ON COLUMN assistant_agents.tool_set IS 'a name of assistant.ToolSets; a built-in agent''s comes from code';
COMMENT ON COLUMN assistant_agents.unattended_rule IS 'off, read_only or standard; a built-in agent''s comes from code';

INSERT INTO assistant_agents (key, name, description, icon, tool_set, unattended_rule, builtin)
VALUES ('assistant', 'Assistant', 'The general assistant', 'sparkles', 'assistant', 'standard', true);

-- Every chat so far is the Assistant's. General and temp chats always are.
ALTER TABLE assistant_conversations ADD COLUMN agent_id UUID REFERENCES assistant_agents(id);
UPDATE assistant_conversations SET agent_id = (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin);
ALTER TABLE assistant_conversations ALTER COLUMN agent_id SET NOT NULL;

-- One chat per user, item and agent; still one General chat per user.
DROP INDEX uq_assistant_conversations_user_item;
CREATE UNIQUE INDEX uq_assistant_conversations_user_item_agent
    ON assistant_conversations (user_id, work_item_id, agent_id) NULLS NOT DISTINCT WHERE NOT temporary;
