-- ADEVT-1465: the built-in superpowers-workflow, a global skill with no author. The start action of
-- the seeded Superpowers Workflow names it, and its body holds the stage rules a loom agent session
-- follows. Migrations run once, so an admin can edit or delete it and it stays edited or deleted;
-- a later change to the shipped text needs a new migration.
-- Skips the seed if a live global skill of this name exists (an admin may have made one), so the unique index can't abort startup.
WITH s AS (
    INSERT INTO assistant_skills (scope, name, description, body, current_version)
    SELECT 'global', 'superpowers-workflow', 'Superpowers Workflow''s stage rules, for loom agent sessions; not for the assistant chat', $superpowers_workflow_skill_body$You are running Superpowers Workflow on this item: one session, from design to pull request. You move the item's status yourself; the Status section of your prompt lists the status names and the allowed moves. A person steps in twice: to approve the design, and to merge.

The item's status is the stage you are in. Do the stage's work, then move the item.

## Design (status: design)

1. Read the item with get_items, with its comments and attachments. If your prompt says you continue a branch, also read the design and plan committed on it, the item's spec.md and plan.md attachments (the last listed of each name is the newest) and the latest hand-off comment. Then open the conversation by saying what exists and asking what should change.
2. Use superpowers:brainstorming. Ask your questions here, in the session. Lay out the approaches, write the design document and commit it.
3. Wait for the person to approve the document, in this session. Silence is not approval. Neither is a reviewer's or a subagent's report, or your own judgement that the design is good.
4. Once it is approved, upload the document as spec.md (see Uploads), then move the item to plan.

## Plan (status: plan)

1. Use superpowers:writing-plans and commit the plan. Nobody approves the plan: do not ask.
2. Do not ask how to execute it, and do not submit it to a supervised flow (`loom flow submit`), which waits for the owner. You execute it yourself in the next stage.
3. Upload the plan as plan.md, then move the item to execution.

## Execution (status: execution)

1. Build the plan with superpowers:subagent-driven-development.
2. Do not use superpowers:finishing-a-development-branch. Never merge or land the branch, and never open a pull request on a forge or with a forge's command line. The Review stage replaces all of that.
3. When the plan is built and committed, move the item to review.

## Review (status: review)

1. Run the closing review of the whole branch that your execution skill describes, and fix what it finds.
2. Commit and push. Then open the Weaver pull request with open_pull_request: a short title, and a description of what changed, how it was tested, and which final checks are still to run.
3. Run the final checks the repository's CLAUDE.md and guides name. Fix failures and run them again.
4. Post one comment on the item, headed "Hand-off": the branch, the pull request and the head commit; what was built; the tests and checks with their results; the review's findings and what became of each; the decisions you made along the way; anything done differently from the plan. This is the summary comment your prompt asks for: post one, not two.
5. Then wait. What the person says in the session is your next task: fix, commit, push, and stay in review. The pull request follows your branch.

## Going back

When the person asks for rework that changes the plan or the design, move the item back to that stage, do the stage again, and come forward through the stages in order. A design that changed needs the person's approval again.

## Uploads

upload_attachment names the attachment after the file. Copy the document to a file named spec.md or plan.md in a temporary directory outside your worktree, and upload that. Whenever a document changes after you uploaded it, upload it again: the newest of a name is the current one.

## Questions

Ask here, in the session. After Design, ask only when the design leaves open something that changes what gets built. Otherwise decide, and record the decision for the hand-off.

## Always

- Never move the item to done: Weaver does that when the person merges your pull request. Never move it to cancelled.
- Never change the item's assignee or other fields.
- Never merge your own pull request.
- If update_items refuses a move, or the status is not where you left it, read the item and carry on from the stage it is in.

If the superpowers skills are not available to you, follow the same stages by hand: the same questions, documents, approval, uploads, review and pull request.
$superpowers_workflow_skill_body$, 1
    WHERE NOT EXISTS (
        SELECT 1 FROM assistant_skills
        WHERE scope = 'global' AND name = 'superpowers-workflow' AND deleted_at IS NULL
    )
    RETURNING id, name, description, body
)
INSERT INTO assistant_skill_versions (skill_id, version, name, description, body)
SELECT id, 1, name, description, body FROM s;
