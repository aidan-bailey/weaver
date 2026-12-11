ALTER TABLE projects ADD COLUMN home_source_repository_id UUID;
ALTER TABLE projects ADD CONSTRAINT projects_home_source_repository_fkey
    FOREIGN KEY (id, home_source_repository_id)
    REFERENCES project_source_repositories (project_id, source_repository_id)
    ON DELETE SET NULL (home_source_repository_id);

ALTER TABLE workflow_transition_actions ADD COLUMN allow_home_repo BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_home_repo_start
    CHECK (NOT allow_home_repo OR action_type = 'start_session');

-- A start queued behind a closing session (ADEVT-746) keeps the action's switch.
ALTER TABLE agent_session_queued_starts ADD COLUMN allow_home_repo BOOLEAN NOT NULL DEFAULT false;
