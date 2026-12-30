package repository

import (
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
)

// codeIntelligenceScanner is a sourceRepoScanner that sets the bool bound to
// the sr.code_intelligence column, found by that column's place in
// sourceRepoColumns, and leaves every other destination at its zero value.
type codeIntelligenceScanner struct {
	value bool
	got   int // destinations Scan received
}

func (s *codeIntelligenceScanner) Scan(dest ...any) error {
	s.got = len(dest)
	for i, col := range strings.Split(sourceRepoColumns, ",") {
		if strings.TrimSpace(col) != "sr.code_intelligence" || i >= len(dest) {
			continue
		}
		if p, ok := dest[i].(*bool); ok {
			*p = s.value
		}
	}
	return nil
}

func TestSourceRepoColumns_IncludeCodeIntelligence(t *testing.T) {
	if !strings.Contains(sourceRepoColumns, "sr.code_intelligence") {
		t.Fatalf("sourceRepoColumns lacks sr.code_intelligence: %s", sourceRepoColumns)
	}
	// the column goes after loom_workspace, where scanSourceRepo reads it
	if strings.Index(sourceRepoColumns, "sr.loom_workspace") > strings.Index(sourceRepoColumns, "sr.code_intelligence") {
		t.Error("sr.code_intelligence must follow sr.loom_workspace")
	}

	for _, want := range []bool{true, false} {
		s := &codeIntelligenceScanner{value: want}
		var repo model.SourceRepo
		if err := scanSourceRepo(s, &repo); err != nil {
			t.Fatalf("scanSourceRepo: %v", err)
		}
		if repo.CodeIntelligence != want {
			t.Errorf("CodeIntelligence = %v, want %v", repo.CodeIntelligence, want)
		}
		if n := len(strings.Split(sourceRepoColumns, ",")); s.got != n {
			t.Errorf("scanSourceRepo passed %d destinations for %d columns", s.got, n)
		}
	}
}

func TestUpdate_WritesCodeIntelligence(t *testing.T) {
	if !strings.Contains(updateSourceRepoQuery, "code_intelligence = $7") {
		t.Errorf("the UPDATE does not set code_intelligence from $7: %s", updateSourceRepoQuery)
	}
	if !strings.Contains(updateSourceRepoQuery, "loom_workspace = $6") || !strings.Contains(updateSourceRepoQuery, "WHERE id = $1 AND deleted_at IS NULL") {
		t.Errorf("the UPDATE lost its other fields or its guard: %s", updateSourceRepoQuery)
	}
}

// codeGraphScanner is codeIntelligenceScanner for the sr.code_graph column.
type codeGraphScanner struct {
	value bool
	got   int // destinations Scan received
}

func (s *codeGraphScanner) Scan(dest ...any) error {
	s.got = len(dest)
	for i, col := range strings.Split(sourceRepoColumns, ",") {
		if strings.TrimSpace(col) != "sr.code_graph" || i >= len(dest) {
			continue
		}
		if p, ok := dest[i].(*bool); ok {
			*p = s.value
		}
	}
	return nil
}

func TestSourceRepoColumns_IncludeCodeGraph(t *testing.T) {
	if !strings.Contains(sourceRepoColumns, "sr.code_graph") {
		t.Fatalf("sourceRepoColumns lacks sr.code_graph: %s", sourceRepoColumns)
	}
	// the column goes after code_intelligence, where scanSourceRepo reads it
	if strings.Index(sourceRepoColumns, "sr.code_intelligence") > strings.Index(sourceRepoColumns, "sr.code_graph") {
		t.Error("sr.code_graph must follow sr.code_intelligence")
	}

	for _, want := range []bool{true, false} {
		s := &codeGraphScanner{value: want}
		var repo model.SourceRepo
		if err := scanSourceRepo(s, &repo); err != nil {
			t.Fatalf("scanSourceRepo: %v", err)
		}
		if repo.CodeGraph != want {
			t.Errorf("CodeGraph = %v, want %v", repo.CodeGraph, want)
		}
		if n := len(strings.Split(sourceRepoColumns, ",")); s.got != n {
			t.Errorf("scanSourceRepo passed %d destinations for %d columns", s.got, n)
		}
	}
}

func TestUpdate_WritesCodeGraph(t *testing.T) {
	if !strings.Contains(updateSourceRepoQuery, "code_graph = $8") {
		t.Errorf("the UPDATE does not set code_graph from $8: %s", updateSourceRepoQuery)
	}
	if !strings.Contains(updateSourceRepoQuery, "code_intelligence = $7") || !strings.Contains(updateSourceRepoQuery, "WHERE id = $1 AND deleted_at IS NULL") {
		t.Errorf("the UPDATE lost its other fields or its guard: %s", updateSourceRepoQuery)
	}
}

// TestDB_CodeGraph_OffAndOnStartsAfresh checks what the statement does.
func TestUpdate_SwitchingCodeGraphOffDeletesTheGraph(t *testing.T) {
	for _, want := range []string{"DELETE FROM repository_code_graphs", "RETURNING id, code_graph, updated_at", "NOT u.code_graph"} {
		if !strings.Contains(updateSourceRepoQuery, want) {
			t.Errorf("the statement lacks %q: %s", want, updateSourceRepoQuery)
		}
	}
}
