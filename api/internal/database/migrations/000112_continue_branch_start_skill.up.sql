-- A start_session action may continue the branch of the item's last session.
ALTER TABLE workflow_transition_actions ADD COLUMN continue_branch BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_continue_branch_start
    CHECK (NOT continue_branch OR action_type = 'start_session');
-- A start queued behind a closing session keeps the action's switch.
ALTER TABLE agent_session_queued_starts ADD COLUMN continue_branch BOOLEAN NOT NULL DEFAULT false;

-- A start_session may carry a skill, whose body follows its prompt.
ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_type_policy;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_type_policy CHECK (
    (action_type = 'start_session'  AND session_policy IN ('new', 'reuse_or_new') AND prompt IS NOT NULL AND agent_id IS NULL) OR
    (action_type = 'prompt_session' AND session_policy IN ('reuse', 'reuse_or_new') AND prompt IS NOT NULL AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'end_session'    AND session_policy = 'end' AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'run_agent' AND session_policy = 'item_chat' AND agent_id IS NOT NULL AND (skill_name IS NOT NULL OR prompt IS NOT NULL) AND NOT post_output_as_comment AND context_fields = '{}')
);
