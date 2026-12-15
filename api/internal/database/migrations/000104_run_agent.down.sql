-- The old shape holds only the Assistant's skill runs, so the actions and runs
-- it cannot hold go first: a run_agent action with no skill or naming another
-- agent, and a run with no skill or of another agent.
DELETE FROM workflow_transition_actions
WHERE action_type = 'run_agent'
  AND (skill_name IS NULL
       OR agent_id IS DISTINCT FROM (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin));
DELETE FROM assistant_runs
WHERE skill_name IS NULL
   OR agent_id IS DISTINCT FROM (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin);

ALTER TABLE assistant_runs ALTER COLUMN skill_name SET NOT NULL;
ALTER TABLE assistant_runs DROP COLUMN unattended_rule;
ALTER TABLE assistant_runs DROP COLUMN agent_name;
ALTER TABLE assistant_runs DROP COLUMN agent_id;

DROP INDEX idx_workflow_transition_actions_agent;

ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_type_policy;
ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_action_type_check;
UPDATE workflow_transition_actions SET action_type = 'run_assistant_skill' WHERE action_type = 'run_agent';
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_action_type_check
    CHECK (action_type IN ('start_session', 'prompt_session', 'end_session', 'run_assistant_skill'));
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_type_policy CHECK (
    (action_type = 'start_session'  AND session_policy IN ('new', 'reuse_or_new') AND prompt IS NOT NULL AND skill_name IS NULL) OR
    (action_type = 'prompt_session' AND session_policy IN ('reuse', 'reuse_or_new') AND prompt IS NOT NULL AND skill_name IS NULL) OR
    (action_type = 'end_session'    AND session_policy = 'end' AND skill_name IS NULL) OR
    (action_type = 'run_assistant_skill' AND session_policy = 'item_chat' AND skill_name IS NOT NULL AND NOT post_output_as_comment AND context_fields = '{}')
);
ALTER TABLE workflow_transition_actions DROP COLUMN agent_id;
