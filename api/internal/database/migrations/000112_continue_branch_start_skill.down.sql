-- The old check admits no skill on a start_session, so the skills go first.
UPDATE workflow_transition_actions SET skill_name = NULL WHERE action_type = 'start_session';

ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_type_policy;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_type_policy CHECK (
    (action_type = 'start_session'  AND session_policy IN ('new', 'reuse_or_new') AND prompt IS NOT NULL AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'prompt_session' AND session_policy IN ('reuse', 'reuse_or_new') AND prompt IS NOT NULL AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'end_session'    AND session_policy = 'end' AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'run_agent' AND session_policy = 'item_chat' AND agent_id IS NOT NULL AND (skill_name IS NOT NULL OR prompt IS NOT NULL) AND NOT post_output_as_comment AND context_fields = '{}')
);

ALTER TABLE agent_session_queued_starts DROP COLUMN continue_branch;
-- Dropping the column takes workflow_transition_actions_continue_branch_start with it.
ALTER TABLE workflow_transition_actions DROP COLUMN continue_branch;
