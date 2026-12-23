-- The four "needs a person" switches (ADEVT-1610): while one is on, a session agent's own user
-- can't do that act in the project. All four are on for every project, old and new.
ALTER TABLE projects
    ADD COLUMN agent_wall_merge BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN agent_wall_push BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN agent_wall_done BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN agent_wall_delete BOOLEAN NOT NULL DEFAULT true;

COMMENT ON COLUMN projects.agent_wall_merge IS 'landing a session''s branch needs a person';
COMMENT ON COLUMN projects.agent_wall_push IS 'pushing a session''s branch needs a person';
COMMENT ON COLUMN projects.agent_wall_done IS 'finishing or cancelling an item needs a person';
COMMENT ON COLUMN projects.agent_wall_delete IS 'deleting needs a person';
