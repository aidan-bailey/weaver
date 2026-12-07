package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// MemoryProposalFileView is one file a proposal rewrites: the version it was
// drafted from and the content it would write.
type MemoryProposalFileView struct {
	Path            string
	BaseVersionID   uuid.UUID
	BaseVersion     int
	ProposedContent string
}

// MemoryProposalFact is a fact behind a proposal. Kind is "invalid" or
// "duplicate", from its issue key; ReplacedBy is the text of the facts that
// replaced an invalid one.
type MemoryProposalFact struct {
	ID         uuid.UUID
	Fact, Kind string
	ReplacedBy []string
}

// MemoryProposalView is an open proposal as the audit page lists it. Stale is
// worked out at read time: a file it rewrites is gone or has a newer version
// than the one it was drafted from.
type MemoryProposalView struct {
	ID        uuid.UUID
	Reason    string
	CreatedAt time.Time
	Stale     bool
	Files     []MemoryProposalFileView
	Facts     []MemoryProposalFact
}

func errMemoryProposalNotFound() error {
	return model.NewKeyedError(model.ErrNotFound, "memory_proposal_not_found", "memory proposal not found", nil)
}

func errMemoryProposalNotOpen() error {
	return model.NewKeyedError(model.ErrConflict, "memory_proposal_not_open", "the proposal is no longer open", nil)
}

// issueKind says what kind of issue a key stands for, from its prefix
// ("invalid:<fact>:<version>", "duplicate:<fact>:<versions>"), and the fact it names.
func issueKind(key string) (kind string, factID uuid.UUID, ok bool) {
	parts := strings.SplitN(key, ":", 3)
	if len(parts) < 2 {
		return "", uuid.Nil, false
	}
	id, err := uuid.Parse(parts[1])
	if err != nil {
		return "", uuid.Nil, false
	}
	return parts[0], id, true
}

// Proposals returns the repository's open curation proposals, newest first.
func (s *MemoryService) Proposals(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) ([]MemoryProposalView, error) {
	if err := s.canRead(ctx, info, repoID); err != nil {
		return nil, err
	}
	if s.facts == nil {
		return nil, errMemoryFactsDisabled()
	}
	open, err := s.facts.OpenProposals(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("listing memory proposals: %w", err)
	}
	out := make([]MemoryProposalView, 0, len(open))
	if len(open) == 0 {
		return out, nil
	}
	current, err := s.store.ListCurrent(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("listing memories: %w", err)
	}
	byPath := make(map[string]model.MemoryVersion, len(current))
	for _, v := range current {
		byPath[v.Path] = v
	}
	g, err := s.facts.FactGraph(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("reading memory facts: %w", err)
	}
	facts := factIndex(computeFactView(g), g)

	// The store lists oldest first.
	for i := len(open) - 1; i >= 0; i-- {
		p := open[i]
		v := MemoryProposalView{
			ID: p.ID, Reason: p.Reason, CreatedAt: p.CreatedAt, Stale: proposalStale(p, byPath),
			Files: make([]MemoryProposalFileView, 0, len(p.Files)), Facts: []MemoryProposalFact{},
		}
		for _, f := range p.Files {
			v.Files = append(v.Files, MemoryProposalFileView{
				Path: f.Path, BaseVersionID: f.BaseVersionID, BaseVersion: f.BaseVersion, ProposedContent: f.ProposedContent,
			})
		}
		kinds := map[uuid.UUID]string{}
		for _, key := range p.IssueKeys {
			if kind, id, ok := issueKind(key); ok && kinds[id] == "" {
				kinds[id] = kind
			}
		}
		for _, id := range p.FactIDs {
			f, ok := facts[id]
			if !ok {
				continue
			}
			pf := MemoryProposalFact{ID: id, Fact: f.Fact, Kind: kinds[id], ReplacedBy: make([]string, 0, len(f.ReplacedBy))}
			for _, r := range f.ReplacedBy {
				pf.ReplacedBy = append(pf.ReplacedBy, r.Fact)
			}
			v.Facts = append(v.Facts, pf)
		}
		out = append(out, v)
	}
	return out, nil
}

// openProposal reads a proposal of the repository that is still open. Reading
// it through the repository also keeps a caller with write access to one
// repository from deciding another's proposal.
func (s *MemoryService) openProposal(ctx context.Context, repoID, id uuid.UUID) (*model.MemoryProposal, error) {
	p, err := s.facts.GetProposal(ctx, repoID, id)
	if errors.Is(err, model.ErrNotFound) {
		return nil, errMemoryProposalNotFound()
	}
	if err != nil {
		return nil, fmt.Errorf("getting memory proposal: %w", err)
	}
	if p.Status != model.MemoryProposalOpen {
		return nil, errMemoryProposalNotOpen()
	}
	return p, nil
}

// AcceptProposal writes the proposal's files as curation versions by the
// accepting user, in one transaction, and returns them. A file that changed
// since the proposal was drafted, or is gone, fails it with memory_proposal_stale.
// Curation versions never reach the graph: discovery skips them.
func (s *MemoryService) AcceptProposal(ctx context.Context, info *model.AuthInfo, repoID, id uuid.UUID) ([]model.MemoryVersion, error) {
	if err := s.canWrite(ctx, info, repoID); err != nil {
		return nil, err
	}
	if s.facts == nil {
		return nil, errMemoryFactsDisabled()
	}
	p, err := s.openProposal(ctx, repoID, id)
	if err != nil {
		return nil, err
	}
	w := model.MemoryCurationWrite{RepoID: repoID, ProposalID: p.ID, UserID: info.UserID}
	for _, f := range p.Files {
		if err := validateMemoryContent(f.ProposedContent); err != nil {
			return nil, err
		}
		w.Files = append(w.Files, model.MemoryCurationFile{
			Path: f.Path, BaseVersionID: f.BaseVersionID, Content: f.ProposedContent, ContentHash: memoryContentHash(f.ProposedContent),
		})
	}
	versions, err := s.store.PutCuration(ctx, w)
	if err != nil {
		return nil, fmt.Errorf("accepting memory proposal: %w", err)
	}
	return versions, nil
}

// decideProposal moves an open proposal of the repository to the status.
func (s *MemoryService) decideProposal(ctx context.Context, info *model.AuthInfo, repoID, id uuid.UUID, to string) error {
	if err := s.canWrite(ctx, info, repoID); err != nil {
		return err
	}
	if s.facts == nil {
		return errMemoryFactsDisabled()
	}
	if _, err := s.openProposal(ctx, repoID, id); err != nil {
		return err
	}
	err := s.facts.SetProposalStatus(ctx, id, model.MemoryProposalOpen, to, info.UserID)
	if errors.Is(err, model.ErrConflict) {
		return errMemoryProposalNotOpen() // decided between the read and the write
	}
	if err != nil {
		return fmt.Errorf("setting memory proposal %s: %w", to, err)
	}
	return nil
}

// RejectProposal turns a proposal down; its issues are not drafted again.
func (s *MemoryService) RejectProposal(ctx context.Context, info *model.AuthInfo, repoID, id uuid.UUID) error {
	return s.decideProposal(ctx, info, repoID, id, model.MemoryProposalRejected)
}

// RegenerateProposal supersedes a proposal and asks for curation to run now,
// which drafts a fresh one from the files as they are.
func (s *MemoryService) RegenerateProposal(ctx context.Context, info *model.AuthInfo, repoID, id uuid.UUID) error {
	if err := s.decideProposal(ctx, info, repoID, id, model.MemoryProposalSuperseded); err != nil {
		return err
	}
	if err := s.facts.SetCurationDue(ctx, repoID, s.now()); err != nil {
		return fmt.Errorf("scheduling memory curation: %w", err)
	}
	return nil
}
