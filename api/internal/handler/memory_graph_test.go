package handler

import (
	"net/http"
	"net/url"
	"testing"
	"time"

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

func TestMemoryHandler_Graph(t *testing.T) {
	entityID, otherID, factID, newID, versionID, invID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	est := time.FixedZone("EST", -5*3600)
	validAt := time.Date(2026, 3, 1, 9, 0, 0, 0, est)
	invalidAt := time.Date(2026, 4, 2, 7, 30, 0, 0, est)
	f := &fakeMemory{graph: &service.MemoryGraph{
		Entities: []service.MemoryGraphEntity{{ID: entityID, Name: "Postgres"}},
		Facts: []service.MemoryGraphFact{{
			MemoryFact: service.MemoryFact{
				ID: factID, Fact: "tests use the dev DB",
				Sources:       []service.MemoryFactSource{{Path: "a.md", Version: 4, VersionID: versionID}},
				InvalidatedBy: &service.MemoryFactSource{Path: "b.md", Version: 2, VersionID: invID},
				ReplacedBy:    []service.MemoryFactRef{{ID: newID, Fact: "tests use a worktree DB"}},
			},
			Relation: "USES", SourceEntityID: entityID, TargetEntityID: otherID,
			ValidAt: &validAt, InvalidAt: &invalidAt, CurrentIn: []string{"a.md"},
		}, {
			MemoryFact: service.MemoryFact{ID: uuid.New(), Fact: "older", Valid: true},
			Relation:   "HAS", SourceEntityID: otherID, TargetEntityID: entityID, CurrentIn: []string{},
		}},
	}}
	repo := uuid.New()
	rec := serveMemory(f, http.MethodGet, memBase(repo)+"/graph", "", false)
	if rec.Code != http.StatusOK || f.repo != repo {
		t.Fatalf("status %d, repo %v: %s", rec.Code, f.repo, rec.Body.String())
	}
	data := decodeData(t, rec)
	ents := data["entities"].([]any)
	if len(ents) != 1 {
		t.Fatalf("entities = %v", ents)
	}
	if e := ents[0].(map[string]any); e["id"] != entityID.String() || e["name"] != "Postgres" {
		t.Errorf("entity = %v", e)
	}
	facts := data["facts"].([]any)
	if len(facts) != 2 {
		t.Fatalf("facts = %v", facts)
	}
	first := facts[0].(map[string]any)
	for k, want := range map[string]any{
		"id": factID.String(), "fact": "tests use the dev DB", "relation": "USES",
		"source_entity_id": entityID.String(), "target_entity_id": otherID.String(), "valid": false,
		"valid_at": "2026-03-01T14:00:00Z", "invalid_at": "2026-04-02T12:30:00Z",
	} {
		if first[k] != want {
			t.Errorf("first %s = %v, want %v", k, first[k], want)
		}
	}
	if ci := first["current_in"].([]any); len(ci) != 1 || ci[0] != "a.md" {
		t.Errorf("current_in = %v", ci)
	}
	src := first["sources"].([]any)[0].(map[string]any)
	if src["path"] != "a.md" || src["version"] != float64(4) || src["version_id"] != versionID.String() {
		t.Errorf("source = %v", src)
	}
	inv := first["invalidated_by"].(map[string]any)
	if inv["path"] != "b.md" || inv["version"] != float64(2) || inv["version_id"] != invID.String() {
		t.Errorf("invalidated_by = %v", inv)
	}
	rep := first["replaced_by"].([]any)[0].(map[string]any)
	if rep["id"] != newID.String() || rep["fact"] != "tests use a worktree DB" {
		t.Errorf("replaced_by = %v", rep)
	}
	second := facts[1].(map[string]any)
	for _, k := range []string{"valid_at", "invalid_at", "invalidated_by"} {
		if v, ok := second[k]; !ok || v != nil {
			t.Errorf("second %s = %v (present %v), want null", k, v, ok)
		}
	}
	for _, k := range []string{"current_in", "sources", "replaced_by"} {
		if a, _ := second[k].([]any); a == nil || len(a) != 0 {
			t.Errorf("second %s = %v, want []", k, second[k])
		}
	}
	for i, ft := range facts {
		if _, ok := ft.(map[string]any)["resolved"]; ok {
			t.Errorf("fact %d has a resolved key", i)
		}
	}
	if v, ok := data["extracting"]; !ok || v != false {
		t.Errorf("extracting = %v (present %v), want false", v, ok)
	}
}

func TestMemoryHandler_GraphExtracting(t *testing.T) {
	f := &fakeMemory{graph: &service.MemoryGraph{Entities: []service.MemoryGraphEntity{}, Facts: []service.MemoryGraphFact{}, Extracting: true}}
	data := decodeData(t, serveMemory(f, http.MethodGet, memBase(uuid.New())+"/graph", "", false))
	if v, ok := data["extracting"].(bool); !ok || !v {
		t.Errorf("extracting = %v, want true", data["extracting"])
	}
}

func TestMemoryHandler_GraphMapsNotFoundAndForbidden(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
	}{
		{model.ErrNotFound, http.StatusNotFound},
		{model.ErrForbidden, http.StatusForbidden},
	} {
		f := &fakeMemory{err: c.err}
		if rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"/graph", "", false); rec.Code != c.status {
			t.Errorf("%v: status %d, want %d: %s", c.err, rec.Code, c.status, rec.Body.String())
		}
	}
}

func TestMemoryHandler_GraphEmptyArrays(t *testing.T) {
	f := &fakeMemory{graph: &service.MemoryGraph{Entities: []service.MemoryGraphEntity{}, Facts: []service.MemoryGraphFact{}}}
	data := decodeData(t, serveMemory(f, http.MethodGet, memBase(uuid.New())+"/graph", "", false))
	for _, k := range []string{"entities", "facts"} {
		if a, _ := data[k].([]any); a == nil || len(a) != 0 {
			t.Errorf("%s = %v, want []", k, data[k])
		}
	}
}

func TestMemoryHandler_GraphDisabledIsKeyed404(t *testing.T) {
	f := &fakeMemory{err: model.NewKeyedError(model.ErrNotFound, "memory_facts_disabled", "memory facts are not enabled", nil)}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"/graph", "", false)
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
		{http.MethodGet, memBase(uuid.New()) + "/graph"},
		{http.MethodPost, memBase(uuid.New()) + "/facts/retry"},
		{http.MethodPost, adminRebuildURL(uuid.New())},
	} {
		f := &fakeMemory{}
		if rec := serveMemory(f, c.method, c.target, "", true); rec.Code != http.StatusUnauthorized || f.calls != 0 {
			t.Errorf("%s %s: status %d, calls %d, want 401 and none", c.method, c.target, rec.Code, f.calls)
		}
	}
}

func TestMemoryHandler_ProposalsJSON(t *testing.T) {
	id, base, fact := uuid.New(), uuid.New(), uuid.New()
	created := time.Date(2026, 12, 7, 9, 30, 0, 0, time.FixedZone("x", 2*3600))
	f := &fakeMemory{proposals: []service.MemoryProposalView{{
		ID: id, Reason: "remove the outdated rule", CreatedAt: created, Stale: true,
		Files: []service.MemoryProposalFileView{{Path: "notes/2026/a.md", BaseVersionID: base, BaseVersion: 4, ProposedContent: "new"}},
		Facts: []service.MemoryProposalFact{{ID: fact, Fact: "old claim", Kind: "invalid", ReplacedBy: []string{"new claim"}}},
	}, {ID: uuid.New()}}}
	repo := uuid.New()
	rec := serveMemory(f, http.MethodGet, memBase(repo)+"/proposals", "", false)
	if rec.Code != http.StatusOK || f.repo != repo {
		t.Fatalf("status %d, repo %v: %s", rec.Code, f.repo, rec.Body.String())
	}
	props := decodeData(t, rec)["proposals"].([]any)
	p := props[0].(map[string]any)
	if p["id"] != id.String() || p["reason"] != "remove the outdated rule" || p["stale"] != true ||
		p["created_at"] != "2026-12-07T07:30:00Z" {
		t.Errorf("proposal = %v", p)
	}
	file := p["files"].([]any)[0].(map[string]any)
	if file["path"] != "notes/2026/a.md" || file["base_version_id"] != base.String() ||
		file["base_version"] != float64(4) || file["proposed_content"] != "new" {
		t.Errorf("file = %v", file)
	}
	fct := p["facts"].([]any)[0].(map[string]any)
	if fct["id"] != fact.String() || fct["fact"] != "old claim" || fct["kind"] != "invalid" ||
		len(fct["replaced_by"].([]any)) != 1 || fct["replaced_by"].([]any)[0] != "new claim" {
		t.Errorf("fact = %v", fct)
	}
	// Lists a proposal has none of are [], never null.
	bare := props[1].(map[string]any)
	if files, ok := bare["files"].([]any); !ok || len(files) != 0 {
		t.Errorf("files = %v, want []", bare["files"])
	}
	if facts, ok := bare["facts"].([]any); !ok || len(facts) != 0 {
		t.Errorf("facts = %v, want []", bare["facts"])
	}
	// No proposals is an empty list.
	rec = serveMemory(&fakeMemory{}, http.MethodGet, memBase(repo)+"/proposals", "", false)
	if got, ok := decodeData(t, rec)["proposals"].([]any); !ok || len(got) != 0 {
		t.Errorf("proposals = %v, want []", decodeData(t, rec)["proposals"])
	}
}

func TestMemoryHandler_AcceptReturnsVersions(t *testing.T) {
	vid1, vid2 := uuid.New(), uuid.New()
	f := &fakeMemory{accepted: []model.MemoryVersion{
		{ID: vid1, Path: "notes/2026/a.md", Version: 5}, {ID: vid2, Path: "b.md", Version: 2},
	}}
	repo, id := uuid.New(), uuid.New()
	rec := serveMemory(f, http.MethodPost, memBase(repo)+"/proposals/"+id.String()+"/accept", "", false)
	if rec.Code != http.StatusOK || f.repo != repo || f.proposalID != id || f.proposalOp != "accept" {
		t.Fatalf("status %d, repo %v, proposal %v: %s", rec.Code, f.repo, f.proposalID, rec.Body.String())
	}
	vs := decodeData(t, rec)["versions"].([]any)
	if len(vs) != 2 {
		t.Fatalf("versions = %v", vs)
	}
	v := vs[0].(map[string]any)
	if v["path"] != "notes/2026/a.md" || v["version"] != float64(5) || v["version_id"] != vid1.String() || len(v) != 3 {
		t.Errorf("version = %v, want exactly path, version and version_id", v)
	}
}

func TestMemoryHandler_AcceptStale409(t *testing.T) {
	f := &fakeMemory{err: model.NewKeyedError(model.ErrConflict, "memory_proposal_stale", "the file changed since the proposal was drafted", nil)}
	rec := serveMemory(f, http.MethodPost, memBase(uuid.New())+"/proposals/"+uuid.New().String()+"/accept", "", false)
	if rec.Code != http.StatusConflict || !contains(rec.Body.String(), `"error_key":"memory_proposal_stale"`) {
		t.Errorf("status %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMemoryHandler_RejectAndRegenerate(t *testing.T) {
	repo, id := uuid.New(), uuid.New()
	f := &fakeMemory{}
	rec := serveMemory(f, http.MethodPost, memBase(repo)+"/proposals/"+id.String()+"/reject", "", false)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || f.repo != repo || f.proposalID != id || f.proposalOp != "reject" {
		t.Errorf("reject: status %d, body %q, repo %v, proposal %v, op %q", rec.Code, rec.Body.String(), f.repo, f.proposalID, f.proposalOp)
	}
	f = &fakeMemory{}
	rec = serveMemory(f, http.MethodPost, memBase(repo)+"/proposals/"+id.String()+"/regenerate", "", false)
	if rec.Code != http.StatusAccepted || f.repo != repo || f.proposalID != id || f.proposalOp != "regenerate" {
		t.Errorf("regenerate: status %d, repo %v, proposal %v, op %q", rec.Code, f.repo, f.proposalID, f.proposalOp)
	}
	notOpen := model.NewKeyedError(model.ErrConflict, "memory_proposal_not_open", "the proposal is no longer open", nil)
	for _, op := range []string{"reject", "regenerate"} {
		rec = serveMemory(&fakeMemory{err: notOpen}, http.MethodPost, memBase(repo)+"/proposals/"+id.String()+"/"+op, "", false)
		if rec.Code != http.StatusConflict || !contains(rec.Body.String(), `"error_key":"memory_proposal_not_open"`) {
			t.Errorf("%s of a decided proposal: status %d: %s", op, rec.Code, rec.Body.String())
		}
	}
}

func TestMemoryHandler_BadProposalID404(t *testing.T) {
	for _, op := range []string{"accept", "reject", "regenerate"} {
		f := &fakeMemory{}
		rec := serveMemory(f, http.MethodPost, memBase(uuid.New())+"/proposals/not-a-uuid/"+op, "", false)
		if rec.Code != http.StatusNotFound || !contains(rec.Body.String(), `"error_key":"memory_proposal_not_found"`) || f.calls != 0 {
			t.Errorf("%s: status %d, calls %d: %s", op, rec.Code, f.calls, rec.Body.String())
		}
	}
}

func TestMemoryHandler_ProposalRoutesNeedAuth(t *testing.T) {
	id := uuid.New().String()
	for _, c := range []struct{ method, target string }{
		{http.MethodGet, memBase(uuid.New()) + "/proposals"},
		{http.MethodPost, memBase(uuid.New()) + "/proposals/" + id + "/accept"},
		{http.MethodPost, memBase(uuid.New()) + "/proposals/" + id + "/reject"},
		{http.MethodPost, memBase(uuid.New()) + "/proposals/" + id + "/regenerate"},
	} {
		f := &fakeMemory{}
		if rec := serveMemory(f, c.method, c.target, "", true); rec.Code != http.StatusUnauthorized || f.calls != 0 {
			t.Errorf("%s %s: status %d, calls %d, want 401 and none", c.method, c.target, rec.Code, f.calls)
		}
	}
}
