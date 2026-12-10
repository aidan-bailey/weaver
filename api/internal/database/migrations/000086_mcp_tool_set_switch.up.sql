-- ADEVT-479: the MCP server's 76 tools are replaced by 21 broader ones in this release, and no old
-- tool name is left. Two things the database holds would still lead a model to the old tools.

-- 1. The /agentic-workflow skill 000079 seeded names `list_workflows` and `get_workflow`. Rewrite it
--    to the new tools as a new version with no editor, as the seed has none, but only where its body
--    is still byte-identical to the seeded text: a skill an admin edited or deleted stays as it is.
WITH s AS (
    UPDATE assistant_skills
    SET body = $new$Help an admin set up the agentic actions on a system-wide workflow: what runs when someone moves a
work item across a transition. Every change you make waits for the admin's approval.

1. Work out the workflow: the one in the page context (the agentic actions page names it), or the
   one the admin names. Otherwise call `get_workflows` with no arguments to list them, and ask
   which. Actions attach only to system-wide workflows: if it belongs to a project, say so and
   stop.
2. Call `get_workflows` with that workflow before suggesting anything. It returns the statuses,
   the transitions with their IDs, each transition's actions, and the valid action types, session
   policies, context fields and placeholders. Use only what it lists.
3. To propose actions for the whole workflow, first show the plan as a table: transition, action
   type, session policy, context fields, and a one-line summary of the prompt. Change nothing until
   the admin says yes. Then save each transition's actions with one `save_transition_actions`
   call: its approval card lists every action the call changes.
4. To write or improve one action's prompt, show the new prompt in full and say what changed and
   why before you update it.
5. Follow how work moves: start a session where work begins (e.g. Open → In Progress), prompt that
   session as work moves on (In Progress → In Review), and end it where work finishes
   (In Review → Done). Prefer `reuse_or_new` for moves backwards (In Review → In Progress), so the
   rework prompt still runs if the session has ended. Point out transitions that skip a step
   (Open → Done): they need their own action, or nothing runs.
6. Keep prompts focused. A `{{placeholder}}` puts a field in the prompt's text; a ticked context
   field is appended under "Work item context" instead, so don't do both for one field. Tick only
   what the agent needs: a long description or comment thread can make the prompt too large to send
   (`transition_action_prompt_too_large`). A start_session action already shows the title and
   description. At most one action per transition can post its output as a comment.
7. If the server rejects a change (an unknown placeholder, a policy that doesn't fit the type, a
   prompt over the limit), fix it and try again. If you can't, tell the admin why.
8. When the admin wants an action gone but might want it back, offer to switch it off
   (`enabled: false`) instead of deleting it.
9. Finish with a short summary of what changed, and link the workflow's agentic actions page when
   the page context gives its address.
$new$,
        current_version = current_version + 1,
        updated_at = now()
    WHERE scope = 'global' AND name = 'agentic-workflow' AND deleted_at IS NULL
        AND body = $old$Help an admin set up the agentic actions on a system-wide workflow: what runs when someone moves a
work item across a transition. Every change you make waits for the admin's approval.

1. Work out the workflow: the one in the page context (the agentic actions page names it), or the
   one the admin names. Otherwise call `list_workflows` and ask which. Actions attach only to
   system-wide workflows: if it belongs to a project, say so and stop.
2. Call `get_workflow` before suggesting anything. It returns the statuses, the transitions with
   their IDs, each transition's actions, and the valid action types, session policies, context
   fields and placeholders. Use only what it lists.
3. To propose actions for the whole workflow, first show the plan as a table: transition, action
   type, session policy, context fields, and a one-line summary of the prompt. Change nothing until
   the admin says yes. Then make the changes one at a time, so each gets its own approval.
4. To write or improve one action's prompt, show the new prompt in full and say what changed and
   why before you update it.
5. Follow how work moves: start a session where work begins (e.g. Open → In Progress), prompt that
   session as work moves on (In Progress → In Review), and end it where work finishes
   (In Review → Done). Prefer `reuse_or_new` for moves backwards (In Review → In Progress), so the
   rework prompt still runs if the session has ended. Point out transitions that skip a step
   (Open → Done): they need their own action, or nothing runs.
6. Keep prompts focused. A `{{placeholder}}` puts a field in the prompt's text; a ticked context
   field is appended under "Work item context" instead, so don't do both for one field. Tick only
   what the agent needs: a long description or comment thread can make the prompt too large to send
   (`transition_action_prompt_too_large`). A start_session action already shows the title and
   description. At most one action per transition can post its output as a comment.
7. If the server rejects a change (an unknown placeholder, a policy that doesn't fit the type, a
   prompt over the limit), fix it and try again. If you can't, tell the admin why.
8. When the admin wants an action gone but might want it back, offer to switch it off
   (`enabled: false`) instead of deleting it.
9. Finish with a short summary of what changed, and link the workflow's agentic actions page when
   the page context gives its address.
$old$
    RETURNING id, current_version, name, description, body
)
INSERT INTO assistant_skill_versions (skill_id, version, name, description, body)
SELECT id, current_version, name, description, body FROM s;

-- 2. Claude Code resends a conversation's first system prompt on every resume, and that prompt names
--    the old tools. Forget every chat's Claude session, so its next message starts a new one. The
--    transcript (assistant_messages) stays; the assistant no longer remembers it.
UPDATE assistant_conversations SET claude_session_id = NULL WHERE claude_session_id IS NOT NULL;
