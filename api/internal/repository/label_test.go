package repository

import (
	"strings"
	"testing"
)

// The label repository's behaviour is covered by the TestDB_* tests in
// label_db_test.go, which need Postgres; these pin the clauses the rules rest on.

// TestLabelPeersQuery_Shape pins the duplicate rule's lookup: names compared
// without case, soft-deleted projects and repositories left out, and the
// project-repository assignments loaded.
func TestLabelPeersQuery_Shape(t *testing.T) {
	requireShape(t, "labelPeersQuery", labelPeersQuery, []string{
		"lower(l.name) = lower($1)",
		"p.deleted_at IS NULL",
		"sr.deleted_at IS NULL",
		"project_source_repositories",
	})
}

// TestLabelReachQuery_Shape pins reach as per project: the service narrows a
// repository label to an item's own repositories, so the query must not.
func TestLabelReachQuery_Shape(t *testing.T) {
	requireShape(t, "listLabelsReachingProjectQuery", listLabelsReachingProjectQuery, []string{
		"psr.project_id = $1",
		"sr.deleted_at IS NULL",
	})
	if strings.Contains(listLabelsReachingProjectQuery, "work_item_source_repositories") {
		t.Error("listLabelsReachingProjectQuery reads work_item_source_repositories; reach is per project")
	}
}

// TestItemLabelsJSON_Order pins the order an item shows its labels in.
func TestItemLabelsJSON_Order(t *testing.T) {
	requireShape(t, "itemLabelsJSON", itemLabelsJSON, []string{"ORDER BY (l.scope = 'repository')"})
	requireShape(t, "itemLabelNames", itemLabelNames, []string{"ORDER BY (l.scope = 'repository')"})
}
