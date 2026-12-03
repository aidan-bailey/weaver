package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	ghapp "github.com/aidan-bailey/weaver/internal/vcs/github/app"
)

// GitHubInstallationRepository defines persistence for GitHub App
// installations and their namespace grants.
type GitHubInstallationRepository interface {
	Upsert(ctx context.Context, inst *model.GitHubInstallation) error
	MarkRemovedExcept(ctx context.Context, keep []int64, at time.Time) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.GitHubInstallation, error)
	List(ctx context.Context) ([]model.GitHubInstallation, error)
	Grant(ctx context.Context, namespaceID, installationID, grantedBy uuid.UUID) (bool, error)
	Revoke(ctx context.Context, namespaceID, installationID uuid.UUID) (bool, error)
	ListGrants(ctx context.Context) ([]model.GitHubInstallationGrant, error)
	ListActiveForNamespace(ctx context.Context, namespaceID uuid.UUID) ([]model.GitHubInstallation, error)
	// ListActiveLoginsForNamespaces returns each namespace's active granted
	// account logins in one query.
	ListActiveLoginsForNamespaces(ctx context.Context, namespaceIDs []uuid.UUID) (map[uuid.UUID][]string, error)
}

// GitHubAppSourceRepos is the source repository persistence GitHubAppService reads.
type GitHubAppSourceRepos interface {
	ListByNamespace(ctx context.Context, namespaceID uuid.UUID, includeArchived bool) ([]model.SourceRepo, error)
	ListGitHubWithoutTokenByOwner(ctx context.Context, namespaceID uuid.UUID, owner string) ([]model.SourceRepo, error)
}

// GitHubAppClient calls GitHub as the App (*app.Client in vcs/github/app).
type GitHubAppClient interface {
	ListInstallations(ctx context.Context) ([]ghapp.Installation, bool, error)
	ListInstallationRepos(ctx context.Context, installationID int64) ([]ghapp.Repo, bool, error)
}

// GitHubAppDeps groups GitHubAppService's dependencies. Leave Client unset
// when the App is not configured: a nil *app.Client stored in the interface
// would not compare equal to nil.
type GitHubAppDeps struct {
	Installations GitHubInstallationRepository
	Repos         GitHubAppSourceRepos
	Namespaces    SourceRepoNamespaceLookup
	NSMembers     SourceRepoNamespaceMembers
	Client        GitHubAppClient
	Slug          string
}

// GitHubAppService reconciles the App's installations, manages which
// namespaces may use them, and lists an installation's repositories for the
// catalog picker. System admins manage installations; namespace owners/admins
// only see the installations granted to their namespace.
type GitHubAppService struct {
	installations GitHubInstallationRepository
	repos         GitHubAppSourceRepos
	namespaces    SourceRepoNamespaceLookup
	nsMembers     SourceRepoNamespaceMembers
	client        GitHubAppClient
	slug          string
	publisher     EventPublisher
	now           func() time.Time
}

// NewGitHubAppService creates a GitHubAppService.
func NewGitHubAppService(d GitHubAppDeps) *GitHubAppService {
	return &GitHubAppService{
		installations: d.Installations,
		repos:         d.Repos,
		namespaces:    d.Namespaces,
		nsMembers:     d.NSMembers,
		client:        d.Client,
		slug:          d.Slug,
		now:           time.Now,
	}
}

// SetPublisher configures the publisher for repository.sync events.
func (s *GitHubAppService) SetPublisher(p EventPublisher) {
	s.publisher = p
}

// Configured reports whether the instance has a GitHub App.
func (s *GitHubAppService) Configured() bool {
	return s.client != nil
}

func errGitHubAppNotConfigured() error {
	return model.NewKeyedError(model.ErrValidation, "github_app_not_configured",
		"the GitHub App is not configured on this instance", nil)
}

func errGitHubAppInstallationInactive() error {
	return model.NewKeyedError(model.ErrValidation, "github_app_installation_inactive",
		"only an active GitHub App installation can be granted", nil)
}

func requireSystemAdmin(info *model.AuthInfo) error {
	if info == nil || info.GlobalRole != model.RoleAdmin {
		return model.ErrForbidden
	}
	return nil
}

// Reconcile brings github_installations in line with GitHub's list of the
// App's installations. Installations GitHub no longer returns are marked
// removed, but only after a complete listing. Installations on accounts other
// than users and organizations (enterprises) are skipped.
func (s *GitHubAppService) Reconcile(ctx context.Context) error {
	if !s.Configured() {
		return errGitHubAppNotConfigured()
	}
	list, complete, err := s.client.ListInstallations(ctx)
	if err != nil {
		return fmt.Errorf("listing github app installations: %w", err)
	}
	now := s.now().UTC()
	keep := make([]int64, 0, len(list))
	for _, in := range list {
		if in.AccountType != "User" && in.AccountType != "Organization" {
			log.Ctx(ctx).Warn().Int64("installation_id", in.ID).Str("account_type", in.AccountType).
				Msg("skipping github app installation on an unsupported account type")
			continue
		}
		inst := &model.GitHubInstallation{
			ID:                  uuid.New(),
			InstallationID:      in.ID,
			AccountLogin:        in.AccountLogin,
			AccountType:         in.AccountType,
			RepositorySelection: "selected",
			Status:              model.GitHubInstallationActive,
			LastReconciledAt:    now,
		}
		if in.RepositorySelection == "all" {
			inst.RepositorySelection = "all"
		}
		if in.Suspended {
			inst.Status = model.GitHubInstallationSuspended
		}
		if err := s.installations.Upsert(ctx, inst); err != nil {
			return fmt.Errorf("storing github app installation: %w", err)
		}
		keep = append(keep, in.ID)
	}
	if complete {
		if err := s.installations.MarkRemovedExcept(ctx, keep, now); err != nil {
			return fmt.Errorf("marking removed github app installations: %w", err)
		}
	}
	return nil
}

// AdminView returns the App's configuration and every installation with its
// grants. Requires a system admin.
func (s *GitHubAppService) AdminView(ctx context.Context, info *model.AuthInfo) (*model.GitHubAppView, error) {
	if err := requireSystemAdmin(info); err != nil {
		return nil, err
	}
	return s.view(ctx)
}

// AdminReconcile reconciles installations and returns the updated view.
// Requires a system admin.
func (s *GitHubAppService) AdminReconcile(ctx context.Context, info *model.AuthInfo) (*model.GitHubAppView, error) {
	if err := requireSystemAdmin(info); err != nil {
		return nil, err
	}
	if err := s.Reconcile(ctx); err != nil {
		return nil, err
	}
	return s.view(ctx)
}

func (s *GitHubAppService) view(ctx context.Context) (*model.GitHubAppView, error) {
	v := &model.GitHubAppView{Configured: s.Configured(), Installations: []model.GitHubInstallationView{}}
	if v.Configured {
		v.InstallURL = "https://github.com/apps/" + url.PathEscape(s.slug) + "/installations/new"
	}
	insts, err := s.installations.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing github app installations: %w", err)
	}
	grants, err := s.installations.ListGrants(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing github app grants: %w", err)
	}
	byInstallation := map[uuid.UUID][]model.GitHubInstallationGrant{}
	for _, g := range grants {
		byInstallation[g.InstallationID] = append(byInstallation[g.InstallationID], g)
	}
	for _, in := range insts {
		namespaces := byInstallation[in.ID]
		if namespaces == nil {
			namespaces = []model.GitHubInstallationGrant{}
		}
		v.Installations = append(v.Installations, model.GitHubInstallationView{GitHubInstallation: in, Namespaces: namespaces})
	}
	return v, nil
}

// Grant lets a namespace use an active installation, and queues a sync of
// the namespace's token-less repositories with the installation's owner.
// Idempotent. Requires a system admin.
func (s *GitHubAppService) Grant(ctx context.Context, info *model.AuthInfo, installationID uuid.UUID, slug string) error {
	if err := requireSystemAdmin(info); err != nil {
		return err
	}
	inst, ns, err := s.installationAndNamespace(ctx, installationID, slug)
	if err != nil {
		return err
	}
	if inst.Status != model.GitHubInstallationActive {
		return errGitHubAppInstallationInactive()
	}
	created, err := s.installations.Grant(ctx, ns.ID, inst.ID, info.UserID)
	if err != nil {
		return fmt.Errorf("granting github app installation: %w", err)
	}
	if created {
		log.Ctx(ctx).Info().Str("installation", inst.AccountLogin).Str("namespace", ns.Slug).Msg("github app installation granted")
		s.publishOwnerSyncs(ctx, ns.ID, inst.AccountLogin)
	}
	return nil
}

// Revoke stops a namespace using an installation, and queues a sync of the
// repositories it covered. Idempotent. Requires a system admin.
func (s *GitHubAppService) Revoke(ctx context.Context, info *model.AuthInfo, installationID uuid.UUID, slug string) error {
	if err := requireSystemAdmin(info); err != nil {
		return err
	}
	inst, ns, err := s.installationAndNamespace(ctx, installationID, slug)
	if err != nil {
		return err
	}
	removed, err := s.installations.Revoke(ctx, ns.ID, inst.ID)
	if err != nil {
		return fmt.Errorf("revoking github app installation: %w", err)
	}
	if removed {
		log.Ctx(ctx).Info().Str("installation", inst.AccountLogin).Str("namespace", ns.Slug).Msg("github app installation revoked")
		s.publishOwnerSyncs(ctx, ns.ID, inst.AccountLogin)
	}
	return nil
}

func (s *GitHubAppService) installationAndNamespace(ctx context.Context, installationID uuid.UUID, slug string) (*model.GitHubInstallation, *model.Namespace, error) {
	inst, err := s.installations.GetByID(ctx, installationID)
	if err != nil {
		return nil, nil, fmt.Errorf("loading github app installation: %w", err)
	}
	ns, err := s.namespaces.GetBySlug(ctx, slug)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving namespace: %w", err)
	}
	return inst, ns, nil
}

// publishOwnerSyncs queues repository.sync for the namespace's token-less
// GitHub repositories owned by owner, whose auth just changed.
func (s *GitHubAppService) publishOwnerSyncs(ctx context.Context, namespaceID uuid.UUID, owner string) {
	if s.publisher == nil {
		return
	}
	repos, err := s.repos.ListGitHubWithoutTokenByOwner(ctx, namespaceID, owner)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("listing repositories to re-sync after a github app grant change")
		return
	}
	for _, r := range repos {
		if err := s.publisher.Publish(model.EventRepositorySync, model.RepositorySyncEvent{RepositoryID: r.ID}); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("repository_id", r.ID.String()).Msg("failed to publish repository sync")
		}
	}
}

func errGitHubAppInstallationUnavailable() error {
	return model.NewKeyedError(model.ErrValidation, "github_app_installation_unavailable",
		"GitHub no longer lets Weaver use this installation", nil)
}

func errGitHubRateLimited() error {
	return model.NewKeyedError(model.ErrValidation, "repo_rate_limited", "GitHub's rate limit was reached", nil)
}

// AuthSources returns the lower-cased account logins of the active
// installations granted to a namespace. It is empty when the App is not configured.
func (s *GitHubAppService) AuthSources(ctx context.Context, namespaceID uuid.UUID) (map[string]bool, error) {
	if !s.Configured() {
		return map[string]bool{}, nil
	}
	insts, err := s.installations.ListActiveForNamespace(ctx, namespaceID)
	if err != nil {
		return nil, fmt.Errorf("listing namespace github installations: %w", err)
	}
	logins := make(map[string]bool, len(insts))
	for _, in := range insts {
		logins[strings.ToLower(in.AccountLogin)] = true
	}
	return logins, nil
}

// AuthSourcesFor is AuthSources for several namespaces in one query. Every
// requested namespace has an entry, empty when it has no installation.
func (s *GitHubAppService) AuthSourcesFor(ctx context.Context, namespaceIDs []uuid.UUID) (map[uuid.UUID]map[string]bool, error) {
	out := make(map[uuid.UUID]map[string]bool, len(namespaceIDs))
	for _, id := range namespaceIDs {
		out[id] = map[string]bool{}
	}
	if !s.Configured() || len(namespaceIDs) == 0 {
		return out, nil
	}
	byNS, err := s.installations.ListActiveLoginsForNamespaces(ctx, namespaceIDs)
	if err != nil {
		return nil, fmt.Errorf("listing namespaces' github installations: %w", err)
	}
	for id, logins := range byNS {
		set, ok := out[id]
		if !ok {
			continue
		}
		for _, l := range logins {
			set[strings.ToLower(l)] = true
		}
	}
	return out, nil
}

// ListNamespaceInstallations returns the active installations granted to a
// namespace (none when the App is not configured). Database only. Requires
// namespace owner/admin.
func (s *GitHubAppService) ListNamespaceInstallations(ctx context.Context, info *model.AuthInfo, slug string) ([]model.GitHubInstallation, error) {
	ns, err := resolveNamespace(ctx, s.namespaces, s.nsMembers, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return nil, err
	}
	if !s.Configured() {
		return []model.GitHubInstallation{}, nil
	}
	insts, err := s.installations.ListActiveForNamespace(ctx, ns.ID)
	if err != nil {
		return nil, fmt.Errorf("listing namespace github installations: %w", err)
	}
	if insts == nil {
		insts = []model.GitHubInstallation{}
	}
	return insts, nil
}

// ListInstallationRepos lists the repositories an installation granted to
// the namespace can see, marking those already in its catalog. Requires
// namespace owner/admin.
func (s *GitHubAppService) ListInstallationRepos(ctx context.Context, info *model.AuthInfo, slug string, installationID uuid.UUID) (*model.GitHubAppRepoList, error) {
	ns, err := resolveNamespace(ctx, s.namespaces, s.nsMembers, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return nil, err
	}
	if !s.Configured() {
		return nil, errGitHubAppNotConfigured()
	}
	granted, err := s.installations.ListActiveForNamespace(ctx, ns.ID)
	if err != nil {
		return nil, fmt.Errorf("listing namespace github installations: %w", err)
	}
	var inst *model.GitHubInstallation
	for i := range granted {
		if granted[i].ID == installationID {
			inst = &granted[i]
		}
	}
	if inst == nil {
		return nil, model.ErrNotFound
	}

	repos, truncated, err := s.client.ListInstallationRepos(ctx, inst.InstallationID)
	if err != nil {
		switch {
		case errors.Is(err, vcs.ErrInstallationGone), errors.Is(err, vcs.ErrInstallationSuspended), errors.Is(err, vcs.ErrAppAuth):
			return nil, errGitHubAppInstallationUnavailable()
		case errors.Is(err, vcs.ErrRateLimited):
			return nil, errGitHubRateLimited()
		default:
			return nil, fmt.Errorf("listing installation repositories: %w", err)
		}
	}

	existing, err := s.repos.ListByNamespace(ctx, ns.ID, true)
	if err != nil {
		return nil, fmt.Errorf("listing source repositories: %w", err)
	}
	registered := make(map[string]bool, len(existing))
	for _, r := range existing {
		registered[strings.ToLower(r.URL)] = true
	}

	out := &model.GitHubAppRepoList{Repositories: make([]model.GitHubAppRepo, 0, len(repos)), Truncated: truncated}
	for _, r := range repos {
		repoURL := r.HTMLURL
		if normalized, _, err := vcs.Normalize(r.HTMLURL); err == nil {
			repoURL = normalized
		}
		out.Repositories = append(out.Repositories, model.GitHubAppRepo{
			FullName:    r.FullName,
			URL:         repoURL,
			Description: r.Description,
			Private:     r.Private,
			Archived:    r.Archived,
			Registered:  registered[strings.ToLower(repoURL)],
		})
	}
	return out, nil
}
