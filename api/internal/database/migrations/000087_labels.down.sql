-- Lossy once labels exist above project level: colours, descriptions and
-- scopes are gone, and two repositories' same-named labels become one string.
ALTER TABLE work_items ADD COLUMN labels TEXT[] NOT NULL DEFAULT '{}';
UPDATE work_items wi SET labels = s.names
FROM (SELECT wil.work_item_id, array_agg(DISTINCT l.name ORDER BY l.name) AS names
      FROM work_item_labels wil JOIN labels l ON l.id = wil.label_id
      GROUP BY wil.work_item_id) s
WHERE wi.id = s.work_item_id;
CREATE INDEX idx_work_items_labels ON work_items USING GIN(labels) WHERE deleted_at IS NULL;
DROP TABLE work_item_labels;
DROP TABLE labels;
