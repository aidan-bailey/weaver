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

func TestMemoryQueries_DeletedSet(t *testing.T) {
	for _, want := range []string{
		"f.deleted_at IS NOT NULL", "f.current_version_id = v.id", "f.source_repository_id = $1", "ORDER BY f.path",
		memoryVersionColumns("NULL"),
	} {
		if !strings.Contains(listDeletedQuery, want) {
			t.Errorf("listDeletedQuery lacks %q", want)
		}
	}
	if strings.Contains(listDeletedQuery, "v.content,") || strings.Contains(listDeletedQuery, "v.content ") {
		t.Errorf("listDeletedQuery selects content")
	}
}

func TestMemoryPut_LocksFileRow(t *testing.T) {
	if !strings.Contains(upsertFileQuery, "ON CONFLICT (source_repository_id, path) DO NOTHING") {
		t.Errorf("upsertFileQuery lacks the conflict target")
	}
	if !strings.HasSuffix(strings.TrimSpace(lockFileQuery), "FOR UPDATE") {
		t.Errorf("lockFileQuery does not lock the file row: %s", lockFileQuery)
	}
}

// A locking statement that waited re-checks only the locked row; a joined
// version row stays as it was before the wait, so the current hash must be
// read in its own statement after the lock (two identical concurrent writes
// otherwise store a duplicate version).
func TestMemoryPut_HashReadAfterLock(t *testing.T) {
	if strings.Contains(lockFileQuery, "JOIN") || strings.Contains(lockFileQuery, "content_hash") {
		t.Errorf("lockFileQuery reads the current version in the locking statement: %s", lockFileQuery)
	}
	if !strings.Contains(currentHashQuery, "SELECT content_hash FROM memory_file_versions WHERE id = $1") {
		t.Errorf("currentHashQuery = %s", currentHashQuery)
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

// ever_written must stay true once every file is deleted, so the query
// counts tombstoned rows: it never filters on deleted_at.
func TestMemoryQueries_EverWrittenCountsDeleted(t *testing.T) {
	for _, want := range []string{"SELECT EXISTS", "FROM memory_files", "source_repository_id = $1"} {
		if !strings.Contains(everWrittenQuery, want) {
			t.Errorf("everWrittenQuery lacks %q: %s", want, everWrittenQuery)
		}
	}
	if strings.Contains(everWrittenQuery, "deleted_at") {
		t.Errorf("everWrittenQuery filters on deleted_at: %s", everWrittenQuery)
	}
}

// PutCuration is a multi-file compare-and-swap: it takes each file's row lock
// with lockFileQuery, then compares current_version_id, a column of the locked
// row itself, to the base the proposal was drafted from. A version joined in
// the locking statement would be the one from before a wait.
func TestMemoryCurationQueries_LockThenCheckBase(t *testing.T) {
	if strings.Contains(lockFileQuery, "JOIN") || !strings.Contains(lockFileQuery, "SELECT id, current_version_id,") ||
		!strings.Contains(lockFileQuery, "FOR UPDATE") {
		t.Errorf("lockFileQuery must lock the file row and read its own current_version_id: %s", lockFileQuery)
	}
	// Acceptance is decided in the same transaction, from open only.
	for name, want := range map[string][]string{
		"acceptProposalQuery":        {"status = 'accepted'", "decided_by = $2", "decided_at = now()", "WHERE id = $1 AND source_repository_id = $3 AND status = 'open'"},
		"setProposalFileResultQuery": {"result_version_id = $3", "proposal_id = $1 AND path = $2"},
	} {
		q := map[string]string{"acceptProposalQuery": acceptProposalQuery, "setProposalFileResultQuery": setProposalFileResultQuery}[name]
		for _, w := range want {
			if !strings.Contains(q, w) {
				t.Errorf("%s lacks %q: %s", name, w, q)
			}
		}
	}
}
