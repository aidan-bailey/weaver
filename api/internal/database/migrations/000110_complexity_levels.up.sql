-- Complexity becomes a level (low, medium, high, xhigh) or NULL. No number maps
-- onto a level, so every existing value is cleared; first one system event per
-- item records the number, so the item's activity shows what to re-set. The
-- events take the table's default (v4) id: the timeline orders by created_at.
INSERT INTO work_item_events (work_item_id, actor_id, actor_type, event_type, field_name, old_value, new_value)
SELECT id, NULL, 'system_key', 'complexity_cleared', 'complexity', complexity::text, NULL
FROM work_items
WHERE complexity IS NOT NULL;

ALTER TABLE work_items ALTER COLUMN complexity TYPE TEXT USING NULL;

ALTER TABLE work_items ADD CONSTRAINT work_items_complexity_check
    CHECK (complexity IN ('low', 'medium', 'high', 'xhigh'));
