-- Item conversations have no General home to fall back to: drop them, and
-- their messages cascade.
DELETE FROM assistant_conversations WHERE work_item_id IS NOT NULL;

CREATE INDEX idx_assistant_messages_user ON assistant_messages (user_id, id);
DROP INDEX idx_assistant_messages_conversation;
ALTER TABLE assistant_messages DROP CONSTRAINT fk_assistant_messages_conversation;
ALTER TABLE assistant_messages DROP COLUMN conversation_id;

COMMENT ON TABLE assistant_conversations IS NULL;
ALTER TABLE assistant_conversations DROP CONSTRAINT uq_assistant_conversations_user_item;
ALTER TABLE assistant_conversations
    DROP COLUMN last_active_at,
    DROP COLUMN closed_at,
    DROP COLUMN work_item_id;

ALTER TABLE assistant_conversations DROP CONSTRAINT assistant_conversations_pkey;
ALTER TABLE assistant_conversations ADD PRIMARY KEY (user_id);
ALTER TABLE assistant_conversations DROP COLUMN id;
