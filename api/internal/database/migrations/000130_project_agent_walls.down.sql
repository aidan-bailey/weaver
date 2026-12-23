-- Undo 000130.
ALTER TABLE projects
    DROP COLUMN agent_wall_delete,
    DROP COLUMN agent_wall_done,
    DROP COLUMN agent_wall_push,
    DROP COLUMN agent_wall_merge;
