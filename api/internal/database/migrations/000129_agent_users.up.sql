-- Agent users (ADEVT-1609): every user has a kind, a person or an agent. An agent user stands
-- for one session agent and names its row; a person names none. The kind is the only thing that
-- tells the two apart, so the database holds both halves of that rule, and one agent has at most
-- one user. Every user so far is a person.
ALTER TABLE users
    ADD COLUMN kind TEXT NOT NULL DEFAULT 'person',
    ADD COLUMN agent_id UUID REFERENCES assistant_agents(id),
    ADD CONSTRAINT users_kind_check CHECK (kind IN ('person', 'agent')),
    ADD CONSTRAINT users_agent_kind_check CHECK ((kind = 'agent') = (agent_id IS NOT NULL));

CREATE UNIQUE INDEX uq_users_agent_id ON users (agent_id) WHERE agent_id IS NOT NULL;

COMMENT ON COLUMN users.kind IS 'person or agent';
COMMENT ON COLUMN users.agent_id IS 'the session agent an agent user stands for; NULL for a person';
