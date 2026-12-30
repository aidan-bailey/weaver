package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

// SourceRepoRepository defines persistence for the namespace repository catalog.
type SourceRepoRepository interface {
	Create(ctx context.Context, repo *model.SourceRepo) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error)
	GetByNamespaceAndURL(ctx context.Context, namespaceID uuid.UUID, url string) (*model.SourceRepo, error)
	ListByNamespace(ctx context.Context, namespaceID uuid.UUID, includeArchived bool) ([]model.SourceRepo, error)
	// ListAcross returns one keyset page of repositories in a catalog
	// namespace or linked to a project, ordered by namespace slug, name, ID.
	ListAcross(ctx context.Context, catalogNamespaceIDs, projectIDs []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ScopedSourceRepo, bool, error)
	Update(ctx context.Context, repo *model.SourceRepo) error
}

// RepoLabelOps are the writes that change which labels reach a project's
// items. Each runs with its label checks or strips in one transaction, so a
// repository is never assigned, unassigned or deleted past its labels.
// SourceRepoService has no plain way to assign, unassign or soft-delete.
type RepoLabelOps interface {
	// AssignRepo assigns the repository to the project unless one of its
	// labels has the name of a label of the project; then it writes nothing
	// and returns those names. created is false when it was already assigned.
	// model.ErrNotFound when, under its lock, the project or repository is
	// gone or they are in different namespaces.
	AssignRepo(ctx context.Context, projectID, repoID uuid.UUID) (created bool, clashNames []string, err error)
	// UnassignRepo removes the assignment and the repository's labels from
	// every item of the project. model.ErrNotFound when it is not assigned.
	UnassignRepo(ctx context.Context, projectID, repoID uuid.UUID) ([]model.StrippedLabel, error)
	// DeleteRepo soft-deletes the repository and deletes its labels. It
	// returns the live items that carried one.
	DeleteRepo(ctx context.Context, repoID uuid.UUID) ([]model.ItemRef, error)
}

// ItemRepoLabelOps is the write that changes which labels reach one item.
type ItemRepoLabelOps interface {
	// UnlinkRepo removes the item's link to the repository and the
	// repository's labels from the item. model.ErrNotFound when not linked.
	UnlinkRepo(ctx context.Context, itemID, repoID uuid.UUID) ([]model.StrippedLabel, error)
}

// LabelStripRecorder writes the events of labels a change in reach took off
// items (WorkItemService).
type LabelStripRecorder interface {
	RecordLabelsStripped(ctx context.Context, info *model.AuthInfo, stripped []model.StrippedLabel)
}

// ProjectSourceRepoRepository defines the reads of project repository
// assignments, and the write of a project's home repository. The writes that
// assign and unassign one are RepoLabelOps, which keeps labels in step with
// them.
type ProjectSourceRepoRepository interface {
	IsAssigned(ctx context.Context, projectID, repoID uuid.UUID) (bool, error)
	ListByProject(ctx context.Context, projectID uuid.UUID) ([]model.SourceRepo, error)
	// SetHome sets the project's home repository, or clears it when repoID is
	// nil. It returns an error wrapping model.ErrUnprocessable when the
	// repository is not assigned to the project.
	SetHome(ctx context.Context, projectID uuid.UUID, repoID *uuid.UUID) error
}

// SourceRepoNamespaceLookup resolves a namespace slug and lists every namespace.
type SourceRepoNamespaceLookup interface {
	GetBySlug(ctx context.Context, slug string) (*model.Namespace, error)
	List(ctx context.Context) ([]model.Namespace, error)
}

// SourceRepoNamespaceMembers looks up a user's namespace membership.
type SourceRepoNamespaceMembers interface {
	GetByNamespaceAndUser(ctx context.Context, namespaceID, userID uuid.UUID) (*model.NamespaceMember, error)
	// ListNamespaceIDsByUser returns the namespaces the user has a
	// namespace_members row in, and no others.
	ListNamespaceIDsByUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
}

// SourceRepoProjectLookup resolves a project key in the request's namespace.
type SourceRepoProjectLookup interface {
	GetByKey(ctx context.Context, key string) (*model.Project, error)
}

// SourceRepoProjectMembers looks up a user's project membership.
type SourceRepoProjectMembers interface {
	GetByProjectAndUser(ctx context.Context, projectID, userID uuid.UUID) (*model.ProjectMember, error)
}

// SourceRepoEncryptor encrypts repository access tokens (crypto.Encryptor).
type SourceRepoEncryptor interface {
	Encrypt(plaintext string) (string, error)
}

// SourceRepoAuthSources reports which GitHub owners a namespace's GitHub App
// installations cover (GitHubAppService).
type SourceRepoAuthSources interface {
	AuthSources(ctx context.Context, namespaceID uuid.UUID) (map[string]bool, error)
	// AuthSourcesFor does the same for several namespaces in one query.
	AuthSourcesFor(ctx context.Context, namespaceIDs []uuid.UUID) (map[uuid.UUID]map[string]bool, error)
}

// SourceRepoMirrors reads repositories' mirror status and queues mirror
// syncs (repository.RepoMirrorRepository).
type SourceRepoMirrors interface {
	Statuses(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error)
	// RequestSync queues a sync when the repository is mirrored (linked to a
	// project), reporting whether it did.
	RequestSync(ctx context.Context, id uuid.UUID) (bool, error)
}

// SourceRepoDeps groups SourceRepoService's dependencies.
type SourceRepoDeps struct {
	Repos       SourceRepoRepository
	Assignments ProjectSourceRepoRepository
	Namespaces  SourceRepoNamespaceLookup
	NSMembers   SourceRepoNamespaceMembers
	Projects    SourceRepoProjectLookup
	Members     SourceRepoProjectMembers
	Encryptor   SourceRepoEncryptor
}

// SourceRepoService manages namespace repository catalogs and project
// assignments. Namespace owners/admins manage the catalog; project
// owners/admins choose which catalog repositories their project uses.
type SourceRepoService struct {
	repos       SourceRepoRepository
	assignments ProjectSourceRepoRepository
	namespaces  SourceRepoNamespaceLookup
	nsMembers   SourceRepoNamespaceMembers
	projects    SourceRepoProjectLookup
	members     SourceRepoProjectMembers
	encryptor   SourceRepoEncryptor
	publisher   EventPublisher
	authSources SourceRepoAuthSources
	mirrors     SourceRepoMirrors
	loomSetups  SourceRepoLoomSetups // nil = a created repository is not set up in loom
	cloneBase   string               // Weaver's public base URL for git clones; "" = hosting is off
	labelOps    RepoLabelOps
	labelRec    LabelStripRecorder
	embedCache  *FeatureFlagCache
}

// NewSourceRepoService creates a SourceRepoService.
func NewSourceRepoService(d SourceRepoDeps) *SourceRepoService {
	return &SourceRepoService{
		repos:       d.Repos,
		assignments: d.Assignments,
		namespaces:  d.Namespaces,
		nsMembers:   d.NSMembers,
		projects:    d.Projects,
		members:     d.Members,
		encryptor:   d.Encryptor,
	}
}

// SetPublisher configures the publisher for repository.sync events.
func (s *SourceRepoService) SetPublisher(p EventPublisher) {
	s.publisher = p
}

// SetAuthSources configures how repositories' auth sources are resolved.
// Without it, repositories report only "token" or "none".
func (s *SourceRepoService) SetAuthSources(a SourceRepoAuthSources) {
	s.authSources = a
}

// SetMirrors configures mirror status on catalog and project responses and
// mirror syncs from the Sync action. Without it, responses carry no mirror
// status.
func (s *SourceRepoService) SetMirrors(m SourceRepoMirrors) {
	s.mirrors = m
}

// SourceRepoLoomSetups asks for and drops a repository's loom set-up
// (*repository.LoomSetupRepository).
type SourceRepoLoomSetups interface {
	Request(ctx context.Context, repoID uuid.UUID, retry bool) error
	Clear(ctx context.Context, repoID uuid.UUID) error
}

// SetLoomSetups turns automatic loom set-up on: a repository created from now
// on is asked to get its workspace, and setting or clearing loom_workspace by
// hand drops that request. Called only where loom is configured.
func (s *SourceRepoService) SetLoomSetups(l SourceRepoLoomSetups) {
	s.loomSetups = l
}

// SetCloneURLBase turns on the clone URL on catalog and project responses: the
// URL is baseURL plus the git route's path. "" (the default) leaves it off.
func (s *SourceRepoService) SetCloneURLBase(baseURL string) {
	s.cloneBase = baseURL
}

// cloneURL is the URL git clones repo from: the git route's path under
// baseURL. The route finds the repository by its ID and ignores the name,
// which is for people: git names the clone's directory from the last segment,
// so the name is escaped to a single segment.
func cloneURL(baseURL string, repo *model.SourceRepo) string {
	return strings.TrimRight(baseURL, "/") + "/git/" + repo.ID.String() + "/" + url.PathEscape(repo.Name) + ".git"
}

// SetLabelOps configures the writes that assign, unassign and delete
// repositories together with their labels, and the recorder of the unlabeled
// events an unassign causes. Without them those operations fail.
func (s *SourceRepoService) SetLabelOps(ops RepoLabelOps, rec LabelStripRecorder) {
	s.labelOps = ops
	s.labelRec = rec
}

// SetEmbedCache configures the semantic search flag cache, which gates the
// re-indexing of items whose labels a repository delete removed.
func (s *SourceRepoService) SetEmbedCache(c *FeatureFlagCache) {
	s.embedCache = c
}

var errRepoLabelOpsNotConfigured = errors.New("repository label operations are not configured")

func errRepoLabelClash(names []string) error {
	joined := strings.Join(names, ", ")
	return model.NewKeyedError(model.ErrConflict, "repo_label_clash",
		fmt.Sprintf("this repository's labels clash with labels of this project: %s", joined),
		map[string]string{"names": joined})
}

// CreateSourceRepoInput is the input for registering a repository.
type CreateSourceRepoInput struct {
	URL   string
	Name  *string // nil or blank = the URL path ("owner/repo")
	Token *string // nil or blank = no token
}

// UpdateSourceRepoInput is the input for editing a repository. A nil field
// is left unchanged; Token "" clears the stored token.
type UpdateSourceRepoInput struct {
	Name  *string
	Token *string
	// LoomWorkspaceSet says the request carried loom_workspace; LoomWorkspace
	// nil or blank then clears the mapping.
	LoomWorkspaceSet bool
	LoomWorkspace    *string
	// CodeIntelligence turns the code intelligence service on or off for the
	// repository; nil leaves it. Only a system administrator may set it.
	CodeIntelligence *bool
	// CodeGraph turns the repository's code graph on or off; nil leaves it.
	// Only a system administrator may set it.
	CodeGraph *bool
}

func errRepoURLInvalid() error {
	return model.NewKeyedError(model.ErrValidation, "repo_url_invalid",
		"repository must be a GitHub owner/repo, or an https, http or ssh URL with a repository path", nil)
}

func errRepoURLInUse(url string) error {
	return model.NewKeyedError(model.ErrAlreadyExists, "repo_url_in_use",
		fmt.Sprintf("repository %q is already registered in this namespace", url), map[string]string{"url": url})
}

func errRepoTokenUnsupported() error {
	return model.NewKeyedError(model.ErrValidation, "repo_token_unsupported",
		"access tokens are only supported for GitHub repositories", nil)
}

func errRepoNotInNamespace() error {
	return model.NewKeyedError(model.ErrValidation, "repo_not_in_namespace",
		"repository does not belong to this project's namespace", nil)
}

func errProjectHomeRepoNotAssigned() error {
	return model.NewKeyedError(model.ErrUnprocessable, "project_home_repo_not_assigned",
		"repository is not assigned to this project", nil)
}

// --- Catalog ---

// ListNamespaceRepos returns a namespace's catalog. Requires namespace membership.
func (s *SourceRepoService) ListNamespaceRepos(ctx context.Context, info *model.AuthInfo, slug string, includeArchived bool) ([]model.SourceRepo, error) {
	ns, err := s.namespaceFor(ctx, info, slug)
	if err != nil {
		return nil, err
	}
	repos, err := s.repos.ListByNamespace(ctx, ns.ID, includeArchived)
	if err != nil {
		return nil, fmt.Errorf("listing source repositories: %w", err)
	}
	s.annotateAuth(ctx, &ns.ID, repos)
	return repos, nil
}

// ListAcross returns one page of repositories across namespaces: those linked
// to a project in scope, and, when includeCatalog is set, the whole catalog of
// every namespace the caller may browse. A caller browses the catalogs of the
// namespaces where they have a namespace_members row, or of every namespace
// when scope.AllProjects (an admin without hide_non_member_projects). Project
// membership alone never exposes a catalog. namespaceFilter (slugs) narrows
// the catalogs only; the caller narrowed scope's projects already. An unknown
// slug matches nothing.
func (s *SourceRepoService) ListAcross(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope, namespaceFilter []string, includeCatalog bool, cursor *uuid.UUID, limit int) ([]model.ScopedSourceRepo, bool, error) {
	var catalogIDs []uuid.UUID
	if includeCatalog {
		var err error
		if catalogIDs, err = s.catalogNamespaceIDs(ctx, info, scope, namespaceFilter); err != nil {
			return nil, false, err
		}
	}
	projectIDs := scope.IDs()
	if len(catalogIDs) == 0 && len(projectIDs) == 0 {
		return []model.ScopedSourceRepo{}, false, nil
	}

	rows, hasMore, err := s.repos.ListAcross(ctx, catalogIDs, projectIDs, cursor, limit)
	if err != nil {
		return nil, false, fmt.Errorf("listing source repositories across namespaces: %w", err)
	}
	s.annotateRows(ctx, rows)
	return rows, hasMore, nil
}

// catalogNamespaceIDs returns the namespaces whose whole catalog the caller
// may browse, narrowed to filter's slugs when given. Slugs resolve against
// one namespace listing, never one lookup per slug.
func (s *SourceRepoService) catalogNamespaceIDs(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope, filter []string) ([]uuid.UUID, error) {
	var member []uuid.UUID
	if !scope.AllProjects {
		var err error
		if member, err = s.nsMembers.ListNamespaceIDsByUser(ctx, info.UserID); err != nil {
			return nil, fmt.Errorf("listing namespace memberships: %w", err)
		}
		if len(filter) == 0 {
			return member, nil
		}
	}

	all, err := s.namespaces.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing namespaces: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(all))
	for _, ns := range all {
		if len(filter) > 0 && !slices.Contains(filter, ns.Slug) {
			continue
		}
		if !scope.AllProjects && !slices.Contains(member, ns.ID) {
			continue
		}
		ids = append(ids, ns.ID)
	}
	return ids, nil
}

// annotateRows sets AuthSource, CloneURL and Mirror on each row's repository. The App
// installations of every namespace on the page are looked up in one query.
func (s *SourceRepoService) annotateRows(ctx context.Context, rows []model.ScopedSourceRepo) {
	var nsIDs []uuid.UUID
	for i := range rows {
		if ns := rows[i].Repo.NamespaceID; !slices.Contains(nsIDs, ns) {
			nsIDs = append(nsIDs, ns)
		}
	}
	logins := s.authLoginsFor(ctx, nsIDs)
	repos := make([]model.SourceRepo, len(rows))
	for i := range rows {
		repo := rows[i].Repo
		repo.AuthSource = authSourceFor(&repo, logins[repo.NamespaceID])
		repos[i] = repo
	}
	s.annotateMirrors(ctx, repos)
	for i := range rows {
		rows[i].Repo = repos[i]
	}
}

// GetNamespaceRepo returns one catalog repository. Requires namespace membership.
func (s *SourceRepoService) GetNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*model.SourceRepo, error) {
	ns, err := s.namespaceFor(ctx, info, slug)
	if err != nil {
		return nil, err
	}
	repo, err := s.repoInNamespace(ctx, ns.ID, repoID)
	if err != nil {
		return nil, err
	}
	s.annotateRepo(ctx, repo)
	return repo, nil
}

// CreateNamespaceRepo registers a repository. Requires namespace owner/admin.
func (s *SourceRepoService) CreateNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, input CreateSourceRepoInput) (*model.SourceRepo, error) {
	ns, err := s.namespaceFor(ctx, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return nil, err
	}

	normalized, provider, err := vcs.Normalize(input.URL)
	if err != nil {
		return nil, errRepoURLInvalid()
	}
	existing, err := s.repos.GetByNamespaceAndURL(ctx, ns.ID, normalized)
	if err == nil && existing != nil {
		return nil, errRepoURLInUse(normalized)
	}
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return nil, fmt.Errorf("checking repository URL: %w", err)
	}

	repo := &model.SourceRepo{
		ID:          uuid.New(),
		NamespaceID: ns.ID,
		Name:        vcs.DefaultName(normalized),
		URL:         normalized,
		Provider:    provider,
		SyncStatus:  model.SourceRepoSyncPending,
		CreatedBy:   info.UserID,
	}
	if provider != model.SourceRepoProviderGitHub {
		repo.SyncStatus = model.SourceRepoSyncUnsupported
	}
	if input.Name != nil && strings.TrimSpace(*input.Name) != "" {
		repo.Name = strings.TrimSpace(*input.Name)
	}
	if token := trimmedToken(input.Token); token != "" {
		if provider != model.SourceRepoProviderGitHub {
			return nil, errRepoTokenUnsupported()
		}
		enc, err := s.encryptor.Encrypt(token)
		if err != nil {
			return nil, fmt.Errorf("encrypting repository token: %w", err)
		}
		repo.TokenEnc = &enc
	}

	if err := s.repos.Create(ctx, repo); err != nil {
		if errors.Is(err, model.ErrAlreadyExists) {
			return nil, errRepoURLInUse(normalized)
		}
		return nil, fmt.Errorf("creating source repository: %w", err)
	}

	log.Ctx(ctx).Info().
		Str("repository_id", repo.ID.String()).
		Str("namespace_id", ns.ID.String()).
		Str("provider", provider).
		Msg("source repository registered")

	if s.loomSetups != nil {
		if err := s.loomSetups.Request(ctx, repo.ID, false); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("repository_id", repo.ID.String()).Msg("requesting a loom set-up for a new repository")
		}
	}
	s.publishSync(ctx, repo)
	s.annotateRepo(ctx, repo)
	return repo, nil
}

// UpdateNamespaceRepo renames a repository, changes its token or, for a system
// administrator, switches code intelligence and the code graph. A token
// change resets the sync status and queues a sync. Requires namespace owner/admin.
func (s *SourceRepoService) UpdateNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID, input UpdateSourceRepoInput) (*model.SourceRepo, error) {
	ns, err := s.namespaceFor(ctx, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return nil, err
	}
	repo, err := s.repoInNamespace(ctx, ns.ID, repoID)
	if err != nil {
		return nil, err
	}
	if input.CodeIntelligence != nil {
		if info.GlobalRole != model.RoleAdmin {
			return nil, model.NewKeyedError(model.ErrForbidden, "code_intelligence_admin_only",
				"only a system administrator can change code intelligence", nil)
		}
		repo.CodeIntelligence = *input.CodeIntelligence
	}
	if input.CodeGraph != nil {
		if info.GlobalRole != model.RoleAdmin {
			return nil, model.NewKeyedError(model.ErrForbidden, "code_graph_admin_only",
				"Only a system administrator can change the code graph.", nil)
		}
		repo.CodeGraph = *input.CodeGraph
	}

	if input.Name != nil {
		repo.Name = strings.TrimSpace(*input.Name)
		if repo.Name == "" {
			repo.Name = vcs.DefaultName(repo.URL)
		}
	}

	if input.LoomWorkspaceSet {
		repo.LoomWorkspace = nil
		if input.LoomWorkspace != nil {
			if ws := strings.TrimSpace(*input.LoomWorkspace); ws != "" {
				repo.LoomWorkspace = &ws
			}
		}
	}

	tokenChanged := false
	if input.Token != nil {
		token := strings.TrimSpace(*input.Token)
		switch {
		case token == "":
			tokenChanged = repo.TokenEnc != nil
			repo.TokenEnc = nil
		case repo.Provider != model.SourceRepoProviderGitHub:
			return nil, errRepoTokenUnsupported()
		default:
			enc, err := s.encryptor.Encrypt(token)
			if err != nil {
				return nil, fmt.Errorf("encrypting repository token: %w", err)
			}
			repo.TokenEnc = &enc
			tokenChanged = true
		}
	}
	if tokenChanged && repo.Provider == model.SourceRepoProviderGitHub {
		repo.SyncStatus = model.SourceRepoSyncPending
		repo.SyncError = nil
	}

	if err := s.repos.Update(ctx, repo); err != nil {
		return nil, fmt.Errorf("updating source repository: %w", err)
	}
	if input.LoomWorkspaceSet && s.loomSetups != nil {
		// A workspace set or unmapped by hand ends any set-up for the repository.
		if err := s.loomSetups.Clear(ctx, repo.ID); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("repository_id", repo.ID.String()).Msg("dropping a repository's loom set-up")
		}
	}
	if tokenChanged {
		s.publishSync(ctx, repo)
	}
	s.annotateRepo(ctx, repo)
	return repo, nil
}

// DeleteNamespaceRepo soft-deletes a repository, hiding its links
// everywhere, and deletes its labels with it (no events: the labels are gone).
// Requires namespace owner/admin.
func (s *SourceRepoService) DeleteNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) error {
	ns, err := s.namespaceFor(ctx, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return err
	}
	if _, err := s.repoInNamespace(ctx, ns.ID, repoID); err != nil {
		return err
	}
	if s.labelOps == nil {
		return errRepoLabelOpsNotConfigured
	}
	refs, err := s.labelOps.DeleteRepo(ctx, repoID)
	if err != nil {
		return fmt.Errorf("deleting source repository: %w", err)
	}
	// The repository's labels are gone from these items, with no events:
	// the labels themselves no longer exist.
	for _, ref := range refs {
		projectID := ref.ProjectID
		publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeWorkItem, ref.ID, &projectID)
	}
	log.Ctx(ctx).Info().Str("repository_id", repoID.String()).Msg("source repository deleted")
	return nil
}

// SyncNamespaceRepo marks a repository pending and queues a metadata sync,
// so clients polling while a repository is pending see the refresh land, and
// queues a mirror sync when the repository is linked to a project. A generic
// repository has no metadata, so only its mirror is synced. Requires
// namespace owner/admin.
func (s *SourceRepoService) SyncNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) error {
	ns, err := s.namespaceFor(ctx, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return err
	}
	repo, err := s.repoInNamespace(ctx, ns.ID, repoID)
	if err != nil {
		return err
	}
	if repo.Provider != model.SourceRepoProviderGitHub {
		// No metadata to fetch, but a linked repository still has a mirror.
		if s.mirrors != nil {
			requested, err := s.mirrors.RequestSync(ctx, repo.ID)
			if err != nil {
				return fmt.Errorf("requesting mirror sync: %w", err)
			}
			if requested {
				return nil
			}
		}
		return model.NewKeyedError(model.ErrValidation, "repo_sync_unsupported",
			"metadata can only be fetched for GitHub repositories", nil)
	}
	if s.mirrors != nil {
		if _, err := s.mirrors.RequestSync(ctx, repo.ID); err != nil {
			return fmt.Errorf("requesting mirror sync: %w", err)
		}
	}
	repo.SyncStatus = model.SourceRepoSyncPending
	repo.SyncError = nil
	if err := s.repos.Update(ctx, repo); err != nil {
		return fmt.Errorf("marking source repository pending: %w", err)
	}
	s.publishSync(ctx, repo)
	return nil
}

// --- Project assignment ---

// ListProjectRepos returns the repositories assigned to a project. Requires
// project membership.
func (s *SourceRepoService) ListProjectRepos(ctx context.Context, info *model.AuthInfo, projectKey string) ([]model.SourceRepo, error) {
	project, err := s.projectFor(ctx, info, projectKey)
	if err != nil {
		return nil, err
	}
	repos, err := s.assignments.ListByProject(ctx, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing project repositories: %w", err)
	}
	s.annotateAuth(ctx, project.NamespaceID, repos)
	return repos, nil
}

// ListAvailableProjectRepos returns the project namespace's catalog minus the
// repositories already assigned. Requires project owner/admin, so project
// admins can choose repositories without being namespace members.
func (s *SourceRepoService) ListAvailableProjectRepos(ctx context.Context, info *model.AuthInfo, projectKey string) ([]model.SourceRepo, error) {
	project, err := s.projectFor(ctx, info, projectKey, model.ProjectRoleOwner, model.ProjectRoleAdmin)
	if err != nil {
		return nil, err
	}
	if project.NamespaceID == nil {
		return []model.SourceRepo{}, nil
	}
	all, err := s.repos.ListByNamespace(ctx, *project.NamespaceID, false)
	if err != nil {
		return nil, fmt.Errorf("listing namespace repositories: %w", err)
	}
	assigned, err := s.assignments.ListByProject(ctx, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing project repositories: %w", err)
	}
	taken := make(map[uuid.UUID]bool, len(assigned))
	for _, r := range assigned {
		taken[r.ID] = true
	}
	available := make([]model.SourceRepo, 0, len(all))
	for _, r := range all {
		if !taken[r.ID] {
			available = append(available, r)
		}
	}
	s.annotateAuth(ctx, project.NamespaceID, available)
	return available, nil
}

// AssignProjectRepo makes a catalog repository available to a project. It
// reports false when it already was. Requires project owner/admin.
func (s *SourceRepoService) AssignProjectRepo(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID) (*model.SourceRepo, bool, error) {
	project, err := s.projectFor(ctx, info, projectKey, model.ProjectRoleOwner, model.ProjectRoleAdmin)
	if err != nil {
		return nil, false, err
	}
	repo, err := s.repos.GetByID(ctx, repoID)
	if err != nil {
		return nil, false, fmt.Errorf("loading source repository: %w", err)
	}
	if project.NamespaceID == nil || *project.NamespaceID != repo.NamespaceID {
		return nil, false, errRepoNotInNamespace()
	}
	if s.labelOps == nil {
		return nil, false, errRepoLabelOpsNotConfigured
	}
	created, clashNames, err := s.labelOps.AssignRepo(ctx, project.ID, repo.ID)
	if errors.Is(err, model.ErrNotFound) {
		// The check above, made again under the rule lock: a move or delete
		// committed in between.
		return nil, false, errRepoNotInNamespace()
	}
	if err != nil {
		return nil, false, fmt.Errorf("assigning source repository: %w", err)
	}
	if len(clashNames) > 0 {
		return nil, false, errRepoLabelClash(clashNames)
	}
	s.annotateRepo(ctx, repo)
	return repo, created, nil
}

// UnassignProjectRepo stops a repository being linkable from a project and
// takes its labels off the project's items, with an unlabeled event each.
// Existing links stay. Requires project owner/admin.
func (s *SourceRepoService) UnassignProjectRepo(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID) error {
	project, err := s.projectFor(ctx, info, projectKey, model.ProjectRoleOwner, model.ProjectRoleAdmin)
	if err != nil {
		return err
	}
	if s.labelOps == nil || s.labelRec == nil {
		return errRepoLabelOpsNotConfigured
	}
	stripped, err := s.labelOps.UnassignRepo(ctx, project.ID, repoID)
	if err != nil {
		return fmt.Errorf("unassigning source repository: %w", err)
	}
	s.labelRec.RecordLabelsStripped(ctx, info, stripped)
	return nil
}

// SetProjectHomeRepo sets the project's home repository, the one an agent
// session runs in when its item links no repository or several, or clears it
// when repoID is nil. A repository the project does not use is refused with
// project_home_repo_not_assigned. It returns the project as stored. Requires
// project owner/admin.
func (s *SourceRepoService) SetProjectHomeRepo(ctx context.Context, info *model.AuthInfo, projectKey string, repoID *uuid.UUID) (*model.Project, error) {
	project, err := s.projectFor(ctx, info, projectKey, model.ProjectRoleOwner, model.ProjectRoleAdmin)
	if err != nil {
		return nil, err
	}
	if repoID != nil {
		// IsAssigned skips a soft-deleted repository, which the foreign key
		// behind SetHome would still accept.
		ok, err := s.assignments.IsAssigned(ctx, project.ID, *repoID)
		if err != nil {
			return nil, fmt.Errorf("checking repository assignment: %w", err)
		}
		if !ok {
			return nil, errProjectHomeRepoNotAssigned()
		}
	}
	if err := s.assignments.SetHome(ctx, project.ID, repoID); err != nil {
		if errors.Is(err, model.ErrUnprocessable) {
			// Unassigned between the check above and the write.
			return nil, errProjectHomeRepoNotAssigned()
		}
		return nil, fmt.Errorf("setting project home repository: %w", err)
	}
	updated, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, fmt.Errorf("reloading project: %w", err)
	}
	return updated, nil
}

// --- helpers ---

// namespaceFor resolves slug and checks the caller is a namespace member
// holding one of roles (any role when none are given). System admins pass.
func (s *SourceRepoService) namespaceFor(ctx context.Context, info *model.AuthInfo, slug string, roles ...string) (*model.Namespace, error) {
	return resolveNamespace(ctx, s.namespaces, s.nsMembers, info, slug, roles...)
}

// projectFor resolves projectKey and checks the caller is a project member
// holding one of roles (any role when none are given). System admins pass.
func (s *SourceRepoService) projectFor(ctx context.Context, info *model.AuthInfo, projectKey string, roles ...string) (*model.Project, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, fmt.Errorf("resolving project: %w", err)
	}
	if info.GlobalRole == model.RoleAdmin {
		return project, nil
	}
	member, err := s.members.GetByProjectAndUser(ctx, project.ID, info.UserID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("checking project membership: %w", err)
	}
	if !hasRole(member.Role, roles) {
		return nil, model.ErrForbidden
	}
	return project, nil
}

func hasRole(role string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, r := range allowed {
		if role == r {
			return true
		}
	}
	return false
}

// repoInNamespace loads a repository, reporting ErrNotFound when it belongs
// to another namespace so IDs from elsewhere reveal nothing.
func (s *SourceRepoService) repoInNamespace(ctx context.Context, namespaceID, repoID uuid.UUID) (*model.SourceRepo, error) {
	repo, err := s.repos.GetByID(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("loading source repository: %w", err)
	}
	if repo.NamespaceID != namespaceID {
		return nil, model.ErrNotFound
	}
	return repo, nil
}

func trimmedToken(token *string) string {
	if token == nil {
		return ""
	}
	return strings.TrimSpace(*token)
}

// publishSync queues a metadata fetch. The payload holds only the ID.
func (s *SourceRepoService) publishSync(ctx context.Context, repo *model.SourceRepo) {
	if s.publisher == nil || repo.Provider != model.SourceRepoProviderGitHub {
		return
	}
	if err := s.publisher.Publish(model.EventRepositorySync, model.RepositorySyncEvent{RepositoryID: repo.ID}); err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("repository_id", repo.ID.String()).Msg("failed to publish repository sync")
	}
}

// authLogins returns the owners covered by a namespace's App installations.
// A lookup failure is logged and treated as none, so listings still work.
func (s *SourceRepoService) authLogins(ctx context.Context, namespaceID *uuid.UUID) map[string]bool {
	if s.authSources == nil || namespaceID == nil {
		return nil
	}
	logins, err := s.authSources.AuthSources(ctx, *namespaceID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("resolving github app auth sources")
		return nil
	}
	return logins
}

// authLoginsFor is authLogins for several namespaces in one query. A lookup
// failure is logged and treated as none.
func (s *SourceRepoService) authLoginsFor(ctx context.Context, namespaceIDs []uuid.UUID) map[uuid.UUID]map[string]bool {
	if s.authSources == nil || len(namespaceIDs) == 0 {
		return nil
	}
	logins, err := s.authSources.AuthSourcesFor(ctx, namespaceIDs)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("resolving github app auth sources")
		return nil
	}
	return logins
}

// annotateAuth sets AuthSource, CloneURL and Mirror on repos, which all belong to
// namespaceID.
func (s *SourceRepoService) annotateAuth(ctx context.Context, namespaceID *uuid.UUID, repos []model.SourceRepo) {
	logins := s.authLogins(ctx, namespaceID)
	for i := range repos {
		repos[i].AuthSource = authSourceFor(&repos[i], logins)
	}
	s.annotateMirrors(ctx, repos)
}

// annotateRepo sets AuthSource, CloneURL and Mirror on one repository.
func (s *SourceRepoService) annotateRepo(ctx context.Context, repo *model.SourceRepo) {
	repo.AuthSource = authSourceFor(repo, s.authLogins(ctx, &repo.NamespaceID))
	one := []model.SourceRepo{*repo}
	s.annotateMirrors(ctx, one)
	repo.Mirror = one[0].Mirror
	repo.CloneURL = one[0].CloneURL
}

// annotateMirrors sets CloneURL and Mirror on repos. The clone URL does not
// depend on the mirror's status. A mirror lookup failure is logged and leaves
// Mirror nil, so listings still work.
func (s *SourceRepoService) annotateMirrors(ctx context.Context, repos []model.SourceRepo) {
	if s.cloneBase != "" {
		for i := range repos {
			u := cloneURL(s.cloneBase, &repos[i])
			repos[i].CloneURL = &u
		}
	}
	if s.mirrors == nil || len(repos) == 0 {
		return
	}
	ids := make([]uuid.UUID, len(repos))
	for i := range repos {
		ids[i] = repos[i].ID
	}
	statuses, err := s.mirrors.Statuses(ctx, ids)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("reading repository mirror statuses")
		return
	}
	for i := range repos {
		if m, ok := statuses[repos[i].ID]; ok {
			repos[i].Mirror = &m
		}
	}
}

// authSourceFor applies the precedence: the repository's own token, then a
// granted installation covering its owner, then none.
func authSourceFor(r *model.SourceRepo, logins map[string]bool) string {
	if r.HasToken() {
		return model.SourceRepoAuthToken
	}
	if r.Provider == model.SourceRepoProviderGitHub {
		if owner, ok := vcs.GitHubOwner(r.URL); ok && logins[strings.ToLower(owner)] {
			return model.SourceRepoAuthApp
		}
	}
	return model.SourceRepoAuthNone
}
