-- Agent place (ADEVT-950): an agent runs in one place, the Weaver assistant's
-- chat or a loom session. Every agent so far is a chat agent. A session
-- agent's account and permission mode say how loom starts its session; a chat
-- agent has neither.
ALTER TABLE assistant_agents
    ADD COLUMN place TEXT NOT NULL DEFAULT 'chat',
    ADD COLUMN account TEXT,
    ADD COLUMN permission_mode TEXT,
    ADD CONSTRAINT assistant_agents_place_check CHECK (place IN ('chat', 'session')),
    ADD CONSTRAINT assistant_agents_session_fields CHECK (place = 'session' OR (account IS NULL AND permission_mode IS NULL));

COMMENT ON COLUMN assistant_agents.place IS 'chat: runs in the assistant''s chat; session: runs as a loom session';
COMMENT ON COLUMN assistant_agents.account IS 'a session agent''s loom account; NULL: the default account';
COMMENT ON COLUMN assistant_agents.permission_mode IS 'a session agent''s permission mode; NULL: loom''s default';
