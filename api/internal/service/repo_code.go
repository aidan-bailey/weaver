package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/serenaclient"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// RepoCodeRepos loads source repositories; it reports model.ErrNotFound for a
// missing or deleted one.
type RepoCodeRepos interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error)
}

// RepoCodeNamespaceMembers looks up a user's membership of a namespace.
type RepoCodeNamespaceMembers interface {
	GetByNamespaceAndUser(ctx context.Context, namespaceID, userID uuid.UUID) (*model.NamespaceMember, error)
}

// RepoCodeProjectAccess reports whether a user reaches a repository through a
// project (see ProjectSourceRepoRepository.UserHasProjectAccess).
type RepoCodeProjectAccess interface {
	UserHasProjectAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)
}

// RepoCodeMirrors reports the mirror status of repositories.
type RepoCodeMirrors interface {
	Statuses(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error)
}

// RepoCodeReader reads a repository's bare git mirror (gitmirror.Reader).
type RepoCodeReader interface {
	Exists(repoID uuid.UUID) bool
	Refs(ctx context.Context, repoID uuid.UUID) (model.CodeRefList, error)
	Resolve(ctx context.Context, repoID uuid.UUID, ref string) (model.CodeRef, error)
	Tree(ctx context.Context, repoID uuid.UUID, commit, path string, recursive bool) (model.CodeTree, error)
	File(ctx context.Context, repoID uuid.UUID, commit, path string, rng model.CodeFileRange) (model.CodeFile, error)
	Search(ctx context.Context, repoID uuid.UUID, commit, query string, opts model.CodeSearchOptions) (model.CodeSearchResult, error)
	ResolveRev(ctx context.Context, repoID uuid.UUID, rev string) (model.CodeRef, error)
	MergeBase(ctx context.Context, repoID uuid.UUID, a, b string) (string, error)
	Commits(ctx context.Context, repoID uuid.UUID, base, head string) (model.CodeCommitList, error)
	Diff(ctx context.Context, repoID uuid.UUID, from, to string) (model.CodeDiff, error)
}

// RepoCodeSymbols answers symbol queries from a repository's code intelligence
// instance (serenaclient.Client). It does not check who may ask.
type RepoCodeSymbols interface {
	Overview(ctx context.Context, repoID uuid.UUID, path string) (model.CodeSymbolOverview, error)
	Find(ctx context.Context, repoID uuid.UUID, q model.CodeSymbolQuery) (model.CodeSymbolMatches, error)
	References(ctx context.Context, repoID uuid.UUID, name, path string) (model.CodeSymbolReferences, error)
}

// RepoCodeDeps are the collaborators of RepoCodeService. A nil Reader means
// mirroring is off; a nil Symbols means code intelligence is not configured.
type RepoCodeDeps struct {
	Repos            RepoCodeRepos
	NamespaceMembers RepoCodeNamespaceMembers
	ProjectAccess    RepoCodeProjectAccess
	Mirrors          RepoCodeMirrors
	Reader           RepoCodeReader
	Symbols          RepoCodeSymbols
}

// RepoCodeService lets a caller read code in a repository's mirror. It
// decides who may read and whether the mirror is ready; the reader does the
// reading.
type RepoCodeService struct {
	repos   RepoCodeRepos
	members RepoCodeNamespaceMembers
	access  RepoCodeProjectAccess
	mirrors RepoCodeMirrors
	reader  RepoCodeReader
	symbols RepoCodeSymbols
}

// NewRepoCodeService creates a RepoCodeService.
func NewRepoCodeService(d RepoCodeDeps) *RepoCodeService {
	return &RepoCodeService{
		repos:   d.Repos,
		members: d.NamespaceMembers,
		access:  d.ProjectAccess,
		mirrors: d.Mirrors,
		reader:  d.Reader,
		symbols: d.Symbols,
	}
}

// RepoCodeBranches is a repository's branches and tags as of the last mirror
// sync. Truncated is set when the mirror has more refs than were listed.
type RepoCodeBranches struct {
	DefaultBranch string
	Branches      []model.CodeBranch
	Tags          []model.CodeBranch
	Truncated     bool
	SyncedAt      *time.Time
}

// RepoCodeAt says what a code read was served from: the ref's resolved name,
// its commit and when the mirror last synced successfully.
type RepoCodeAt struct {
	Ref, Commit string
	SyncedAt    *time.Time
}

// Branches lists the branches and tags of a repository's mirror and its default
// branch.
func (s *RepoCodeService) Branches(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*RepoCodeBranches, error) {
	syncedAt, err := s.ready(ctx, info, repoID)
	if err != nil {
		return nil, err
	}
	refs, err := s.reader.Refs(ctx, repoID)
	if err != nil {
		return nil, mapRepoCodeError(fmt.Errorf("listing mirror refs: %w", err))
	}
	return &RepoCodeBranches{
		DefaultBranch: refs.DefaultBranch,
		Branches:      refs.Branches,
		Tags:          refs.Tags,
		Truncated:     refs.Truncated,
		SyncedAt:      syncedAt,
	}, nil
}

// Tree lists a directory of the repository at ref ("" is the default branch).
func (s *RepoCodeService) Tree(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, ref, path string, recursive bool) (*RepoCodeAt, *model.CodeTree, error) {
	at, err := s.at(ctx, info, repoID, ref)
	if err != nil {
		return nil, nil, err
	}
	tree, err := s.reader.Tree(ctx, repoID, at.Commit, path, recursive)
	if err != nil {
		return nil, nil, mapRepoCodeError(fmt.Errorf("reading mirror tree: %w", err))
	}
	return at, &tree, nil
}

// File reads a file of the repository at ref ("" is the default branch).
func (s *RepoCodeService) File(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, ref, path string, rng model.CodeFileRange) (*RepoCodeAt, *model.CodeFile, error) {
	if rng.StartLine < 0 || rng.EndLine < 0 || (rng.StartLine > 0 && rng.EndLine > 0 && rng.EndLine < rng.StartLine) {
		// Checked after access so a caller without it learns nothing.
		if _, err := s.visibleRepo(ctx, info, repoID); err != nil {
			return nil, nil, err
		}
		return nil, nil, model.NewKeyedError(model.ErrValidation, "invalid_line_range", "invalid line range", nil)
	}
	at, err := s.at(ctx, info, repoID, ref)
	if err != nil {
		return nil, nil, err
	}
	file, err := s.reader.File(ctx, repoID, at.Commit, path, rng)
	if err != nil {
		return nil, nil, mapRepoCodeError(fmt.Errorf("reading mirror file: %w", err))
	}
	return at, &file, nil
}

// Search greps the repository at ref ("" is the default branch).
func (s *RepoCodeService) Search(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, ref, query string, opts model.CodeSearchOptions) (*RepoCodeAt, *model.CodeSearchResult, error) {
	at, err := s.at(ctx, info, repoID, ref)
	if err != nil {
		return nil, nil, err
	}
	res, err := s.reader.Search(ctx, repoID, at.Commit, query, opts)
	if err != nil {
		return nil, nil, mapRepoCodeError(fmt.Errorf("searching mirror: %w", err))
	}
	return at, &res, nil
}

// RepoCodeRev is one side of a comparison: the branch or tag it was read from
// ("" when it was given as a commit hash) and its commit.
type RepoCodeRev struct {
	Ref, Commit string
}

// RepoCodeCompare is a comparison of two revisions, as a pull request shows
// them: their merge base, the commits head adds (head ^base, newest first) and
// the diff from the merge base to head.
type RepoCodeCompare struct {
	Base, Head RepoCodeRev
	MergeBase  string
	Commits    model.CodeCommitList
	Diff       model.CodeDiff
	SyncedAt   *time.Time
}

// Compare compares head with base. Each is a branch or tag name or a full
// commit hash, which reads after its branch is gone; "" is the default branch.
// Two revisions that share no history give 409 no_merge_base.
func (s *RepoCodeService) Compare(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, base, head string) (*RepoCodeCompare, error) {
	syncedAt, err := s.ready(ctx, info, repoID)
	if err != nil {
		return nil, err
	}
	b, err := s.reader.ResolveRev(ctx, repoID, base)
	if err != nil {
		return nil, withRevision(mapRepoCodeError(fmt.Errorf("resolving the base: %w", err)), "base")
	}
	h, err := s.reader.ResolveRev(ctx, repoID, head)
	if err != nil {
		return nil, withRevision(mapRepoCodeError(fmt.Errorf("resolving the head: %w", err)), "head")
	}
	mergeBase, err := s.reader.MergeBase(ctx, repoID, b.Commit, h.Commit)
	if err != nil {
		return nil, mapRepoCodeError(fmt.Errorf("finding the merge base: %w", err))
	}
	if mergeBase == "" {
		return nil, model.NewKeyedError(model.ErrConflict, "no_merge_base", "the two commits share no history", nil)
	}
	commits, err := s.reader.Commits(ctx, repoID, b.Commit, h.Commit)
	if err != nil {
		return nil, mapRepoCodeError(fmt.Errorf("listing the commits: %w", err))
	}
	diff, err := s.reader.Diff(ctx, repoID, mergeBase, h.Commit)
	if err != nil {
		return nil, mapRepoCodeError(fmt.Errorf("reading the diff: %w", err))
	}
	return &RepoCodeCompare{
		Base:      RepoCodeRev{Ref: b.Name, Commit: b.Commit},
		Head:      RepoCodeRev{Ref: h.Name, Commit: h.Commit},
		MergeBase: mergeBase,
		Commits:   commits,
		Diff:      diff,
		SyncedAt:  syncedAt,
	}, nil
}

// withRevision tags a ref_not_found with the side of the comparison it was
// raised for ("base" or "head"), so a pull request can tell a branch that is
// gone from a commit that is. The tagged error wraps err, so its message and
// its chain stay the mirror's. Any other error passes through.
func withRevision(err error, side string) error {
	var ke *model.KeyedError
	if errors.As(err, &ke) && ke.Key == "ref_not_found" {
		return &model.KeyedError{Err: err, Key: ke.Key, Params: map[string]string{"revision": side}}
	}
	return err
}

// at checks access and readiness, then resolves ref to the commit every read
// uses, so a branch moving mid-request cannot split one response across two
// commits.
func (s *RepoCodeService) at(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, ref string) (*RepoCodeAt, error) {
	syncedAt, err := s.ready(ctx, info, repoID)
	if err != nil {
		return nil, err
	}
	resolved, err := s.reader.Resolve(ctx, repoID, ref)
	if err != nil {
		return nil, mapRepoCodeError(fmt.Errorf("resolving ref: %w", err))
	}
	return &RepoCodeAt{Ref: resolved.Name, Commit: resolved.Commit, SyncedAt: syncedAt}, nil
}

// visibleRepo loads the repository and checks the caller may read it (see
// resolveRepoAccess).
func (s *RepoCodeService) visibleRepo(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*model.SourceRepo, error) {
	repo, _, err := resolveRepoAccess(ctx, s.repos, s.members, s.access, info, repoID)
	return repo, err
}

// ready checks access, then that the mirror can be read, and returns when it
// last synced. A mirror whose latest sync failed is still served from its last
// good sync.
func (s *RepoCodeService) ready(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*time.Time, error) {
	if _, err := s.visibleRepo(ctx, info, repoID); err != nil {
		return nil, err
	}
	return s.mirrorReady(ctx, repoID)
}

// mirrorReady checks that the mirror can be read and returns when it last
// synced. The caller has already checked access.
func (s *RepoCodeService) mirrorReady(ctx context.Context, repoID uuid.UUID) (*time.Time, error) {
	if s.reader == nil {
		return nil, model.NewKeyedError(model.ErrUnavailable, "mirror_unavailable", "repository mirroring is not available", nil)
	}
	statuses, err := s.mirrors.Statuses(ctx, []uuid.UUID{repoID})
	if err != nil {
		return nil, fmt.Errorf("loading mirror status: %w", err)
	}
	st, ok := statuses[repoID]
	if !ok || st.Status == model.MirrorStatusNone || st.Status == "" {
		return nil, model.NewKeyedError(model.ErrConflict, "repo_not_mirrored", "repository is not mirrored", nil)
	}
	if st.LastSyncedAt == nil || !s.reader.Exists(repoID) {
		return nil, errMirrorNotReady()
	}
	return st.LastSyncedAt, nil
}

func errMirrorNotReady() error {
	return model.NewKeyedError(model.ErrConflict, "mirror_not_ready", "the repository mirror is not ready yet", nil)
}

// mapRepoCodeError turns a reader sentinel into a keyed error. Anything else
// passes through for the handler to log as a 500.
func mapRepoCodeError(err error) error {
	switch {
	case errors.Is(err, gitmirror.ErrRefNotFound):
		return model.NewKeyedError(model.ErrNotFound, "ref_not_found", "branch or tag not found", nil)
	case errors.Is(err, gitmirror.ErrPathNotFound):
		return model.NewKeyedError(model.ErrNotFound, "path_not_found", "path not found in this ref", nil)
	case errors.Is(err, gitmirror.ErrInvalidRef):
		return model.NewKeyedError(model.ErrValidation, "invalid_ref", "invalid ref", nil)
	case errors.Is(err, gitmirror.ErrInvalidPath):
		return model.NewKeyedError(model.ErrValidation, "invalid_path", "invalid path", nil)
	case errors.Is(err, gitmirror.ErrInvalidQuery):
		msg := "invalid search query"
		if why := gitmirror.QueryReason(err); why != "" {
			msg += ": " + why
		}
		return model.NewKeyedError(model.ErrValidation, "invalid_query", msg, nil)
	case errors.Is(err, gitmirror.ErrFileTooLarge):
		return model.NewKeyedError(model.ErrValidation, "file_too_large", "file is too large to read", nil)
	case errors.Is(err, gitmirror.ErrBusy), errors.Is(err, gitmirror.ErrTimeout):
		return model.NewKeyedError(model.ErrUnavailable, "mirror_busy", "the repository mirror is busy, try again", nil)
	case errors.Is(err, gitmirror.ErrMirrorMissing):
		// The mirror vanished after the readiness check.
		return errMirrorNotReady()
	}
	return err
}

// Symbols lists the top-level symbols of the file at path, at the mirror's
// head.
func (s *RepoCodeService) Symbols(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string) (*RepoCodeAt, *model.CodeSymbolOverview, error) {
	at, path, err := s.symbolsAt(ctx, info, repoID, path, true)
	if err != nil {
		return nil, nil, err
	}
	res, err := s.symbols.Overview(ctx, repoID, path)
	if err != nil {
		return nil, nil, mapSymbolsError(ctx, fmt.Errorf("reading symbol overview: %w", err), "")
	}
	at.Commit = res.Commit
	return at, &res, nil
}

// FindSymbols searches for symbols by name, in q.Path (a file, a directory or
// "" for the whole repository), at the mirror's head.
func (s *RepoCodeService) FindSymbols(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, q model.CodeSymbolQuery) (*RepoCodeAt, *model.CodeSymbolMatches, error) {
	at, path, err := s.symbolsAt(ctx, info, repoID, q.Path, false)
	if err != nil {
		return nil, nil, err
	}
	q.Path = path
	res, err := s.symbols.Find(ctx, repoID, q)
	if err != nil {
		return nil, nil, mapSymbolsError(ctx, fmt.Errorf("finding symbols: %w", err), q.Name)
	}
	at.Commit = res.Commit
	return at, &res, nil
}

// SymbolReferences lists where the symbol name, declared in the file at path, is
// referred to, at the mirror's head.
func (s *RepoCodeService) SymbolReferences(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, name, path string) (*RepoCodeAt, *model.CodeSymbolReferences, error) {
	at, path, err := s.symbolsAt(ctx, info, repoID, path, true)
	if err != nil {
		return nil, nil, err
	}
	res, err := s.symbols.References(ctx, repoID, name, path)
	if err != nil {
		return nil, nil, mapSymbolsError(ctx, fmt.Errorf("finding symbol references: %w", err), name)
	}
	at.Commit = res.Commit
	return at, &res, nil
}

// symbolsAt runs the checks every symbol route shares, in order: access,
// whether code intelligence is configured and switched on for the repository,
// the mirror, then the path. It returns what the mirror serves (Commit is the
// mirror's head, which the caller replaces with the commit the answer was read
// at) and the cleaned path to pass on. A path that must be a file is checked to
// be one; otherwise "" is the whole repository and any other path need only
// exist.
func (s *RepoCodeService) symbolsAt(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string, mustBeFile bool) (*RepoCodeAt, string, error) {
	repo, err := s.visibleRepo(ctx, info, repoID)
	if err != nil {
		return nil, "", err
	}
	if s.symbols == nil {
		return nil, "", model.NewKeyedError(model.ErrUnavailable, "code_intelligence_unavailable", "code intelligence is not available", nil)
	}
	if !repo.CodeIntelligence {
		return nil, "", model.NewKeyedError(model.ErrConflict, "code_intelligence_off", "code intelligence is off for this repository", nil)
	}
	syncedAt, err := s.mirrorReady(ctx, repoID)
	if err != nil {
		return nil, "", err
	}
	head, err := s.reader.Resolve(ctx, repoID, "")
	if err != nil {
		return nil, "", mapRepoCodeError(fmt.Errorf("resolving ref: %w", err))
	}
	at := &RepoCodeAt{Ref: head.Name, Commit: head.Commit, SyncedAt: syncedAt}
	if path == "" && !mustBeFile {
		return at, "", nil
	}
	tree, err := s.reader.Tree(ctx, repoID, head.Commit, path, false)
	if err != nil {
		return nil, "", mapRepoCodeError(fmt.Errorf("reading mirror tree: %w", err))
	}
	if mustBeFile && !(len(tree.Entries) == 1 && tree.Entries[0].Path == tree.Path && tree.Entries[0].Type == model.CodeEntryFile) {
		return nil, "", model.NewKeyedError(model.ErrValidation, "path_not_a_file", "path is not a file", nil)
	}
	return at, tree.Path, nil
}

// mapSymbolsError turns a serenaclient error for a query about name ("" for
// none) into a keyed error. An unrecognised answer passes through for the
// handler to log as a 500. ErrUnavailable covers a wrong token, a refused
// connection and a supervisor failure alike, and the client's message must not
// say which, so the cause is logged here and left out of the keyed error. The
// token travels only as a request header, which no client error quotes.
func mapSymbolsError(ctx context.Context, err error, name string) error {
	var notReady *serenaclient.NotReadyError
	var ambiguous *serenaclient.AmbiguousError
	var query *serenaclient.QueryError
	switch {
	case errors.Is(err, serenaclient.ErrUnavailable):
		log.Ctx(ctx).Warn().Err(err).Msg("code intelligence is unavailable")
		return model.NewKeyedError(model.ErrUnavailable, "code_intelligence_unavailable", "code intelligence is not available", nil)
	case errors.Is(err, serenaclient.ErrBusy):
		return model.NewKeyedError(model.ErrUnavailable, "code_intelligence_busy", "code intelligence is busy, try again", nil)
	case errors.Is(err, serenaclient.ErrWarming):
		return model.NewKeyedError(model.ErrUnavailable, "code_intelligence_warming",
			"code intelligence is still working on an earlier query for this repository (the first one after an update reads the whole repository); try again in a minute, or use search_code", nil)
	case errors.As(err, &notReady) && notReady.State != "":
		return model.NewKeyedError(model.ErrConflict, "code_intelligence_not_ready",
			"code intelligence for this repository is not ready yet ("+notReady.State+")", map[string]string{"state": notReady.State})
	case errors.Is(err, serenaclient.ErrNotReady):
		return model.NewKeyedError(model.ErrConflict, "code_intelligence_not_ready", "code intelligence for this repository is not ready yet", nil)
	case errors.Is(err, serenaclient.ErrUnsupported):
		return model.NewKeyedError(model.ErrConflict, "code_intelligence_unsupported", "no supported language in this repository", nil)
	case errors.Is(err, serenaclient.ErrPathNotFound):
		return model.NewKeyedError(model.ErrNotFound, "path_not_found", "path not found in this ref", nil)
	case errors.Is(err, serenaclient.ErrSymbolNotFound):
		return model.NewKeyedError(model.ErrNotFound, "symbol_not_found", "symbol not found", nil)
	case errors.As(err, &ambiguous) && len(ambiguous.Candidates) > 0:
		list := strings.Join(ambiguous.Candidates, ", ")
		what := strconv.Itoa(len(ambiguous.Candidates)) + " symbols match"
		if name != "" {
			what += " " + name
		}
		return model.NewKeyedError(model.ErrConflict, "symbol_ambiguous",
			what+": "+list+"; ask again with one of these name paths",
			map[string]string{"candidates": list})
	case errors.Is(err, serenaclient.ErrAmbiguous):
		return model.NewKeyedError(model.ErrConflict, "symbol_ambiguous", "several symbols match; ask again with a name path", nil)
	case errors.Is(err, serenaclient.ErrFileUnsupported):
		return model.NewKeyedError(model.ErrValidation, "symbol_file_unsupported", "no language server reads this file", nil)
	case errors.Is(err, serenaclient.ErrTooLarge):
		return model.NewKeyedError(model.ErrValidation, "symbol_answer_too_large", "the answer is too large; narrow it with a path, or leave out bodies", nil)
	case errors.Is(err, serenaclient.ErrQuery):
		// A bare sentinel, or a QueryError with no text, has nothing to say
		// beyond the sentinel's own message.
		text := serenaclient.ErrQuery.Error()
		if errors.As(err, &query) && query.Text != "" {
			text = query.Text
		}
		return model.NewKeyedError(model.ErrValidation, "symbol_query_failed", text, nil)
	}
	return err
}
