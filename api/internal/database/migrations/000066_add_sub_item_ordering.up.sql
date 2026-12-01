ALTER TABLE work_items ADD COLUMN parent_position INTEGER NOT NULL DEFAULT 0;

DROP INDEX IF EXISTS idx_work_items_parent;
CREATE INDEX idx_work_items_parent_pos ON work_items(parent_id, parent_position) WHERE deleted_at IS NULL;

DO $$
DECLARE
    rec RECORD;
    p_id UUID;
    c_id UUID;
    p_ns UUID;
    c_ns UUID;
    c_parent UUID;
    has_cycle BOOLEAN;
    anc_depth INTEGER;
    desc_depth INTEGER;
    next_pos INTEGER;
BEGIN
    FOR rec IN
        SELECT id, source_id, target_id, relation_type
        FROM work_item_relations
        WHERE relation_type IN ('parent_of', 'child_of')
        ORDER BY created_at ASC, id ASC
    LOOP
        IF rec.relation_type = 'parent_of' THEN
            p_id := rec.source_id;
            c_id := rec.target_id;
        ELSE
            p_id := rec.target_id;
            c_id := rec.source_id;
        END IF;

        IF p_id = c_id THEN
            CONTINUE;
        END IF;

        SELECT pr.namespace_id INTO p_ns
        FROM work_items wi
        JOIN projects pr ON pr.id = wi.project_id
        WHERE wi.id = p_id AND wi.deleted_at IS NULL AND pr.deleted_at IS NULL;

        IF NOT FOUND THEN
            CONTINUE;
        END IF;

        SELECT pr.namespace_id, wi.parent_id INTO c_ns, c_parent
        FROM work_items wi
        JOIN projects pr ON pr.id = wi.project_id
        WHERE wi.id = c_id AND wi.deleted_at IS NULL AND pr.deleted_at IS NULL;

        IF NOT FOUND THEN
            CONTINUE;
        END IF;

        IF p_ns IS NULL OR c_ns IS NULL OR p_ns != c_ns OR c_parent IS NOT NULL THEN
            CONTINUE;
        END IF;

        WITH RECURSIVE ancestors AS (
            SELECT wi.id, wi.parent_id, 1 AS depth, ARRAY[wi.id] AS path
            FROM work_items wi
            WHERE wi.id = p_id AND wi.deleted_at IS NULL
            UNION ALL
            SELECT wi.id, wi.parent_id, a.depth + 1, a.path || wi.id
            FROM work_items wi
            JOIN ancestors a ON wi.id = a.parent_id
            WHERE wi.deleted_at IS NULL AND NOT (wi.id = ANY(a.path))
        )
        SELECT
            COALESCE(BOOL_OR(id = c_id), FALSE),
            COALESCE(MAX(depth), 0)
        INTO has_cycle, anc_depth
        FROM ancestors;

        IF has_cycle THEN
            CONTINUE;
        END IF;

        WITH RECURSIVE descendants AS (
            SELECT wi.id, 0 AS depth, ARRAY[wi.id] AS path
            FROM work_items wi
            WHERE wi.id = c_id AND wi.deleted_at IS NULL
            UNION ALL
            SELECT wi.id, d.depth + 1, d.path || wi.id
            FROM work_items wi
            JOIN descendants d ON wi.parent_id = d.id
            WHERE wi.deleted_at IS NULL AND NOT (wi.id = ANY(d.path))
        )
        SELECT COALESCE(MAX(depth), 0)
        INTO desc_depth
        FROM descendants;

        IF anc_depth + 1 + desc_depth > 8 THEN
            CONTINUE;
        END IF;

        SELECT COALESCE(MAX(parent_position) + 1, 0)
        INTO next_pos
        FROM work_items
        WHERE parent_id = p_id AND deleted_at IS NULL;

        UPDATE work_items
        SET parent_id = p_id,
            parent_position = next_pos
        WHERE id = c_id;
    END LOOP;
END $$;

DELETE FROM work_item_relations WHERE relation_type IN ('parent_of', 'child_of');

ALTER TABLE work_item_relations DROP CONSTRAINT IF EXISTS work_item_relations_relation_type_check;
ALTER TABLE work_item_relations ADD CONSTRAINT work_item_relations_relation_type_check
    CHECK (relation_type IN ('blocks', 'blocked_by', 'relates_to', 'duplicates', 'caused_by'));
