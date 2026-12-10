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
