package repository

import (
	"strings"
	"testing"
)

// The memory queries run only against Postgres, which no Go test here reaches
// (see repo_mirror_test.go); these pin the clauses their guarantees rest on.
// The E2E spec memories.spec.ts exercises them for real.

func TestMemoryQueries_CurrentSetFiltersDeleted(t *testing.T) {
	for name, q := range map[string]string{"listCurrentQuery": listCurrentQuery, "getCurrentQuery": getCurrentQuery} {
		for _, want := range []string{"f.deleted_at IS NULL", "f.current_version_id = v.id", "f.source_repository_id = $1"} {
			if !strings.Contains(q, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
	if !strings.Contains(listCurrentQuery, "ORDER BY f.path") {
		t.Errorf("listCurrentQuery is not ordered by path")
	}
}

func TestMemoryPut_LocksFileRow(t *testing.T) {
	if !strings.Contains(upsertFileQuery, "ON CONFLICT (source_repository_id, path) DO NOTHING") {
		t.Errorf("upsertFileQuery lacks the conflict target")
	}
	if !strings.HasSuffix(strings.TrimSpace(lockFileQuery), "FOR UPDATE OF f") {
		t.Errorf("lockFileQuery does not lock the file row: %s", lockFileQuery)
	}
}

func TestMemoryQueries_NextVersion(t *testing.T) {
	if !strings.Contains(nextVersionQuery, "COALESCE(MAX(version), 0) + 1") {
		t.Errorf("nextVersionQuery does not number from the highest version")
	}
}

func TestMemoryQueries_LiveCount(t *testing.T) {
	if !strings.Contains(countLiveQuery, "deleted_at IS NULL AND current_version_id IS NOT NULL") {
		t.Errorf("countLiveQuery does not count only live files")
	}
}

func TestMemoryQueries_VersionScopedToRepo(t *testing.T) {
	if !strings.Contains(getVersionQuery, "f.source_repository_id = $1") {
		t.Errorf("getVersionQuery is not scoped to the repository")
	}
}

func TestMemoryQueries_HistoryOmitsContent(t *testing.T) {
	if strings.Contains(listVersionsQuery, "v.content,") || strings.Contains(listVersionsQuery, "v.content ") {
		t.Errorf("listVersionsQuery selects content")
	}
	for _, want := range []string{"ORDER BY v.version DESC", "($3 = 0 OR v.version < $3)", "LIMIT $4"} {
		if !strings.Contains(listVersionsQuery, want) {
			t.Errorf("listVersionsQuery lacks %q", want)
		}
	}
}
