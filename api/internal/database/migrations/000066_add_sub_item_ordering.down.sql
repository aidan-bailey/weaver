ALTER TABLE work_item_relations DROP CONSTRAINT IF EXISTS work_item_relations_relation_type_check;
ALTER TABLE work_item_relations ADD CONSTRAINT work_item_relations_relation_type_check
    CHECK (relation_type IN ('blocks', 'blocked_by', 'relates_to', 'duplicates', 'caused_by', 'parent_of', 'child_of'));

DROP INDEX IF EXISTS idx_work_items_parent_pos;
CREATE INDEX idx_work_items_parent ON work_items(parent_id) WHERE deleted_at IS NULL;

ALTER TABLE work_items DROP COLUMN IF EXISTS parent_position;
