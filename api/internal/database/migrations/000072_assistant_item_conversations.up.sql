-- One General conversation per user plus one per work item. A conversation
-- gets its own id: the existing (General) row keeps id = user_id, so its
-- Claude session, key and transcript carry over untouched.
ALTER TABLE assistant_conversations ADD COLUMN id UUID;
UPDATE assistant_conversations SET id = user_id;
ALTER TABLE assistant_conversations ALTER COLUMN id SET NOT NULL;
ALTER TABLE assistant_conversations DROP CONSTRAINT assistant_conversations_pkey;
ALTER TABLE assistant_conversations ADD PRIMARY KEY (id);

ALTER TABLE assistant_conversations
    ADD COLUMN work_item_id    UUID NULL REFERENCES work_items(id) ON DELETE CASCADE,
    ADD COLUMN closed_at       TIMESTAMPTZ NULL,
    ADD COLUMN last_active_at  TIMESTAMPTZ NOT NULL DEFAULT now();

-- NULLS NOT DISTINCT keeps a user to one General (work_item_id NULL) row.
ALTER TABLE assistant_conversations
    ADD CONSTRAINT uq_assistant_conversations_user_item UNIQUE NULLS NOT DISTINCT (user_id, work_item_id);

COMMENT ON TABLE assistant_conversations IS 'one General conversation per user plus one per work item';

-- The transcript belongs to a conversation, not a user.
ALTER TABLE assistant_messages ADD COLUMN conversation_id UUID;
UPDATE assistant_messages SET conversation_id = user_id;
ALTER TABLE assistant_messages ALTER COLUMN conversation_id SET NOT NULL;
ALTER TABLE assistant_messages
    ADD CONSTRAINT fk_assistant_messages_conversation
    FOREIGN KEY (conversation_id) REFERENCES assistant_conversations(id) ON DELETE CASCADE;
CREATE INDEX idx_assistant_messages_conversation ON assistant_messages (conversation_id, id);
DROP INDEX idx_assistant_messages_user;
