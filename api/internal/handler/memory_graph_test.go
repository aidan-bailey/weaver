package handler

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

func TestMemoryHandler_Facts(t *testing.T) {
	versionID, otherID, factID, newID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	errText := "boom"
	f := &fakeMemory{facts: &service.MemoryFileFacts{
		State: service.MemoryFactsFailed, Error: &errText, FromVersionID: &versionID, FromVersion: 4,
		Facts: []service.MemoryFact{{
			ID: factID, Fact: "tests use the dev DB",
			Sources:       []service.MemoryFactSource{{Path: "a.md", Version: 4, VersionID: versionID}},
			InvalidatedBy: &service.MemoryFactSource{Path: "b.md", Version: 2, VersionID: otherID},
			ReplacedBy:    []service.MemoryFactRef{{ID: newID, Fact: "tests use a worktree DB"}},
		}, {ID: uuid.New(), Fact: "valid", Valid: true}},
	}}
	repo := uuid.New()
	rec := serveMemory(f, http.MethodGet, memBase(repo)+"/facts?path=a.md", "", false)
	if rec.Code != http.StatusOK || f.repo != repo || f.path != "a.md" {
		t.Fatalf("status %d, repo %v, path %q: %s", rec.Code, f.repo, f.path, rec.Body.String())
	}
	data := decodeData(t, rec)
	for k, want := range map[string]any{
		"state": "failed", "error": "boom", "from_version_id": versionID.String(), "from_version": float64(4),
	} {
		if data[k] != want {
			t.Errorf("%s = %v, want %v", k, data[k], want)
		}
	}
	facts := data["facts"].([]any)
	if len(facts) != 2 {
		t.Fatalf("facts = %v", facts)
	}
	first := facts[0].(map[string]any)
	if first["id"] != factID.String() || first["fact"] != "tests use the dev DB" || first["valid"] != false || first["resolved"] != false {
		t.Errorf("first fact = %v", first)
	}
	src := first["sources"].([]any)[0].(map[string]any)
	if src["path"] != "a.md" || src["version"] != float64(4) || src["version_id"] != versionID.String() {
		t.Errorf("source = %v", src)
	}
	inv := first["invalidated_by"].(map[string]any)
	if inv["path"] != "b.md" || inv["version"] != float64(2) || inv["version_id"] != otherID.String() {
		t.Errorf("invalidated_by = %v", inv)
	}
	rep := first["replaced_by"].([]any)[0].(map[string]any)
	if rep["id"] != newID.String() || rep["fact"] != "tests use a worktree DB" {
		t.Errorf("replaced_by = %v", rep)
	}
	second := facts[1].(map[string]any)
	if v, ok := second["invalidated_by"]; !ok || v != nil {
		t.Errorf("a valid fact's invalidated_by = %v (present %v), want null", v, ok)
	}
	if rb, _ := second["replaced_by"].([]any); rb == nil || len(rb) != 0 {
		t.Errorf("a valid fact's replaced_by = %v, want []", second["replaced_by"])
	}
}

func TestMemoryHandler_FactsNotExtractedHasNullVersion(t *testing.T) {
	f := &fakeMemory{facts: &service.MemoryFileFacts{State: service.MemoryFactsNotExtracted, Facts: []service.MemoryFact{}}}
	data := decodeData(t, serveMemory(f, http.MethodGet, memBase(uuid.New())+"/facts?path=a.md", "", false))
	for _, k := range []string{"error", "from_version_id", "from_version"} {
		if v, ok := data[k]; !ok || v != nil {
			t.Errorf("%s = %v (present %v), want null", k, v, ok)
		}
	}
	if facts, _ := data["facts"].([]any); facts == nil || len(facts) != 0 {
		t.Errorf("facts = %v, want []", data["facts"])
	}
}

func TestMemoryHandler_FactsNestedPath(t *testing.T) {
	f := &fakeMemory{facts: &service.MemoryFileFacts{State: service.MemoryFactsCurrent}}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"/facts?path="+url.QueryEscape("notes/2026/a.md"), "", false)
	if rec.Code != http.StatusOK || f.path != "notes/2026/a.md" {
		t.Errorf("status %d, path %q, want notes/2026/a.md", rec.Code, f.path)
	}
}

func TestMemoryHandler_FactsDisabledIsKeyed404(t *testing.T) {
	f := &fakeMemory{err: model.NewKeyedError(model.ErrNotFound, "memory_facts_disabled", "memory facts are not enabled", nil)}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"/facts?path=a.md", "", false)
	if rec.Code != http.StatusNotFound || !contains(rec.Body.String(), `"error_key":"memory_facts_disabled"`) {
		t.Errorf("status %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMemoryHandler_ListNewFieldsKeepOldOnes(t *testing.T) {
	c := "---\nname: A\n---\n"
	f := &fakeMemory{set: &service.MemorySet{
		Files: []model.MemoryVersion{*sampleVersion(&c)}, Index: "- [A](a.md)\n", CanWrite: true, EverWritten: true,
		Facts:         &service.MemoryFactsStatus{Available: true, CaughtUp: true, VersionsTotal: 9, VersionsDone: 7, Failed: 1},
		InvalidFacts:  map[string]int{"a.md": 2},
		OpenProposals: 3, IndexSource: service.MemoryIndexFrontmatter,
	}}
	data := decodeData(t, serveMemory(f, http.MethodGet, memBase(uuid.New()), "", false))
	for k, want := range map[string]any{
		"index": "- [A](a.md)\n", "index_truncated": false, "can_write": true, "ever_written": true,
		"open_proposals": float64(3), "index_source": "frontmatter",
	} {
		if data[k] != want {
			t.Errorf("%s = %v, want %v", k, data[k], want)
		}
	}
	if _, ok := data["deleted_files"]; ok {
		t.Errorf("deleted_files present without include_deleted")
	}
	status := data["facts"].(map[string]any)
	for k, want := range map[string]any{
		"available": true, "caught_up": true, "versions_total": float64(9), "versions_done": float64(7), "failed": float64(1),
	} {
		if status[k] != want {
			t.Errorf("facts.%s = %v, want %v", k, status[k], want)
		}
	}
	file := data["files"].([]any)[0].(map[string]any)
	for k, want := range map[string]any{
		"path": "a.md", "version": float64(3), "content": c, "content_hash": "abc", "author": "claude",
		"updated_at": "2026-12-03T17:00:00Z", "invalid_facts": float64(2),
	} {
		if file[k] != want {
			t.Errorf("file[%s] = %v, want %v", k, file[k], want)
		}
	}
}

func TestMemoryHandler_ListWithoutFactsSendsNullAndZero(t *testing.T) {
	c := "x"
	f := &fakeMemory{set: &service.MemorySet{Files: []model.MemoryVersion{*sampleVersion(&c)}, IndexSource: service.MemoryIndexFrontmatter}}
	data := decodeData(t, serveMemory(f, http.MethodGet, memBase(uuid.New()), "", false))
	if v, ok := data["facts"]; !ok || v != nil {
		t.Errorf("facts = %v (present %v), want null", v, ok)
	}
	if data["open_proposals"] != float64(0) {
		t.Errorf("open_proposals = %v, want 0", data["open_proposals"])
	}
	if file := data["files"].([]any)[0].(map[string]any); file["invalid_facts"] != float64(0) {
		t.Errorf("invalid_facts = %v, want 0", file["invalid_facts"])
	}
}

func adminRebuildURL(repo uuid.UUID) string {
	return "/api/v1/admin/repositories/" + repo.String() + "/memories/rebuild"
}

func TestMemoryHandler_RebuildAccepted(t *testing.T) {
	f := &fakeMemory{}
	repo := uuid.New()
	rec := serveMemory(f, http.MethodPost, adminRebuildURL(repo), "", false)
	if rec.Code != http.StatusAccepted || f.repo != repo {
		t.Errorf("status %d, repo %v: %s", rec.Code, f.repo, rec.Body.String())
	}
}

func TestMemoryHandler_RebuildForbiddenForNonAdmin(t *testing.T) {
	f := &fakeMemory{err: model.ErrForbidden}
	rec := serveMemory(f, http.MethodPost, adminRebuildURL(uuid.New()), "", false)
	if rec.Code != http.StatusForbidden {
		t.Errorf("status %d, want 403: %s", rec.Code, rec.Body.String())
	}
}

func TestMemoryHandler_RetryFacts(t *testing.T) {
	f := &fakeMemory{retried: 3}
	repo := uuid.New()
	rec := serveMemory(f, http.MethodPost, memBase(repo)+"/facts/retry", "", false)
	if rec.Code != http.StatusOK || f.repo != repo {
		t.Fatalf("status %d, repo %v: %s", rec.Code, f.repo, rec.Body.String())
	}
	if got := decodeData(t, rec)["retried"]; got != float64(3) {
		t.Errorf("retried = %v, want 3", got)
	}
}

func TestMemoryHandler_RetryFactsViewerForbidden(t *testing.T) {
	f := &fakeMemory{err: model.NewKeyedError(model.ErrForbidden, "memory_write_forbidden", "project viewers cannot change repository memories", nil)}
	rec := serveMemory(f, http.MethodPost, memBase(uuid.New())+"/facts/retry", "", false)
	if rec.Code != http.StatusForbidden || !contains(rec.Body.String(), `"error_key":"memory_write_forbidden"`) {
		t.Errorf("status %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMemoryHandler_FactsRoutesNeedAuth(t *testing.T) {
	for _, c := range []struct{ method, target string }{
		{http.MethodGet, memBase(uuid.New()) + "/facts?path=a.md"},
		{http.MethodPost, memBase(uuid.New()) + "/facts/retry"},
		{http.MethodPost, adminRebuildURL(uuid.New())},
	} {
		f := &fakeMemory{}
		if rec := serveMemory(f, c.method, c.target, "", true); rec.Code != http.StatusUnauthorized || f.calls != 0 {
			t.Errorf("%s %s: status %d, calls %d, want 401 and none", c.method, c.target, rec.Code, f.calls)
		}
	}
}
