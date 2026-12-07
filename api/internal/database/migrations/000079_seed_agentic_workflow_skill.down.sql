-- Undo 000079, but only while the seeded skill is untouched at version 1: an admin's edit or
-- delete survives the rollback. The versions go first, since they reference the skill.
DELETE FROM assistant_skill_versions
WHERE skill_id IN (
    SELECT id FROM assistant_skills
    WHERE scope = 'global' AND name = 'agentic-workflow' AND current_version = 1 AND deleted_at IS NULL
);
DELETE FROM assistant_skills
WHERE scope = 'global' AND name = 'agentic-workflow' AND current_version = 1 AND deleted_at IS NULL;
