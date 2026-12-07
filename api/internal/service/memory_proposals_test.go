package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

const proposalDoc = "---\nname: %s\n---\nbody\n"

// proposalEnv is a service with the fact store wired in, one open proposal
// over a nested file and a top-level one, and the current files it was drafted from.
type proposalEnv struct {
	*memEnv
	facts *memFacts
	p     model.MemoryProposal
}

func newProposalEnv() *proposalEnv {
	facts := &memFacts{graph: newFactFixture().g, status: &model.MemoryGraphRepoStatus{}}
	e := newFactsEnv(facts, &memGraphStatus{up: true})
	nested, top := memVersion("notes/2026/a.md", "old a"), memVersion("b.md", "old b")
	e.store.current = []model.MemoryVersion{nested, top}
	p := model.MemoryProposal{
		ID: uuid.New(), RepoID: e.repoID, Status: model.MemoryProposalOpen, Reason: "fix",
		CreatedAt: time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC),
		Files: []model.MemoryProposalFile{
			{Path: "b.md", FileID: top.FileID, BaseVersionID: top.ID, BaseVersion: 3, ProposedContent: fmt.Sprintf(proposalDoc, "B")},
			{Path: "notes/2026/a.md", FileID: nested.FileID, BaseVersionID: nested.ID, BaseVersion: 3, ProposedContent: fmt.Sprintf(proposalDoc, "A")},
		},
	}
	facts.proposals = map[uuid.UUID]model.MemoryProposal{p.ID: p}
	return &proposalEnv{memEnv: e, facts: facts, p: p}
}

func (e *proposalEnv) set(p model.MemoryProposal) {
	e.p = p
	e.facts.proposals[p.ID] = p
}

func TestAcceptProposal_WritesCurationAsAcceptingUser(t *testing.T) {
	e := newProposalEnv()
	got, err := e.svc.AcceptProposal(context.Background(), e.info, e.repoID, e.p.ID)
	if err != nil {
		t.Fatalf("AcceptProposal: %v", err)
	}
	w := e.store.lastCuration
	if w.RepoID != e.repoID || w.ProposalID != e.p.ID || w.UserID != e.info.UserID {
		t.Errorf("write = %+v, want the repo, the proposal and the accepting user", w)
	}
	if len(w.Files) != 2 {
		t.Fatalf("write has %d files, want 2", len(w.Files))
	}
	for i, f := range e.p.Files {
		cf := w.Files[i]
		if cf.Path != f.Path || cf.BaseVersionID != f.BaseVersionID || cf.Content != f.ProposedContent ||
			cf.ContentHash != memoryContentHash(f.ProposedContent) {
			t.Errorf("file %d = %+v, want the proposal's %+v with its content hash", i, cf, f)
		}
	}
	if len(got) != 2 {
		t.Fatalf("got %d versions, want 2", len(got))
	}
	for _, v := range got {
		if v.Author != model.MemoryAuthorCuration || v.UserID == nil || *v.UserID != e.info.UserID {
			t.Errorf("version %+v is not a curation write by the accepting user", v)
		}
	}
}

func TestAcceptProposal_FileDeletedIsStale(t *testing.T) {
	e := newProposalEnv()
	e.store.curationErr = model.NewKeyedError(model.ErrConflict, "memory_proposal_stale", "the file changed since the proposal was drafted", nil)
	_, err := e.svc.AcceptProposal(context.Background(), e.info, e.repoID, e.p.ID)
	if !errors.Is(err, model.ErrConflict) || errKey(err) != "memory_proposal_stale" {
		t.Errorf("err = %v, want a conflict keyed memory_proposal_stale", err)
	}
}

func TestAcceptProposal_NotOpen(t *testing.T) {
	for _, status := range []string{model.MemoryProposalAccepted, model.MemoryProposalRejected, model.MemoryProposalSuperseded} {
		e := newProposalEnv()
		p := e.p
		p.Status = status
		e.set(p)
		_, err := e.svc.AcceptProposal(context.Background(), e.info, e.repoID, p.ID)
		if !errors.Is(err, model.ErrConflict) || errKey(err) != "memory_proposal_not_open" {
			t.Errorf("%s: err = %v, want a conflict keyed memory_proposal_not_open", status, err)
		}
		if e.store.lastCuration.ProposalID != uuid.Nil {
			t.Errorf("%s: the store was written", status)
		}
	}
	// A proposal that is not there.
	e := newProposalEnv()
	if _, err := e.svc.AcceptProposal(context.Background(), e.info, e.repoID, uuid.New()); errKey(err) != "memory_proposal_not_found" {
		t.Errorf("unknown proposal: err = %v, want memory_proposal_not_found", err)
	}
}

func TestAcceptProposal_OtherRepositoriesProposalIsNotFound(t *testing.T) {
	e := newProposalEnv()
	p := e.p
	p.RepoID = uuid.New()
	e.set(p)
	for name, call := range map[string]func() error{
		"accept":     func() error { _, err := e.svc.AcceptProposal(context.Background(), e.info, e.repoID, p.ID); return err },
		"reject":     func() error { return e.svc.RejectProposal(context.Background(), e.info, e.repoID, p.ID) },
		"regenerate": func() error { return e.svc.RegenerateProposal(context.Background(), e.info, e.repoID, p.ID) },
	} {
		if err := call(); errKey(err) != "memory_proposal_not_found" {
			t.Errorf("%s: err = %v, want memory_proposal_not_found", name, err)
		}
	}
	if len(e.facts.statusSets) != 0 || e.store.lastCuration.ProposalID != uuid.Nil {
		t.Errorf("another repository's proposal was changed")
	}
}

func TestAcceptProposal_ViewerForbidden(t *testing.T) {
	e := newProposalEnv()
	e.asProjectMember(false)
	ctx := context.Background()
	if _, err := e.svc.AcceptProposal(ctx, e.info, e.repoID, e.p.ID); errKey(err) != "memory_write_forbidden" {
		t.Errorf("accept: err = %v, want memory_write_forbidden", err)
	}
	if err := e.svc.RejectProposal(ctx, e.info, e.repoID, e.p.ID); errKey(err) != "memory_write_forbidden" {
		t.Errorf("reject: err = %v, want memory_write_forbidden", err)
	}
	if err := e.svc.RegenerateProposal(ctx, e.info, e.repoID, e.p.ID); errKey(err) != "memory_write_forbidden" {
		t.Errorf("regenerate: err = %v, want memory_write_forbidden", err)
	}
	if e.store.lastCuration.ProposalID != uuid.Nil || len(e.facts.statusSets) != 0 || len(e.facts.dues) != 0 {
		t.Errorf("a viewer changed something")
	}
}

func TestAcceptProposal_ContentIsValidated(t *testing.T) {
	e := newProposalEnv()
	p := e.p
	p.Files = append([]model.MemoryProposalFile(nil), p.Files...)
	p.Files[1].ProposedContent = string(make([]byte, MemoryMaxContentBytes+1))
	e.set(p)
	_, err := e.svc.AcceptProposal(context.Background(), e.info, e.repoID, p.ID)
	if !errors.Is(err, model.ErrValidation) {
		t.Errorf("err = %v, want a validation error", err)
	}
	if e.store.lastCuration.ProposalID != uuid.Nil {
		t.Errorf("oversized content was written")
	}
}

func TestAcceptProposal_StoreErrorWrapped(t *testing.T) {
	e := newProposalEnv()
	boom := errors.New("boom")
	e.store.curationErr = boom
	if _, err := e.svc.AcceptProposal(context.Background(), e.info, e.repoID, e.p.ID); !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom wrapped", err)
	}
}

func TestProposals_DisabledWithoutFacts(t *testing.T) {
	e := newFactsEnv(nil, nil)
	ctx := context.Background()
	if _, err := e.svc.Proposals(ctx, e.info, e.repoID); errKey(err) != "memory_facts_disabled" {
		t.Errorf("Proposals: err = %v, want memory_facts_disabled", err)
	}
	if _, err := e.svc.AcceptProposal(ctx, e.info, e.repoID, uuid.New()); errKey(err) != "memory_facts_disabled" {
		t.Errorf("AcceptProposal: err = %v, want memory_facts_disabled", err)
	}
	if err := e.svc.RejectProposal(ctx, e.info, e.repoID, uuid.New()); errKey(err) != "memory_facts_disabled" {
		t.Errorf("RejectProposal: err = %v, want memory_facts_disabled", err)
	}
	if err := e.svc.RegenerateProposal(ctx, e.info, e.repoID, uuid.New()); errKey(err) != "memory_facts_disabled" {
		t.Errorf("RegenerateProposal: err = %v, want memory_facts_disabled", err)
	}
}

func TestRejectProposal_SetsRejected(t *testing.T) {
	e := newProposalEnv()
	if err := e.svc.RejectProposal(context.Background(), e.info, e.repoID, e.p.ID); err != nil {
		t.Fatal(err)
	}
	want := statusSet{e.p.ID, model.MemoryProposalOpen, model.MemoryProposalRejected, e.info.UserID}
	if len(e.facts.statusSets) != 1 || e.facts.statusSets[0] != want {
		t.Errorf("status sets = %+v, want %+v", e.facts.statusSets, want)
	}
	// A proposal decided meanwhile: the guarded update refuses.
	e.facts.statusSetErr = model.ErrConflict
	if err := e.svc.RejectProposal(context.Background(), e.info, e.repoID, e.p.ID); errKey(err) != "memory_proposal_not_open" {
		t.Errorf("lost race: err = %v, want memory_proposal_not_open", err)
	}
	p := e.p
	p.Status = model.MemoryProposalAccepted
	e.set(p)
	if err := e.svc.RejectProposal(context.Background(), e.info, e.repoID, p.ID); errKey(err) != "memory_proposal_not_open" {
		t.Errorf("decided proposal: err = %v, want memory_proposal_not_open", err)
	}
}

func TestRegenerateProposal_SetsDueNow(t *testing.T) {
	e := newProposalEnv()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	e.svc.now = func() time.Time { return now }
	if err := e.svc.RegenerateProposal(context.Background(), e.info, e.repoID, e.p.ID); err != nil {
		t.Fatal(err)
	}
	want := statusSet{e.p.ID, model.MemoryProposalOpen, model.MemoryProposalSuperseded, e.info.UserID}
	if len(e.facts.statusSets) != 1 || e.facts.statusSets[0] != want {
		t.Errorf("status sets = %+v, want %+v", e.facts.statusSets, want)
	}
	if len(e.facts.dues) != 1 || !e.facts.dues[0].Equal(now) {
		t.Errorf("curation due = %v, want [%v]", e.facts.dues, now)
	}

	// Nothing is rescheduled when the proposal could not be superseded.
	e2 := newProposalEnv()
	e2.facts.statusSetErr = model.ErrConflict
	if err := e2.svc.RegenerateProposal(context.Background(), e2.info, e2.repoID, e2.p.ID); errKey(err) != "memory_proposal_not_open" {
		t.Errorf("err = %v, want memory_proposal_not_open", err)
	}
	if len(e2.facts.dues) != 0 {
		t.Errorf("curation was scheduled for a proposal that was not superseded")
	}
	boom := errors.New("boom")
	e3 := newProposalEnv()
	e3.facts.dueErr = boom
	if err := e3.svc.RegenerateProposal(context.Background(), e3.info, e3.repoID, e3.p.ID); !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom wrapped", err)
	}
}

func TestProposals_StaleAndFacts(t *testing.T) {
	x := newFactFixture()
	_, va := x.file("notes/2026/a.md", 1)
	b, vb := x.file("b.md", 1)
	inv := x.version(b, 2, true)
	e1, e2 := uuid.New(), uuid.New()
	oldFact := x.fact("tests use the dev database", e1, e2, &inv, va)
	x.fact("tests use a throwaway database", e1, e2, nil, inv)
	dupFact := x.fact("commits are squashed", uuid.New(), uuid.New(), nil, va, vb)
	// The fixture's current-version IDs are random; Proposals reads the store's.
	e := newProposalEnv()
	e.facts.graph = x.g
	gone := uuid.New() // a fact no longer in the copy

	fresh := e.p
	fresh.IssueKeys = []string{fmt.Sprintf("invalid:%s:%s", oldFact, inv), fmt.Sprintf("duplicate:%s:%s,%s", dupFact, va, vb)}
	fresh.FactIDs = []uuid.UUID{oldFact, gone, dupFact}

	staleP := model.MemoryProposal{
		ID: uuid.New(), RepoID: e.repoID, Status: model.MemoryProposalOpen, Reason: "older",
		CreatedAt: fresh.CreatedAt.Add(-time.Hour),
		Files: []model.MemoryProposalFile{
			{Path: "b.md", FileID: uuid.New(), BaseVersionID: uuid.New(), BaseVersion: 2, ProposedContent: "x"},
		},
	}
	goneP := model.MemoryProposal{
		ID: uuid.New(), RepoID: e.repoID, Status: model.MemoryProposalOpen, Reason: "file deleted",
		CreatedAt: fresh.CreatedAt.Add(-2 * time.Hour),
		Files:     []model.MemoryProposalFile{{Path: "deleted.md", FileID: uuid.New(), BaseVersionID: uuid.New(), BaseVersion: 1, ProposedContent: "x"}},
	}
	// The store lists oldest first; the view is newest first.
	e.facts.open = []model.MemoryProposal{goneP, staleP, fresh}

	got, err := e.svc.Proposals(context.Background(), e.info, e.repoID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].ID != fresh.ID || got[1].ID != staleP.ID || got[2].ID != goneP.ID {
		t.Fatalf("proposals = %+v, want newest first: fresh, stale, gone", got)
	}
	if got[0].Stale || !got[1].Stale || !got[2].Stale {
		t.Errorf("stale = %v %v %v, want false true true (a deleted file is stale)", got[0].Stale, got[1].Stale, got[2].Stale)
	}
	v := got[0]
	if v.Reason != "fix" || !v.CreatedAt.Equal(fresh.CreatedAt) {
		t.Errorf("view = %+v", v)
	}
	wantFiles := []MemoryProposalFileView{
		{Path: "b.md", BaseVersionID: fresh.Files[0].BaseVersionID, BaseVersion: 3, ProposedContent: fresh.Files[0].ProposedContent},
		{Path: "notes/2026/a.md", BaseVersionID: fresh.Files[1].BaseVersionID, BaseVersion: 3, ProposedContent: fresh.Files[1].ProposedContent},
	}
	if len(v.Files) != 2 || v.Files[0] != wantFiles[0] || v.Files[1] != wantFiles[1] {
		t.Errorf("files = %+v, want %+v", v.Files, wantFiles)
	}
	if len(v.Facts) != 2 {
		t.Fatalf("facts = %+v, want the two still in the copy", v.Facts)
	}
	f0, f1 := v.Facts[0], v.Facts[1]
	if f0.ID != oldFact || f0.Kind != "invalid" || f0.Fact != "tests use the dev database" ||
		len(f0.ReplacedBy) != 1 || f0.ReplacedBy[0] != "tests use a throwaway database" {
		t.Errorf("invalid fact = %+v", f0)
	}
	if f1.ID != dupFact || f1.Kind != "duplicate" || f1.ReplacedBy == nil || len(f1.ReplacedBy) != 0 {
		t.Errorf("duplicate fact = %+v, want an empty non-nil ReplacedBy", f1)
	}
	if got[1].Facts == nil || got[1].Files == nil {
		t.Errorf("empty lists must not be nil: %+v", got[1])
	}
}

func TestProposals_ViewerMayRead(t *testing.T) {
	e := newProposalEnv()
	e.asProjectMember(false)
	if _, err := e.svc.Proposals(context.Background(), e.info, e.repoID); err != nil {
		t.Errorf("a project viewer reads proposals: %v", err)
	}
	e.members.member, e.members.err = nil, model.ErrNotFound
	e.access.read = false
	if _, err := e.svc.Proposals(context.Background(), e.info, e.repoID); !errors.Is(err, model.ErrNotFound) || errKey(err) != "" {
		t.Errorf("no access: err = %v, want a bare not found", err)
	}
}

// An accepted curation version is the only kind the graph never reads back:
// feeding it to discovery skips it, and Ingest sends the client nothing for it.
func TestNoSelfIngestion_AcceptedCurationIsSkipped(t *testing.T) {
	e := newProposalEnv()
	versions, err := e.svc.AcceptProposal(context.Background(), e.info, e.repoID, e.p.ID)
	if err != nil || len(versions) == 0 {
		t.Fatalf("AcceptProposal: %v, %d versions", err, len(versions))
	}
	v := versions[0]
	cand := model.MemoryGraphCandidate{
		VersionID: v.ID, RepoID: e.repoID, FileID: v.FileID, Version: v.Version, Author: v.Author,
	}
	if state, reason := classifyCandidate(cand); state != model.MemoryGraphSkipped || reason != model.MemorySkipCuration {
		t.Errorf("classifyCandidate = %q/%q, want skipped/curation", state, reason)
	}

	store := &mockMemoryGraphStore{
		undiscovered: [][]model.MemoryGraphCandidate{{cand}},
		repos:        []uuid.UUID{e.repoID},
		pending:      map[uuid.UUID][]model.MemoryGraphPending{},
	}
	g := healthyGraphiti()
	if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if len(g.ingests) != 0 {
		t.Errorf("Ingest sent the client %d episodes for a curation version", len(g.ingests))
	}
	if len(store.inserted) != 1 || store.inserted[0].State != model.MemoryGraphSkipped ||
		store.inserted[0].SkipReason != model.MemorySkipCuration {
		t.Errorf("inserted = %+v, want the curation version skipped", store.inserted)
	}
}
