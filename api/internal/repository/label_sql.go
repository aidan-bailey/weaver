package repository

// labelRuleLockSQL serialises every write that can create a label name clash.
const labelRuleLockSQL = `SELECT pg_advisory_xact_lock(606000001)`

// itemLabelsJSON is a select-list expression: the labels of work item wi as a
// JSON array of model.ItemLabel, non-repository labels first. A repository
// label whose repository is soft-deleted is left out.
const itemLabelsJSON = `COALESCE((SELECT json_agg(json_build_object(
	'id', l.id, 'name', l.name, 'color', l.color, 'description', l.description, 'scope', l.scope,
	'repository_id', l.repository_id, 'repository_name', lsr.name)
	ORDER BY (l.scope = 'repository'), lower(COALESCE(lsr.name, '')), lower(l.name), l.id)
	FROM work_item_labels wil
	JOIN labels l ON l.id = wil.label_id
	LEFT JOIN source_repositories lsr ON lsr.id = l.repository_id AND lsr.deleted_at IS NULL
	WHERE wil.work_item_id = wi.id AND (l.repository_id IS NULL OR lsr.id IS NOT NULL)), '[]'::json)`

// itemLabelNames is a select-list expression: the qualified names of work item
// wi's labels as text[], in the same order.
const itemLabelNames = `ARRAY(SELECT CASE WHEN l.scope = 'repository' THEN lsr.name || '/' || l.name ELSE l.name END
	FROM work_item_labels wil
	JOIN labels l ON l.id = wil.label_id
	LEFT JOIN source_repositories lsr ON lsr.id = l.repository_id AND lsr.deleted_at IS NULL
	WHERE wil.work_item_id = wi.id AND (l.repository_id IS NULL OR lsr.id IS NOT NULL)
	ORDER BY (l.scope = 'repository'), lower(COALESCE(lsr.name, '')), lower(l.name), l.id)`

// labelColumns selects a label with the names of its owner and the namespace
// the owner sits in.
const labelColumns = `l.id, l.scope, l.namespace_id, l.project_id, l.repository_id, l.name, l.color, l.description,
	l.created_by, l.created_at, l.updated_at,
	COALESCE(n.slug, ''), COALESCE(p.key, ''), COALESCE(sr.name, ''),
	COALESCE(l.namespace_id, p.namespace_id, sr.namespace_id)`

// labelItemCount counts the live items carrying the label.
const labelItemCount = `(SELECT count(*) FROM work_item_labels wil
	JOIN work_items wi ON wi.id = wil.work_item_id AND wi.deleted_at IS NULL
	WHERE wil.label_id = l.id)`

// labelFrom joins a label to its owner. A project or repository that is soft
// deleted does not join, and the WHERE clause that follows drops its labels;
// namespaces have no deleted_at.
const labelFrom = `FROM labels l
	LEFT JOIN namespaces n ON n.id = l.namespace_id
	LEFT JOIN projects p ON p.id = l.project_id AND p.deleted_at IS NULL
	LEFT JOIN source_repositories sr ON sr.id = l.repository_id AND sr.deleted_at IS NULL`

// labelOwnerLive keeps the labels whose project or repository still exists.
const labelOwnerLive = `(l.scope <> 'project' OR p.id IS NOT NULL) AND (l.scope <> 'repository' OR sr.id IS NOT NULL)`

const getLabelQuery = `SELECT ` + labelColumns + `, ` + labelItemCount + `
	` + labelFrom + `
	WHERE l.id = $1 AND ` + labelOwnerLive

// listLabelsByOwnerQuery takes the scope ($1) and the owner's id ($2, NULL for
// the global scope).
const listLabelsByOwnerQuery = `SELECT ` + labelColumns + `, ` + labelItemCount + `
	` + labelFrom + `
	WHERE l.scope = $1 AND ` + labelOwnerLive + `
	AND COALESCE(l.namespace_id, l.project_id, l.repository_id) IS NOT DISTINCT FROM $2::uuid
	ORDER BY lower(l.name), l.id`

// listLabelsReachingProjectQuery returns the labels an item of project $1 may
// carry. Reach is per project: a repository label reaches every project its
// repository is assigned to, and the service narrows that to an item's own
// repositories.
const listLabelsReachingProjectQuery = `SELECT ` + labelColumns + `, ` + labelItemCount + `
	` + labelFrom + `
	WHERE ` + labelOwnerLive + ` AND (
		l.scope = 'global'
		OR (l.scope = 'namespace' AND l.namespace_id = (SELECT pn.namespace_id FROM projects pn WHERE pn.id = $1))
		OR l.project_id = $1
		OR (l.scope = 'repository' AND EXISTS (
			SELECT 1 FROM project_source_repositories psr
			WHERE psr.project_id = $1 AND psr.source_repository_id = l.repository_id))
	)
	ORDER BY CASE l.scope WHEN 'project' THEN 0 WHEN 'namespace' THEN 1 WHEN 'global' THEN 2 ELSE 3 END,
		lower(COALESCE(sr.name, '')), lower(l.name), l.id`

// labelPeersQuery returns the live labels named $1 (compared case-insensitively),
// except the one with id $2, each with the ids the duplicate rule compares:
// for a project label the live repositories assigned to its project, for a
// repository label the live projects it is assigned to.
const labelPeersQuery = `SELECT ` + labelColumns + `,
	CASE l.scope
		WHEN 'project' THEN ARRAY(SELECT psr.source_repository_id
			FROM project_source_repositories psr
			JOIN source_repositories lsr ON lsr.id = psr.source_repository_id AND lsr.deleted_at IS NULL
			WHERE psr.project_id = l.project_id)
		WHEN 'repository' THEN ARRAY(SELECT psr.project_id
			FROM project_source_repositories psr
			JOIN projects lp ON lp.id = psr.project_id AND lp.deleted_at IS NULL
			WHERE psr.source_repository_id = l.repository_id)
		ELSE '{}'::uuid[]
	END::uuid[]
	` + labelFrom + `
	WHERE lower(l.name) = lower($1) AND ($2::uuid IS NULL OR l.id <> $2)
	AND ` + labelOwnerLive + `
	ORDER BY l.created_at, l.id`

const insertLabelQuery = `INSERT INTO labels (id, scope, namespace_id, project_id, repository_id, name, color, description, created_by)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	RETURNING created_at, updated_at`

// projectNamespaceQuery reads a live project's namespace, for a project label
// create that must compare names in the namespace the project is in once it
// holds the rule lock.
const projectNamespaceQuery = `SELECT namespace_id FROM projects WHERE id = $1 AND deleted_at IS NULL`

const updateLabelQuery = `UPDATE labels SET name = $2, color = $3, description = $4, updated_at = now()
	WHERE id = $1
	RETURNING updated_at`

// deleteLabelAttachmentsQuery removes the label's attachments and returns the
// live items that carried it.
const deleteLabelAttachmentsQuery = `WITH gone AS (
		DELETE FROM work_item_labels WHERE label_id = $1 RETURNING work_item_id
	)
	SELECT wi.id, wi.project_id FROM gone
	JOIN work_items wi ON wi.id = gone.work_item_id AND wi.deleted_at IS NULL
	ORDER BY wi.created_at, wi.id`

const deleteLabelQuery = `DELETE FROM labels WHERE id = $1`

const labelItemRefsQuery = `SELECT wi.id, wi.project_id FROM work_item_labels wil
	JOIN work_items wi ON wi.id = wil.work_item_id AND wi.deleted_at IS NULL
	WHERE wil.label_id = $1
	ORDER BY wi.created_at, wi.id`

const removeItemLabelsQuery = `DELETE FROM work_item_labels WHERE work_item_id = $1 AND label_id = ANY($2::uuid[])`

// The share locks ChangeItemLabels takes before it writes, in this order: the
// item's project row, the item's repository links, the project's repository
// assignments, then the labels it adds. Each is a row a reach-shrinking write
// must lock exclusively before it strips: MoveProject locks the project FOR
// UPDATE, UnlinkRepo and UnassignRepo delete the link or assignment row, and
// DeleteRepo and a label delete delete the label row. So such a write either
// commits before the lock is granted, and the reach check that follows sees
// it, or waits for the change to commit, and its strip, a later statement,
// sees the new rows. FOR KEY SHARE conflicts only with FOR UPDATE and DELETE,
// so it does not block item numbering (an UPDATE of projects) or a label
// rename. No deadlock: ChangeItemLabels takes every lock before its first
// write, so while it waits it holds nothing a stripping write needs; and each
// stripping write (UnlinkRepo, UnassignRepo, MoveProject, DeleteRepo) meets
// one of these rows before it writes a work_item_labels row, whose strip
// runs at the end, after that wait.
const (
	lockItemProjectQuery = `SELECT 1 FROM projects
		WHERE id = (SELECT project_id FROM work_items WHERE id = $1) FOR KEY SHARE`
	lockItemRepoLinksQuery = `SELECT 1 FROM work_item_source_repositories
		WHERE work_item_id = $1 ORDER BY source_repository_id FOR KEY SHARE`
	lockItemProjectReposQuery = `SELECT 1 FROM project_source_repositories
		WHERE project_id = (SELECT project_id FROM work_items WHERE id = $1)
		ORDER BY source_repository_id FOR KEY SHARE`
	lockLabelsQuery = `SELECT 1 FROM labels WHERE id = ANY($1::uuid[]) ORDER BY id FOR KEY SHARE`
)

// reachingItemLabelsQuery returns which of the labels $2 reach the live item
// $1: a global label, a label of the project's namespace or of the project,
// or a repository label whose repository is live, assigned to the project and
// linked to the item. It is the reach listLabelsReachingProjectQuery and the
// service's filterItemReach compute, for one item.
const reachingItemLabelsQuery = `SELECT l.id FROM work_items wi
	JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
	JOIN labels l ON l.id = ANY($2::uuid[])
	LEFT JOIN source_repositories lsr ON lsr.id = l.repository_id AND lsr.deleted_at IS NULL
	WHERE wi.id = $1 AND wi.deleted_at IS NULL AND (
		l.scope = 'global'
		OR (l.scope = 'namespace' AND l.namespace_id = p.namespace_id)
		OR (l.scope = 'project' AND l.project_id = p.id)
		OR (l.scope = 'repository' AND lsr.id IS NOT NULL
			AND EXISTS (SELECT 1 FROM project_source_repositories psr
				WHERE psr.project_id = p.id AND psr.source_repository_id = l.repository_id)
			AND EXISTS (SELECT 1 FROM work_item_source_repositories wsr
				WHERE wsr.work_item_id = wi.id AND wsr.source_repository_id = l.repository_id)))`

const addItemLabelsQuery = `INSERT INTO work_item_labels (work_item_id, label_id, created_by)
	SELECT $1, unnest($2::uuid[]), $3
	ON CONFLICT DO NOTHING`

// itemLabelExists opens an EXISTS over the labels of work item wi that the item
// shows: a label of a soft-deleted repository is hidden, as in itemLabelsJSON.
// The caller appends a condition on fl / fsr and the closing parenthesis.
const itemLabelExists = `EXISTS (SELECT 1 FROM work_item_labels fwl
	JOIN labels fl ON fl.id = fwl.label_id
	LEFT JOIN source_repositories fsr ON fsr.id = fl.repository_id AND fsr.deleted_at IS NULL
	WHERE fwl.work_item_id = wi.id AND (fl.repository_id IS NULL OR fsr.id IS NOT NULL) AND `

// labelNameIs matches a label by its own name or its qualified name (two
// arguments, the same name as typed). Postgres lower-cases both sides, as the
// duplicate rule and the unique indexes do, so the filter folds case the way
// the rule does under any collation. Names compare with =, never LIKE, so % and
// _ are literal.
const labelNameIs = `(lower(fl.name) = lower(?) OR lower(fsr.name || '/' || fl.name) = lower(?))`

// labelIsAnyOf matches a label by id, name or qualified name (three array
// arguments: ids, names as typed, the same names).
const labelIsAnyOf = `(fl.id = ANY(?) OR lower(fl.name) = ANY(SELECT lower(x) FROM unnest(?::text[]) x)
	OR lower(fsr.name || '/' || fl.name) = ANY(SELECT lower(x) FROM unnest(?::text[]) x))`
