-- Assistant skills (ADEVT-232): named markdown instructions a user invokes
-- with /name or /me:name in the assistant panel.
CREATE TABLE assistant_skills (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    scope           TEXT NOT NULL CHECK (scope IN ('global', 'namespace', 'project', 'user')),
    scope_id        UUID NULL,
    name            TEXT NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9-]{0,63}$' AND name <> 'me'),
    description     TEXT NOT NULL,
    body            TEXT NOT NULL,
    current_version INTEGER NOT NULL,
    created_by      UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at      TIMESTAMPTZ NULL,
    deleted_by      UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    CHECK ((scope = 'global') = (scope_id IS NULL))
);

CREATE UNIQUE INDEX uq_assistant_skills_scope_name
    ON assistant_skills (scope, scope_id, name) NULLS NOT DISTINCT WHERE deleted_at IS NULL;
CREATE INDEX idx_assistant_skills_scope ON assistant_skills (scope, scope_id) WHERE deleted_at IS NULL;

-- Every create, edit and restore appends one; never updated or deleted.
CREATE TABLE assistant_skill_versions (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    skill_id      UUID NOT NULL REFERENCES assistant_skills(id),
    version       INTEGER NOT NULL,
    name          TEXT NOT NULL,
    description   TEXT NOT NULL,
    body          TEXT NOT NULL,
    restored_from INTEGER NULL,
    edited_by     UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    edited_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (skill_id, version)
);

-- The built-in /new-item: a global skill with no author. Migrations run once,
-- so an admin can edit or delete it and it stays edited or deleted.
WITH s AS (
    INSERT INTO assistant_skills (scope, name, description, body, current_version)
    VALUES ('global', 'new-item', 'Create a well-formed work item from your request', $body$Create one work item from the user's request.

1. Work out the project: the item this chat is about, the project in the page context, or the one
   the user names. If none of these settles it, ask which project before anything else.
2. Pick the type: `bug` when something is broken, `epic` for a multi-item effort, `feedback` for a
   reaction or suggestion from a user, otherwise `task`. Use `ticket` only in a support project.
3. Write a title that names the outcome in under 80 characters, without the project key or a
   trailing full stop.
4. Write the description in markdown:
   - one short paragraph on what is wanted and why;
   - for a bug: steps to reproduce, what happens, and what should happen;
   - for a task or epic: an "Acceptance criteria" checklist when the request implies one.
   Don't invent requirements the user didn't give; leave a gap as an open question in the
   description instead.
5. Keep priority `medium` unless the user says otherwise. Add labels only if the user names them or
   the project's recent items clearly use one for this kind of work; never invent new labels.
6. If something essential is missing, ask one short question. Otherwise create the item (the user
   approves the change), then reply with its link and a one-line summary.
$body$, 1)
    RETURNING id, name, description, body
)
INSERT INTO assistant_skill_versions (skill_id, version, name, description, body)
SELECT id, 1, name, description, body FROM s;
