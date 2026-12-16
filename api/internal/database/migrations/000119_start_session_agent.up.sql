-- A start_session action may name a session agent (ADEVT-950): the session it
-- starts runs as that agent. The other types still carry none. Whether the
-- agent is a session agent is the service's check, as run_agent's chat agent is.
ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_type_policy;
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_type_policy CHECK (
    (action_type = 'start_session'  AND session_policy IN ('new', 'reuse_or_new') AND prompt IS NOT NULL) OR
    (action_type = 'prompt_session' AND session_policy IN ('reuse', 'reuse_or_new') AND prompt IS NOT NULL AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'end_session'    AND session_policy = 'end' AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'run_agent' AND session_policy = 'item_chat' AND agent_id IS NOT NULL AND (skill_name IS NOT NULL OR prompt IS NOT NULL) AND NOT post_output_as_comment AND context_fields = '{}')
);
