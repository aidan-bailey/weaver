package repository

import (
	"strings"
	"testing"
)

func TestSourceReposAcrossQuery_Shape(t *testing.T) {
	for _, fragment := range []string{
		"sr.deleted_at IS NULL",
		"sr.namespace_id = ANY($1)",
		"psr.project_id = ANY($2)",
		// a deleted project's links do not count; the filter is in the ON clause
		"LEFT JOIN projects p ON p.id = psr.project_id AND p.deleted_at IS NULL",
		"ORDER BY ns.slug, sr.name, sr.id",
		"(ns.slug, sr.name, sr.id) >",
	} {
		if !strings.Contains(sourceReposAcrossQuery, fragment) {
			t.Errorf("sourceReposAcrossQuery lacks %q", fragment)
		}
	}
}
