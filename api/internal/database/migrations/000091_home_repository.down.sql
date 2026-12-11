ALTER TABLE agent_session_queued_starts DROP COLUMN allow_home_repo;
ALTER TABLE workflow_transition_actions DROP COLUMN allow_home_repo;
ALTER TABLE projects DROP COLUMN home_source_repository_id;
