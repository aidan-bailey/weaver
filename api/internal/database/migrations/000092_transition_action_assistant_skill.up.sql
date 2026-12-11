-- A transition action that runs an assistant skill unattended (ADEVT-774):
-- run_assistant_skill, with the item_chat session policy and the skill's name.
-- It sends no context fields and posts no comment, so the combination check
-- pins both; the other types must name no skill.
ALTER TABLE workflow_transition_actions ADD COLUMN skill_name TEXT;

ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_action_type_check;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_action_type_check
    CHECK (action_type IN ('start_session', 'prompt_session', 'end_session', 'run_assistant_skill'));

ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_session_policy_check;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_session_policy_check
    CHECK (session_policy IN ('new', 'reuse', 'reuse_or_new', 'end', 'item_chat'));

ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_type_policy;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_type_policy CHECK (
    (action_type = 'start_session'  AND session_policy IN ('new', 'reuse_or_new') AND prompt IS NOT NULL AND skill_name IS NULL) OR
    (action_type = 'prompt_session' AND session_policy IN ('reuse', 'reuse_or_new') AND prompt IS NOT NULL AND skill_name IS NULL) OR
    (action_type = 'end_session'    AND session_policy = 'end' AND skill_name IS NULL) OR
    (action_type = 'run_assistant_skill' AND session_policy = 'item_chat' AND skill_name IS NOT NULL AND NOT post_output_as_comment AND context_fields = '{}')
);
