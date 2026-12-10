CREATE TABLE labels (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    scope         TEXT NOT NULL CHECK (scope IN ('global', 'namespace', 'project', 'repository')),
    namespace_id  UUID NULL REFERENCES namespaces(id) ON DELETE CASCADE,
    project_id    UUID NULL REFERENCES projects(id) ON DELETE CASCADE,
    repository_id UUID NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    name          TEXT NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 100 AND position(',' in name) = 0),
    color         TEXT NOT NULL CHECK (color ~ '^#[0-9a-f]{6}$'),
    description   TEXT NOT NULL DEFAULT '',
    created_by    UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((scope = 'namespace') = (namespace_id IS NOT NULL)),
    CHECK ((scope = 'project') = (project_id IS NOT NULL)),
    CHECK ((scope = 'repository') = (repository_id IS NOT NULL))
);
CREATE UNIQUE INDEX uq_labels_global_name ON labels (lower(name)) WHERE scope = 'global';
CREATE UNIQUE INDEX uq_labels_namespace_name ON labels (namespace_id, lower(name)) WHERE scope = 'namespace';
CREATE UNIQUE INDEX uq_labels_project_name ON labels (project_id, lower(name)) WHERE scope = 'project';
CREATE UNIQUE INDEX uq_labels_repository_name ON labels (repository_id, lower(name)) WHERE scope = 'repository';
CREATE INDEX idx_labels_lower_name ON labels (lower(name));

CREATE TABLE work_item_labels (
    work_item_id UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    label_id     UUID NOT NULL REFERENCES labels(id) ON DELETE CASCADE,
    created_by   UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (work_item_id, label_id)
);
CREATE INDEX idx_work_item_labels_label ON work_item_labels (label_id);

-- Existing free-text labels become project labels. Soft-deleted projects and
-- items are included. Case variants merge: the most-used spelling wins, then
-- the first in C order. The colour comes from md5 so it is the same on every
-- install and for the same name in every project. A name from before any
-- length limit is cut to 100 characters and trimmed again, here only, so the
-- dedupe below and the match of each old entry to its new label both see the
-- cut name, and names that share their first 100 characters become one label.
WITH raw AS (
    SELECT wi.id AS work_item_id, wi.project_id,
           btrim(left(btrim(replace(l, ',', ' '), E' \t\n\r\x0b\f'), 100), E' \t\n\r\x0b\f') AS name
    FROM work_items wi, unnest(wi.labels) AS l
), cleaned AS (
    SELECT work_item_id, project_id, name, lower(name) AS lname FROM raw WHERE name <> ''
), spelling AS (
    SELECT project_id, lname, name, count(*) AS uses FROM cleaned GROUP BY project_id, lname, name
), winner AS (
    SELECT DISTINCT ON (project_id, lname) project_id, lname, name
    FROM spelling ORDER BY project_id, lname, uses DESC, name COLLATE "C" ASC
), created AS (
    INSERT INTO labels (scope, project_id, name, color)
    SELECT 'project', project_id, name,
           (ARRAY['#64748b','#dc2626','#ea580c','#d97706','#16a34a','#0d9488','#2563eb','#4f46e5','#9333ea','#db2777'])
               [1 + (('x' || substr(md5(lname), 1, 7))::bit(28)::int % 10)]
    FROM winner
    RETURNING id, project_id, lower(name) AS lname
)
INSERT INTO work_item_labels (work_item_id, label_id)
SELECT DISTINCT c.work_item_id, cr.id
FROM cleaned c JOIN created cr ON cr.project_id = c.project_id AND cr.lname = c.lname;

DROP INDEX idx_work_items_labels;
ALTER TABLE work_items DROP COLUMN labels;
