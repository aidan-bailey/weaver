-- run_agent (ADEVT-919): a transition action runs any assistant agent, not only
-- the Assistant, so an action and a run each name their agent by row id, as
-- every other reference to an agent does (000097). The action type
-- run_assistant_skill becomes run_agent, which may carry a skill, a prompt or
-- both.
ALTER TABLE workflow_transition_actions ADD COLUMN agent_id UUID REFERENCES assistant_agents(id);

-- The two checks name the old type, so they go before the rows move and come
-- back, with run_agent in its place, after.
ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_type_policy;
ALTER TABLE workflow_transition_actions DROP CONSTRAINT workflow_transition_actions_action_type_check;

-- Every stored skill action ran the Assistant's skill, so it now names the Assistant.
UPDATE workflow_transition_actions
SET action_type = 'run_agent',
    agent_id = (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin)
WHERE action_type = 'run_assistant_skill';

ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_action_type_check
    CHECK (action_type IN ('start_session', 'prompt_session', 'end_session', 'run_agent'));

-- A run_agent action names its agent and carries a skill, a prompt or both; it
-- sends no context fields and posts no comment. The session types name no agent.
ALTER TABLE workflow_transition_actions ADD CONSTRAINT workflow_transition_actions_type_policy CHECK (
    (action_type = 'start_session'  AND session_policy IN ('new', 'reuse_or_new') AND prompt IS NOT NULL AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'prompt_session' AND session_policy IN ('reuse', 'reuse_or_new') AND prompt IS NOT NULL AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'end_session'    AND session_policy = 'end' AND skill_name IS NULL AND agent_id IS NULL) OR
    (action_type = 'run_agent' AND session_policy = 'item_chat' AND agent_id IS NOT NULL AND (skill_name IS NOT NULL OR prompt IS NOT NULL) AND NOT post_output_as_comment AND context_fields = '{}')
);

-- Deleting an agent, or turning its unattended rule off, is refused while an
-- action names it, and that count runs on this column.
CREATE INDEX idx_workflow_transition_actions_agent ON workflow_transition_actions (agent_id) WHERE agent_id IS NOT NULL;

-- A run keeps its own copy of the agent's id and name, as it does of its skill
-- and statuses, so it reads the same after the agent changes. Every run so far
-- was the Assistant's. A run of a prompt alone has no skill.
ALTER TABLE assistant_runs ADD COLUMN agent_id UUID REFERENCES assistant_agents(id);
ALTER TABLE assistant_runs ADD COLUMN agent_name TEXT;
UPDATE assistant_runs
SET agent_id = a.id, agent_name = a.name
FROM assistant_agents a
WHERE a.key = 'assistant' AND a.builtin;
ALTER TABLE assistant_runs ALTER COLUMN agent_id SET NOT NULL;
ALTER TABLE assistant_runs ALTER COLUMN agent_name SET NOT NULL;
ALTER TABLE assistant_runs ALTER COLUMN skill_name DROP NOT NULL;

-- The rule a run was judged by, written as it starts, so a reattached run keeps
-- the rule its agent had then. A run that has started ran under the list that
-- was in force before the rules existed, which 'standard' is; a queued run has
-- no rule yet.
ALTER TABLE assistant_runs ADD COLUMN unattended_rule TEXT;
UPDATE assistant_runs SET unattended_rule = 'standard' WHERE state <> 'queued';
