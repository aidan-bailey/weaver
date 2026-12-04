-- Agentic transition actions (ADEVT-117): what runs when a human moves a work
-- item across a workflow transition. Actions attach only to transitions of
-- system-wide workflows (project_id IS NULL); TransitionActionService enforces
-- that, since a CHECK cannot look at another table.
CREATE TABLE workflow_transition_actions (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    transition_id          UUID NOT NULL REFERENCES workflow_transitions(id) ON DELETE CASCADE,
    action_type            TEXT NOT NULL CHECK (action_type IN ('start_session', 'prompt_session', 'end_session')),
    -- A template whose {{placeholders}} are filled in when the action runs.
    prompt                 TEXT,
    -- The work item data sent along with the prompt (title, comments, ...).
    context_fields         TEXT[] NOT NULL DEFAULT '{}',
    session_policy         TEXT NOT NULL CHECK (session_policy IN ('new', 'reuse', 'reuse_or_new', 'end')),
    post_output_as_comment BOOLEAN NOT NULL DEFAULT true,
    enabled                BOOLEAN NOT NULL DEFAULT true,
    position               INTEGER NOT NULL DEFAULT 0 CHECK (position >= 0),
    created_by             UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- The combinations the service accepts, held here too so no write path
    -- can store an action the trigger engine cannot run.
    CONSTRAINT workflow_transition_actions_type_policy CHECK (
        (action_type = 'start_session'  AND session_policy IN ('new', 'reuse_or_new') AND prompt IS NOT NULL) OR
        (action_type = 'prompt_session' AND session_policy IN ('reuse', 'reuse_or_new') AND prompt IS NOT NULL) OR
        (action_type = 'end_session'    AND session_policy = 'end')
    )
);

CREATE INDEX idx_workflow_transition_actions_transition ON workflow_transition_actions (transition_id, position);
