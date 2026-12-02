-- Blocking dependencies: both spellings of a blocking link in one shape, and
-- each live work item's status category. Blocked state is computed from these
-- on read; nothing is stored.

-- A 'blocks' row (source -> target) means source blocks target; a 'blocked_by'
-- row (source -> target) means target blocks source.
CREATE VIEW blocking_edges AS
    SELECT id AS relation_id, source_id AS blocker_id, target_id AS blocked_id
      FROM work_item_relations WHERE relation_type = 'blocks'
    UNION ALL
    SELECT id, target_id, source_id
      FROM work_item_relations WHERE relation_type = 'blocked_by';

-- Status category of every non-deleted work item in a non-deleted project.
-- A status missing from its workflow yields category ''.
CREATE VIEW work_item_categories AS
    SELECT wi.id AS work_item_id, wi.project_id, COALESCE(ws.category, '') AS category
      FROM work_items wi
      JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
      LEFT JOIN project_type_workflows ptw ON ptw.project_id = p.id AND ptw.work_item_type = wi.type
      LEFT JOIN workflow_statuses ws ON ws.workflow_id = COALESCE(ptw.workflow_id, p.default_workflow_id)
                                     AND ws.name = wi.status
     WHERE wi.deleted_at IS NULL;
