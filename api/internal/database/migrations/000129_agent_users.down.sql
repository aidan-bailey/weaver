-- Undo 000129. Without the kind an agent user would be read as a person, so agent users go, and
-- their project memberships with them.
DELETE FROM project_members WHERE user_id IN (SELECT id FROM users WHERE kind = 'agent');
DELETE FROM users WHERE kind = 'agent';

DROP INDEX uq_users_agent_id;
ALTER TABLE users
    DROP CONSTRAINT users_agent_kind_check,
    DROP CONSTRAINT users_kind_check,
    DROP COLUMN agent_id,
    DROP COLUMN kind;
