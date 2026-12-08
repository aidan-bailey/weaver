DELETE FROM assistant_conversations WHERE temporary;

DROP INDEX uq_assistant_conversations_user_item;
ALTER TABLE assistant_conversations
    ADD CONSTRAINT uq_assistant_conversations_user_item UNIQUE NULLS NOT DISTINCT (user_id, work_item_id);

ALTER TABLE assistant_conversations DROP COLUMN temporary;
