-- A temp chat is a conversation row flagged temporary: never listed as a tab,
-- deleted when its modal closes (or by the worker's sweep once abandoned).
ALTER TABLE assistant_conversations ADD COLUMN temporary BOOLEAN NOT NULL DEFAULT false;

-- One General (work_item_id NULL) and one row per item per user, as before;
-- temp rows (also work_item_id NULL) are exempt. ON CONFLICT must repeat the
-- predicate (WHERE NOT temporary) to infer this index.
ALTER TABLE assistant_conversations DROP CONSTRAINT uq_assistant_conversations_user_item;
CREATE UNIQUE INDEX uq_assistant_conversations_user_item
    ON assistant_conversations (user_id, work_item_id) NULLS NOT DISTINCT WHERE NOT temporary;

COMMENT ON COLUMN assistant_conversations.temporary IS 'a temp chat: never listed, deleted when closed';
