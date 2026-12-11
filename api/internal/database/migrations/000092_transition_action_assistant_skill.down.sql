-- Skill actions have no earlier form, so they go with the column.
DELETE FROM workflow_transition_actions WHERE action_type = 'run_assistant_skill';

ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_type_policy;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_type_policy CHECK (
    (action_type = 'start_session'  AND session_policy IN ('new', 'reuse_or_new') AND prompt IS NOT NULL) OR
    (action_type = 'prompt_session' AND session_policy IN ('reuse', 'reuse_or_new') AND prompt IS NOT NULL) OR
    (action_type = 'end_session'    AND session_policy = 'end')
);

ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_session_policy_check;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_session_policy_check
    CHECK (session_policy IN ('new', 'reuse', 'reuse_or_new', 'end'));

ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_action_type_check;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_action_type_check
    CHECK (action_type IN ('start_session', 'prompt_session', 'end_session'));

ALTER TABLE workflow_transition_actions DROP COLUMN skill_name;
