package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// MemoryStore persists memory files and their versions (*repository.MemoryRepository).
type MemoryStore interface {
	ListCurrent(ctx context.Context, repoID uuid.UUID) ([]model.MemoryVersion, error)
	ListDeleted(ctx context.Context, repoID uuid.UUID) ([]model.MemoryVersion, error)
	EverWritten(ctx context.Context, repoID uuid.UUID) (bool, error)
	GetCurrent(ctx context.Context, repoID uuid.UUID, path string) (*model.MemoryVersion, error)
	Put(ctx context.Context, w model.MemoryWrite) (*model.MemoryVersion, bool, error)
	PutCuration(ctx context.Context, w model.MemoryCurationWrite) ([]model.MemoryVersion, error)
	Delete(ctx context.Context, d model.MemoryDelete) (*model.MemoryVersion, error)
	ListVersions(ctx context.Context, repoID uuid.UUID, path string, beforeVersion, limit int) ([]model.MemoryVersion, error)
	GetVersion(ctx context.Context, repoID, versionID uuid.UUID) (*model.MemoryVersion, error)
	Search(ctx context.Context, s model.MemorySearch) ([]model.MemorySearchHit, error)
}

// MemoryProjectAccess reports whether a user reaches a repository through a
// project, to read and to write (*repository.ProjectSourceRepoRepository).
type MemoryProjectAccess interface {
	UserHasProjectAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)
	UserHasProjectWriteAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)
}

// MemoryUsers looks up the Loom Agent user by email.
type MemoryUsers interface {
	GetByEmail(ctx context.Context, email string) (*model.User, error)
}

// MemoryScope resolves the caller's cross-namespace project scope (*ProjectService).
type MemoryScope interface {
	ResolveScope(ctx context.Context, info *model.AuthInfo, q model.ScopeQuery) (*model.ProjectScope, error)
}

// MemoryNamespaceIDs lists the namespaces a user has a namespace_members row in
// (*repository.NamespaceMemberRepository).
type MemoryNamespaceIDs interface {
	ListNamespaceIDsByUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
}

// MemoryDeps are the collaborators of MemoryService.
type MemoryDeps struct {
	Store            MemoryStore
	Repos            RepoCodeRepos
	NamespaceMembers RepoCodeNamespaceMembers
	ProjectAccess    MemoryProjectAccess
	Users            MemoryUsers
	Scope            MemoryScope
	NamespaceIDs     MemoryNamespaceIDs
	AgentUserEmail   string // LOOM_AGENT_USER; "" when Loom is not configured

	// Facts is the memory graph's store; nil when Graphiti is not configured,
	// which turns the fact features off. GraphStatus is consulted only when
	// Facts is set: the health probe leaves its last verdict behind when
	// Graphiti is switched off.
	Facts       MemoryFactStore
	GraphStatus MemoryGraphStatus

	// Embedder embeds search queries for fact search; nil ranks facts by
	// keyword alone. EmbeddingModel names the model (OLLAMA_MODEL), whose
	// fact embeddings the search compares against.
	Embedder       MemoryQueryEmbedder
	EmbeddingModel string
}

// MemoryService keeps each source repository's Claude memory topic files:
// every version, who made it, and the generated MEMORY.md index. Reads follow
// the repository code-access rule; writes also exclude project viewers.
type MemoryService struct {
	store      MemoryStore
	repos      RepoCodeRepos
	members    RepoCodeNamespaceMembers
	access     MemoryProjectAccess
	users      MemoryUsers
	scope      MemoryScope
	nsIDs      MemoryNamespaceIDs
	agentEmail string

	facts          MemoryFactStore
	graphStatus    MemoryGraphStatus
	embedder       MemoryQueryEmbedder
	embeddingModel string
	now            func() time.Time
}

// NewMemoryService creates a MemoryService.
func NewMemoryService(d MemoryDeps) *MemoryService {
	return &MemoryService{
		store: d.Store, repos: d.Repos, members: d.NamespaceMembers, access: d.ProjectAccess,
		users: d.Users, scope: d.Scope, nsIDs: d.NamespaceIDs, agentEmail: d.AgentUserEmail,
		facts: d.Facts, graphStatus: d.GraphStatus, embedder: d.Embedder, embeddingModel: d.EmbeddingModel,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// MemorySet is a repository's live memory files and the index generated from
// them. CanWrite says whether the caller may change them. EverWritten says
// whether the repository ever held a file, deleted ones included: Loom
// imports its local memories only into a store that was never written.
// Deleted holds the tombstones of deleted files, and is nil unless the
// caller asked for them. Facts is nil when Graphiti is not configured;
// InvalidFacts counts each live file's invalid current facts (files with none
// are absent); OpenProposals counts the open curation proposals. IndexSource
// says how Index was ordered.
type MemorySet struct {
	Files          []model.MemoryVersion
	Index          string
	IndexTruncated bool
	CanWrite       bool
	EverWritten    bool
	Deleted        []model.MemoryVersion
	Facts          *MemoryFactsStatus
	InvalidFacts   map[string]int
	OpenProposals  int
	IndexSource    string
}

// The ways MemorySet.Index is ordered.
const (
	MemoryIndexFrontmatter = "frontmatter"
	MemoryIndexRanked      = "ranked"
)

// MemoryVersionPage is one page of a file's history, newest first.
type MemoryVersionPage struct {
	Versions   []model.MemoryVersion
	NextCursor *uuid.UUID
}

func errMemoryFileNotFound() error {
	return model.NewKeyedError(model.ErrNotFound, "memory_file_not_found", "memory file not found", nil)
}

func errMemoryVersionNotFound() error {
	return model.NewKeyedError(model.ErrNotFound, "memory_version_not_found", "memory version not found", nil)
}

// canRead checks the caller may read the repository's memories.
func (s *MemoryService) canRead(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) error {
	_, _, err := resolveRepoAccess(ctx, s.repos, s.members, s.access, info, repoID)
	return err
}

// writeAllowed reports whether the caller may change the repository's
// memories: a system admin, a namespace member, or a project owner, admin or
// member. A project viewer reads but does not write, and gets (false, nil).
func (s *MemoryService) writeAllowed(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (bool, error) {
	_, reach, err := resolveRepoAccess(ctx, s.repos, s.members, s.access, info, repoID)
	if err != nil {
		return false, err
	}
	if reach != reachProject {
		return true, nil
	}
	ok, err := s.access.UserHasProjectWriteAccess(ctx, info.UserID, repoID)
	if err != nil {
		return false, fmt.Errorf("checking project write access: %w", err)
	}
	return ok, nil
}

// canWrite checks the caller may change the repository's memories; a caller
// who can read but not write (a project viewer) gets memory_write_forbidden.
func (s *MemoryService) canWrite(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) error {
	ok, err := s.writeAllowed(ctx, info, repoID)
	if err != nil {
		return err
	}
	if !ok {
		return model.NewKeyedError(model.ErrForbidden, "memory_write_forbidden",
			"project viewers cannot change repository memories", nil)
	}
	return nil
}

// author says who a write is by: the Loom Agent user writes as Claude,
// everyone else as a human.
func (s *MemoryService) author(ctx context.Context, info *model.AuthInfo) (string, error) {
	if s.agentEmail == "" || s.users == nil {
		return model.MemoryAuthorHuman, nil
	}
	u, err := s.users.GetByEmail(ctx, s.agentEmail)
	if errors.Is(err, model.ErrNotFound) {
		return model.MemoryAuthorHuman, nil
	}
	if err != nil {
		return "", fmt.Errorf("looking up the loom agent user: %w", err)
	}
	if u != nil && u.ID == info.UserID {
		return model.MemoryAuthorClaude, nil
	}
	return model.MemoryAuthorHuman, nil
}

// List returns the repository's live memory files and the generated
// MEMORY.md, whether the caller may write, and whether the repository ever
// held a file. With includeDeleted it also returns the tombstones of deleted
// files, never mixed into Files.
func (s *MemoryService) List(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, includeDeleted bool) (*MemorySet, error) {
	if err := s.canRead(ctx, info, repoID); err != nil {
		return nil, err
	}
	canWrite, err := s.writeAllowed(ctx, info, repoID)
	if err != nil {
		return nil, err
	}
	files, err := s.store.ListCurrent(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("listing memories: %w", err)
	}
	// A separate read: a write landing between the two can only leave files
	// empty beside ever_written true, which Loom takes as "don't import".
	ever, err := s.store.EverWritten(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("checking whether memories were ever written: %w", err)
	}
	index, truncated := buildMemoryIndex(files)
	set := &MemorySet{
		Files: files, Index: index, IndexTruncated: truncated, CanWrite: canWrite, EverWritten: ever,
		InvalidFacts: map[string]int{}, IndexSource: MemoryIndexFrontmatter,
	}
	if s.facts != nil {
		// The fact fields are enrichment: a fault in reading them must not
		// fail the list, which Loom's launch fetch depends on. factsForList
		// writes to set only after both reads succeed, so the fields stay degraded.
		if err := s.factsForList(ctx, repoID, set); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("repository_id", repoID.String()).
				Msg("reading memory facts for the memory list; listing without them")
		}
	}
	if includeDeleted {
		if set.Deleted, err = s.store.ListDeleted(ctx, repoID); err != nil {
			return nil, fmt.Errorf("listing deleted memories: %w", err)
		}
	}
	return set, nil
}

// Get returns a live file's current version.
func (s *MemoryService) Get(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string) (*model.MemoryVersion, error) {
	if err := s.canRead(ctx, info, repoID); err != nil {
		return nil, err
	}
	if err := validateMemoryPath(path); err != nil {
		return nil, err
	}
	v, err := s.store.GetCurrent(ctx, repoID, path)
	if errors.Is(err, model.ErrNotFound) {
		return nil, errMemoryFileNotFound()
	}
	if err != nil {
		return nil, fmt.Errorf("getting memory file: %w", err)
	}
	return v, nil
}

// Put writes a file's content; created is false when it matched the current
// version and nothing was written.
func (s *MemoryService) Put(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path, content string, meta model.MemoryWriteMeta) (*model.MemoryVersion, bool, error) {
	if err := s.canWrite(ctx, info, repoID); err != nil {
		return nil, false, err
	}
	if err := validateMemoryPath(path); err != nil {
		return nil, false, err
	}
	if err := validateMemoryContent(content); err != nil {
		return nil, false, err
	}
	meta, err := normalizeMemoryMeta(meta)
	if err != nil {
		return nil, false, err
	}
	author, err := s.author(ctx, info)
	if err != nil {
		return nil, false, err
	}
	userID := info.UserID
	v, created, err := s.store.Put(ctx, model.MemoryWrite{
		RepoID: repoID, Path: path, Content: content, ContentHash: memoryContentHash(content),
		Author: author, UserID: &userID, Meta: meta, MaxLiveFiles: MemoryMaxLiveFiles,
	})
	if err != nil {
		return nil, false, fmt.Errorf("writing memory file: %w", err)
	}
	return v, created, nil
}

// Delete deletes a live file, keeping its history.
func (s *MemoryService) Delete(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string, meta model.MemoryWriteMeta) error {
	if err := s.canWrite(ctx, info, repoID); err != nil {
		return err
	}
	if err := validateMemoryPath(path); err != nil {
		return err
	}
	meta, err := normalizeMemoryMeta(meta)
	if err != nil {
		return err
	}
	author, err := s.author(ctx, info)
	if err != nil {
		return err
	}
	userID := info.UserID
	_, err = s.store.Delete(ctx, model.MemoryDelete{RepoID: repoID, Path: path, Author: author, UserID: &userID, Meta: meta})
	if errors.Is(err, model.ErrNotFound) {
		return errMemoryFileNotFound()
	}
	if err != nil {
		return fmt.Errorf("deleting memory file: %w", err)
	}
	return nil
}

// Versions returns one page of a file's history, newest first, without
// content. The cursor is the last ID of the previous page; it must be a
// version of the same file.
func (s *MemoryService) Versions(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string, cursor *uuid.UUID, limit int) (*MemoryVersionPage, error) {
	if err := s.canRead(ctx, info, repoID); err != nil {
		return nil, err
	}
	if err := validateMemoryPath(path); err != nil {
		return nil, err
	}
	switch {
	case limit <= 0:
		limit = MemoryHistoryDefaultLimit
	case limit > MemoryHistoryMaxLimit:
		limit = MemoryHistoryMaxLimit
	}
	before := 0
	if cursor != nil {
		v, err := s.store.GetVersion(ctx, repoID, *cursor)
		if errors.Is(err, model.ErrNotFound) {
			return nil, errMemoryVersionNotFound()
		}
		if err != nil {
			return nil, fmt.Errorf("resolving memory history cursor: %w", err)
		}
		if v.Path != path {
			return nil, errMemoryVersionNotFound()
		}
		before = v.Version
	}
	versions, err := s.store.ListVersions(ctx, repoID, path, before, limit+1)
	if err != nil {
		return nil, fmt.Errorf("listing memory versions: %w", err)
	}
	if cursor == nil && len(versions) == 0 {
		return nil, errMemoryFileNotFound()
	}
	page := &MemoryVersionPage{Versions: versions}
	if len(versions) > limit {
		page.Versions = versions[:limit]
		next := page.Versions[limit-1].ID
		page.NextCursor = &next
	}
	return page, nil
}

// Version returns one version of a file of the repository, with content.
func (s *MemoryService) Version(ctx context.Context, info *model.AuthInfo, repoID, versionID uuid.UUID) (*model.MemoryVersion, error) {
	if err := s.canRead(ctx, info, repoID); err != nil {
		return nil, err
	}
	v, err := s.store.GetVersion(ctx, repoID, versionID)
	if errors.Is(err, model.ErrNotFound) {
		return nil, errMemoryVersionNotFound()
	}
	if err != nil {
		return nil, fmt.Errorf("getting memory version: %w", err)
	}
	return v, nil
}

// MemorySearchResult is one page of file hits, best first. Truncated says
// more files matched than the page holds. Facts is the ranked facts section.
type MemorySearchResult struct {
	Hits      []model.MemorySearchHit
	Truncated bool
	Facts     MemoryFactResults
}

// Search finds the memory files any of whose versions match query, best first,
// one hit per file: the current version if it matches, else the newest match,
// so a hit may be a superseded version or belong to a deleted file. With repoID it
// searches that repository, after the same read check as List. Without, it
// searches every repository the caller may read: those of the caller's
// namespaces and of the projects in their scope, or all of them for an admin.
// That set equals resolveRepoAccess's, except that an admin with
// hide_non_member_projects sees only their memberships. A system key that is
// not an admin searches nothing. The facts section ranks the facts of the same
// repositories (see searchFacts); a fault there is logged and leaves the
// facts section off, with the file hits intact. A limit outside 1 to MemorySearchMaxLimit
// becomes the default or the maximum.
func (s *MemoryService) Search(ctx context.Context, info *model.AuthInfo, query string, repoID *uuid.UUID, limit int) (*MemorySearchResult, error) {
	switch {
	case limit <= 0:
		limit = MemorySearchDefaultLimit
	case limit > MemorySearchMaxLimit:
		limit = MemorySearchMaxLimit
	}
	// One more than the page, to tell whether more files matched.
	q := model.MemorySearch{Query: query, RepoID: repoID, Limit: limit + 1}
	if repoID != nil {
		if err := s.canRead(ctx, info, *repoID); err != nil {
			return nil, err
		}
	} else {
		if info.IsSystemKey() && info.GlobalRole != model.RoleAdmin {
			return &MemorySearchResult{Hits: []model.MemorySearchHit{}, Facts: s.factsNotSearched()}, nil
		}
		scope, err := s.scope.ResolveScope(ctx, info, model.ScopeQuery{})
		if err != nil {
			return nil, fmt.Errorf("resolving memory search scope: %w", err)
		}
		if scope.AllProjects {
			q.All = true
		} else {
			if q.NamespaceIDs, err = s.nsIDs.ListNamespaceIDsByUser(ctx, info.UserID); err != nil {
				return nil, fmt.Errorf("listing namespace memberships: %w", err)
			}
			q.ProjectIDs = scope.IDs()
			if len(q.NamespaceIDs) == 0 && len(q.ProjectIDs) == 0 {
				return &MemorySearchResult{Hits: []model.MemorySearchHit{}, Facts: s.factsNotSearched()}, nil
			}
		}
	}
	hits, err := s.store.Search(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("searching memories: %w", err)
	}
	res := &MemorySearchResult{Hits: hits}
	if len(hits) > limit {
		res.Hits, res.Truncated = hits[:limit], true
	}
	if res.Hits == nil {
		res.Hits = []model.MemorySearchHit{}
	}
	// The facts are enrichment, as in List: a fault in reading them must not
	// lose the file hits, so the section degrades to off.
	if res.Facts, err = s.searchFacts(ctx, q, limit); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("searching memory facts; returning the file hits without them")
		res.Facts = factsIdle(MemoryFactModeOff)
	}
	return res, nil
}
