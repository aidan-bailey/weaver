-- Undo 000115, but only while the seeded skill is untouched at version 1: an admin's edit or
-- delete survives the rollback. The versions go first, since they reference the skill.
-- created_by IS NULL keeps an admin's skill of this name, which the up skipped, through a rollback.
DELETE FROM assistant_skill_versions
WHERE skill_id IN (
    SELECT id FROM assistant_skills
    WHERE scope = 'global' AND name = 'superpowers-workflow' AND current_version = 1 AND deleted_at IS NULL
        AND created_by IS NULL
);
DELETE FROM assistant_skills
WHERE scope = 'global' AND name = 'superpowers-workflow' AND current_version = 1 AND deleted_at IS NULL
    AND created_by IS NULL;
