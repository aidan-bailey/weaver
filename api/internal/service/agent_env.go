package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// AgentEnvStore is the storage the agent environment service needs.
// *repository.AgentEnvRepository satisfies it.
type AgentEnvStore interface {
	// ListByOwner returns one owner's variables by name.
	ListByOwner(ctx context.Context, scope string, ownerID uuid.UUID) ([]model.AgentEnvVar, error)
	// Create inserts v; model.ErrConflict when the owner holds the name.
	Create(ctx context.Context, v *model.AgentEnvVar) error
	// Update rewrites the variable named name; model.ErrNotFound or model.ErrConflict.
	Update(ctx context.Context, scope string, ownerID uuid.UUID, name string, v *model.AgentEnvVar) error
	// Delete removes the variable named name, or returns model.ErrNotFound.
	Delete(ctx context.Context, scope string, ownerID uuid.UUID, name string) error
	// ListInReach returns the variables of a namespace, a project and a repository.
	ListInReach(ctx context.Context, namespaceID *uuid.UUID, projectID uuid.UUID, repositoryID *uuid.UUID) ([]model.AgentEnvVar, error)
	// Candidates returns what a launch picker offers for a repository.
	Candidates(ctx context.Context, repositoryID, namespaceID uuid.UUID) ([]model.AgentEnvVar, error)
	// DefaultNames returns a repository's preselected names.
	DefaultNames(ctx context.Context, repositoryID uuid.UUID) ([]string, error)
	// ReplaceDefaultNames sets a repository's default names.
	ReplaceDefaultNames(ctx context.Context, repositoryID uuid.UUID, names []string) error
	// SessionByAPIKey returns the active loom session holding the API key.
	SessionByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.AgentEnvSession, error)
}

// AgentEnvCipher encrypts and decrypts variable values (*crypto.Encryptor).
type AgentEnvCipher interface {
	Encrypt(plaintext string) (string, error)
	Decrypt(encoded string) (string, error)
}

// AgentEnvDeps are the dependencies of AgentEnvService.
type AgentEnvDeps struct {
	Store            AgentEnvStore
	Cipher           AgentEnvCipher
	Namespaces       LabelNamespaces
	NamespaceMembers LabelNamespaceMembers
	Projects         LabelProjects
	ProjectMembers   LabelProjectMembers
	Repos            LabelRepos
	AgentUserEmail   string // the loom agent's email; empty when loom is off
}

// AgentEnvService manages the environment variables of namespaces, projects
// and repositories: who may touch them, validation and encryption. A secret's
// value is never part of a view.
type AgentEnvService struct {
	store            AgentEnvStore
	cipher           AgentEnvCipher
	namespaces       LabelNamespaces
	namespaceMembers LabelNamespaceMembers
	projects         LabelProjects
	projectMembers   LabelProjectMembers
	repos            LabelRepos
	agentUserEmail   string
}

// NewAgentEnvService creates an AgentEnvService.
func NewAgentEnvService(d AgentEnvDeps) *AgentEnvService {
	return &AgentEnvService{
		store: d.Store, cipher: d.Cipher,
		namespaces: d.Namespaces, namespaceMembers: d.NamespaceMembers,
		projects: d.Projects, projectMembers: d.ProjectMembers,
		repos: d.Repos, agentUserEmail: d.AgentUserEmail,
	}
}

// AgentEnvScopeRef names the owner of a collection route. Namespace is the
// slug (scopes namespace and repository), ProjectKey a project key (scope
// project, whose namespace comes from ctx), RepositoryID a repository.
type AgentEnvScopeRef struct {
	Scope, Namespace, ProjectKey string
	RepositoryID                 uuid.UUID
}

// AgentEnvInput is a new variable.
type AgentEnvInput struct {
	Name, Value string
	Secret      bool
}

// AgentEnvPatch is an edit: a nil field keeps its current value.
type AgentEnvPatch struct {
	Name, Value *string
	Secret      *bool
}

// AgentEnvView is a variable as people see it: Value is nil for a secret.
type AgentEnvView struct {
	Name      string
	Secret    bool
	Value     *string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// agentEnvOwner is a resolved owner. NamespaceID is the owner's namespace: its
// own, its project's or its repository's.
type agentEnvOwner struct {
	Scope       string
	ID          uuid.UUID
	NamespaceID *uuid.UUID
}

// --- validation ---

func agentEnvNameInvalid() error {
	return model.NewKeyedError(model.ErrValidation, "agent_env_name_invalid",
		"a variable name uses letters, digits and _, doesn't start with a digit, and is at most 128 bytes", nil)
}

// checkAgentEnvValue refuses a value that is too long or holds a control
// character (a line break would split the .env line it is written to).
func checkAgentEnvValue(v string) error {
	if len(v) > model.MaxAgentEnvValueBytes {
		return model.NewKeyedError(model.ErrValidation, "agent_env_value_too_long",
			fmt.Sprintf("a value is at most %d bytes", model.MaxAgentEnvValueBytes),
			map[string]string{"max": strconv.Itoa(model.MaxAgentEnvValueBytes)})
	}
	if strings.ContainsFunc(v, unicode.IsControl) {
		return model.NewKeyedError(model.ErrValidation, "agent_env_value_invalid",
			"a value can't contain a line break or another control character", nil)
	}
	return nil
}

func agentEnvNameTaken(name string) error {
	return model.NewKeyedError(model.ErrConflict, "agent_env_name_taken",
		name+" is already a variable here", map[string]string{"name": name})
}

// errAgentEnvAgentRefused refuses the agent bot a route that reads, changes or
// chooses agent environment variables.
func errAgentEnvAgentRefused() error {
	return model.NewKeyedError(model.ErrForbidden, "agent_env_agent_refused",
		"an agent can't read, change or choose agent environment variables", nil)
}

func agentEnvNotFound(name string) error {
	return model.NewKeyedError(model.ErrNotFound, "agent_env_not_found",
		"there is no variable "+name+" here", map[string]string{"name": name})
}

// --- permissions ---

// manage refuses agent users, Loom Agent and system keys, resolves the owner of ref and
// requires its namespace owner or admin (namespace and repository scopes) or
// project owner or admin (project scope). An instance admin passes. A
// non-member gets model.ErrNotFound, a member of the wrong role
// model.ErrForbidden. A repository's namespace role is checked before the
// repository is loaded, so a stranger learns nothing of which repositories exist.
func (s *AgentEnvService) manage(ctx context.Context, info *model.AuthInfo, ref AgentEnvScopeRef) (agentEnvOwner, error) {
	if err := agentCallerNotAllowed(info); err != nil {
		return agentEnvOwner{}, err
	}
	if s.agentUserEmail != "" && strings.EqualFold(info.Email, s.agentUserEmail) {
		return agentEnvOwner{}, errAgentEnvAgentRefused()
	}
	if info.IsSystemKey() {
		return agentEnvOwner{}, model.ErrForbidden
	}
	isAdmin := info.GlobalRole == model.RoleAdmin
	switch ref.Scope {
	case model.AgentEnvScopeNamespace, model.AgentEnvScopeRepository:
		ns, err := s.namespaces.GetBySlug(ctx, ref.Namespace)
		if err != nil {
			return agentEnvOwner{}, fmt.Errorf("resolving namespace: %w", err)
		}
		if err := s.requireNamespaceManager(ctx, info, ns.ID, isAdmin); err != nil {
			return agentEnvOwner{}, err
		}
		if ref.Scope == model.AgentEnvScopeNamespace {
			return agentEnvOwner{Scope: ref.Scope, ID: ns.ID, NamespaceID: &ns.ID}, nil
		}
		repo, err := s.repos.GetByID(ctx, ref.RepositoryID)
		if err != nil {
			return agentEnvOwner{}, fmt.Errorf("resolving repository: %w", err)
		}
		if repo.NamespaceID != ns.ID {
			return agentEnvOwner{}, model.ErrNotFound
		}
		return agentEnvOwner{Scope: ref.Scope, ID: repo.ID, NamespaceID: &ns.ID}, nil
	case model.AgentEnvScopeProject:
		project, err := s.projects.GetByKey(ctx, ref.ProjectKey)
		if err != nil {
			return agentEnvOwner{}, fmt.Errorf("resolving project: %w", err)
		}
		if !isAdmin {
			m, err := s.projectMembers.GetByProjectAndUser(ctx, project.ID, info.UserID)
			switch {
			case errors.Is(err, model.ErrNotFound):
				return agentEnvOwner{}, model.ErrNotFound
			case err != nil:
				return agentEnvOwner{}, fmt.Errorf("checking project membership: %w", err)
			case !hasRole(m.Role, labelProjectManagers):
				return agentEnvOwner{}, model.ErrForbidden
			}
		}
		return agentEnvOwner{Scope: ref.Scope, ID: project.ID, NamespaceID: project.NamespaceID}, nil
	}
	return agentEnvOwner{}, fmt.Errorf("unknown agent env scope %q", ref.Scope) // a programming error: a 500
}

func (s *AgentEnvService) requireNamespaceManager(ctx context.Context, info *model.AuthInfo, nsID uuid.UUID, isAdmin bool) error {
	if isAdmin {
		return nil
	}
	m, err := s.namespaceMembers.GetByNamespaceAndUser(ctx, nsID, info.UserID)
	switch {
	case errors.Is(err, model.ErrNotFound):
		return model.ErrNotFound
	case err != nil:
		return fmt.Errorf("checking namespace membership: %w", err)
	case !hasRole(m.Role, labelNamespaceManagers):
		return model.ErrForbidden
	}
	return nil
}

// --- routes ---

func (s *AgentEnvService) ownerColumns(o agentEnvOwner, v *model.AgentEnvVar) {
	v.Scope = o.Scope
	switch o.Scope {
	case model.AgentEnvScopeNamespace:
		v.NamespaceID = &o.ID
	case model.AgentEnvScopeProject:
		v.ProjectID = &o.ID
	case model.AgentEnvScopeRepository:
		v.RepositoryID = &o.ID
	}
}

// view builds a variable's view, decrypting only a plain value.
func (s *AgentEnvService) view(v model.AgentEnvVar) (AgentEnvView, error) {
	out := AgentEnvView{Name: v.Name, Secret: v.Secret, CreatedAt: v.CreatedAt.UTC(), UpdatedAt: v.UpdatedAt.UTC()}
	if !v.Secret {
		plain, err := s.cipher.Decrypt(v.ValueEnc)
		if err != nil {
			return out, fmt.Errorf("decrypting variable %s: %w", v.Name, err)
		}
		out.Value = &plain
	}
	return out, nil
}

// List returns the owner's variables by name.
func (s *AgentEnvService) List(ctx context.Context, info *model.AuthInfo, ref AgentEnvScopeRef) ([]AgentEnvView, error) {
	o, err := s.manage(ctx, info, ref)
	if err != nil {
		return nil, err
	}
	vars, err := s.store.ListByOwner(ctx, o.Scope, o.ID)
	if err != nil {
		return nil, fmt.Errorf("listing agent env variables: %w", err)
	}
	out := make([]AgentEnvView, 0, len(vars))
	for _, v := range vars {
		view, err := s.view(v)
		if err != nil {
			return nil, err
		}
		out = append(out, view)
	}
	return out, nil
}

// Create adds a variable to the owner.
func (s *AgentEnvService) Create(ctx context.Context, info *model.AuthInfo, ref AgentEnvScopeRef, in AgentEnvInput) (*AgentEnvView, error) {
	o, err := s.manage(ctx, info, ref)
	if err != nil {
		return nil, err
	}
	if !model.ValidAgentEnvName(in.Name) {
		return nil, agentEnvNameInvalid()
	}
	if err := checkAgentEnvValue(in.Value); err != nil {
		return nil, err
	}
	existing, err := s.store.ListByOwner(ctx, o.Scope, o.ID)
	if err != nil {
		return nil, fmt.Errorf("counting agent env variables: %w", err)
	}
	if len(existing) >= model.MaxAgentEnvPerOwner {
		return nil, model.NewKeyedError(model.ErrValidation, "agent_env_owner_full",
			fmt.Sprintf("there are already %d variables here, the most allowed", model.MaxAgentEnvPerOwner),
			map[string]string{"max": strconv.Itoa(model.MaxAgentEnvPerOwner)})
	}
	enc, err := s.cipher.Encrypt(in.Value)
	if err != nil {
		return nil, fmt.Errorf("encrypting agent env value: %w", err)
	}
	v := &model.AgentEnvVar{Name: in.Name, Secret: in.Secret, ValueEnc: enc, CreatedBy: &info.UserID, UpdatedBy: &info.UserID}
	s.ownerColumns(o, v)
	if err := s.store.Create(ctx, v); err != nil {
		if errors.Is(err, model.ErrConflict) {
			return nil, agentEnvNameTaken(in.Name)
		}
		return nil, fmt.Errorf("creating agent env variable: %w", err)
	}
	log.Ctx(ctx).Info().Str("scope", o.Scope).Str("owner", o.ID.String()).Str("name", v.Name).Msg("agent env variable created")
	view, err := s.view(*v)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

// Update edits the variable named name. An absent value keeps the stored one;
// making a secret plain needs a new value, as its current one stays hidden.
func (s *AgentEnvService) Update(ctx context.Context, info *model.AuthInfo, ref AgentEnvScopeRef, name string, p AgentEnvPatch) (*AgentEnvView, error) {
	o, err := s.manage(ctx, info, ref)
	if err != nil {
		return nil, err
	}
	vars, err := s.store.ListByOwner(ctx, o.Scope, o.ID)
	if err != nil {
		return nil, fmt.Errorf("listing agent env variables: %w", err)
	}
	var cur *model.AgentEnvVar
	for i := range vars {
		if vars[i].Name == name {
			cur = &vars[i]
			break
		}
	}
	if cur == nil {
		return nil, agentEnvNotFound(name)
	}
	next := model.AgentEnvVar{Name: cur.Name, Secret: cur.Secret, ValueEnc: cur.ValueEnc, UpdatedBy: &info.UserID}
	if p.Name != nil {
		if !model.ValidAgentEnvName(*p.Name) {
			return nil, agentEnvNameInvalid()
		}
		next.Name = *p.Name
	}
	if p.Secret != nil {
		next.Secret = *p.Secret
	}
	if cur.Secret && !next.Secret && p.Value == nil {
		return nil, model.NewKeyedError(model.ErrValidation, "agent_env_reveal_needs_value",
			"to make a secret plain, enter a new value: its current value stays hidden", nil)
	}
	if p.Value != nil {
		if err := checkAgentEnvValue(*p.Value); err != nil {
			return nil, err
		}
		if next.ValueEnc, err = s.cipher.Encrypt(*p.Value); err != nil {
			return nil, fmt.Errorf("encrypting agent env value: %w", err)
		}
	}
	if err := s.store.Update(ctx, o.Scope, o.ID, name, &next); err != nil {
		switch {
		case errors.Is(err, model.ErrConflict):
			return nil, agentEnvNameTaken(next.Name)
		case errors.Is(err, model.ErrNotFound):
			return nil, agentEnvNotFound(name)
		}
		return nil, fmt.Errorf("updating agent env variable: %w", err)
	}
	next.CreatedAt = cur.CreatedAt
	log.Ctx(ctx).Info().Str("scope", o.Scope).Str("owner", o.ID.String()).Str("name", name).Str("new_name", next.Name).Msg("agent env variable updated")
	view, err := s.view(next)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

// Delete removes the variable named name.
func (s *AgentEnvService) Delete(ctx context.Context, info *model.AuthInfo, ref AgentEnvScopeRef, name string) error {
	o, err := s.manage(ctx, info, ref)
	if err != nil {
		return err
	}
	if err := s.store.Delete(ctx, o.Scope, o.ID, name); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return agentEnvNotFound(name)
		}
		return fmt.Errorf("deleting agent env variable: %w", err)
	}
	log.Ctx(ctx).Info().Str("scope", o.Scope).Str("owner", o.ID.String()).Str("name", name).Msg("agent env variable deleted")
	return nil
}

// --- a repository's default names ---

// AgentEnvCandidate is a variable a repository could give its agents by
// default: one of its namespace's, or one of an assigned project's. Scope is
// namespace or project, ProjectKey is set for the latter, and Overridden says
// the repository defines the same name itself, which wins.
type AgentEnvCandidate struct {
	Name       string
	Secret     bool
	Scope      string
	ProjectKey string
	Overridden bool
}

// AgentEnvDefaults is a repository's default names and the candidates they
// are picked from.
type AgentEnvDefaults struct {
	Names      []string
	Candidates []AgentEnvCandidate
}

// Defaults returns the names repoID gives its agents by default, with the
// candidates a manager can pick from. It needs the role manage needs.
func (s *AgentEnvService) Defaults(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*AgentEnvDefaults, error) {
	o, err := s.manage(ctx, info, AgentEnvScopeRef{Scope: model.AgentEnvScopeRepository, Namespace: slug, RepositoryID: repoID})
	if err != nil {
		return nil, err
	}
	return s.defaultsOf(ctx, o)
}

func (s *AgentEnvService) defaultsOf(ctx context.Context, o agentEnvOwner) (*AgentEnvDefaults, error) {
	candidates, err := s.store.Candidates(ctx, o.ID, *o.NamespaceID)
	if err != nil {
		return nil, fmt.Errorf("listing agent env candidates: %w", err)
	}
	names, err := s.store.DefaultNames(ctx, o.ID)
	if err != nil {
		return nil, fmt.Errorf("listing agent env default names: %w", err)
	}
	own, err := s.store.ListByOwner(ctx, model.AgentEnvScopeRepository, o.ID)
	if err != nil {
		return nil, fmt.Errorf("listing agent env variables: %w", err)
	}
	overriding := make(map[string]bool, len(own))
	for _, v := range own {
		overriding[v.Name] = true
	}
	out := &AgentEnvDefaults{Names: names, Candidates: make([]AgentEnvCandidate, 0, len(candidates))}
	if out.Names == nil {
		out.Names = []string{}
	}
	for _, v := range candidates {
		out.Candidates = append(out.Candidates, AgentEnvCandidate{
			Name: v.Name, Secret: v.Secret, Scope: v.Scope, ProjectKey: v.ProjectKey, Overridden: overriding[v.Name],
		})
	}
	return out, nil
}

// SetDefaults replaces repoID's default names with names, de-duplicated and
// sorted, and returns the new state. Every name must be a legal variable name
// and there are at most model.MaxAgentEnvNames of them.
func (s *AgentEnvService) SetDefaults(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID, names []string) (*AgentEnvDefaults, error) {
	o, err := s.manage(ctx, info, AgentEnvScopeRef{Scope: model.AgentEnvScopeRepository, Namespace: slug, RepositoryID: repoID})
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(names))
	unique := make([]string, 0, len(names))
	for _, n := range names {
		if !model.ValidAgentEnvName(n) {
			return nil, agentEnvNameInvalid()
		}
		if !seen[n] {
			seen[n] = true
			unique = append(unique, n)
		}
	}
	if len(unique) > model.MaxAgentEnvNames {
		return nil, model.NewKeyedError(model.ErrValidation, "agent_env_defaults_too_many",
			fmt.Sprintf("a repository can have at most %d default names", model.MaxAgentEnvNames),
			map[string]string{"max": strconv.Itoa(model.MaxAgentEnvNames)})
	}
	sort.Strings(unique)
	if err := s.store.ReplaceDefaultNames(ctx, o.ID, unique); err != nil {
		return nil, fmt.Errorf("replacing agent env default names: %w", err)
	}
	log.Ctx(ctx).Info().Str("repository", o.ID.String()).Int("names", len(unique)).Msg("agent env default names replaced")
	return s.defaultsOf(ctx, o)
}

// --- a session's own environment ---

// ErrAgentEnvUndecryptable marks a stored value that the cipher can't open
// (the encryption key changed, or the row is damaged).
var ErrAgentEnvUndecryptable = errors.New("agent env value undecryptable")

// AgentEnvValue is a picked variable with its plain value.
type AgentEnvValue struct {
	Name, Value string
}

// AgentSessionEnv is what a running session fetches: the values of the names
// it picked, by name, and the picked names no variable answers to any more.
type AgentSessionEnv struct {
	Variables []AgentEnvValue
	Missing   []string
}

// agentEnvRank orders the scopes of a name clash: the repository wins over
// the project, which wins over the namespace.
func agentEnvRank(scope string) int {
	switch scope {
	case model.AgentEnvScopeRepository:
		return 3
	case model.AgentEnvScopeProject:
		return 2
	}
	return 1
}

// effectiveAgentEnv keeps one variable per exact name, the one of the most
// specific scope, sorted by name. Names are case-sensitive.
func effectiveAgentEnv(vars []model.AgentEnvVar) []model.AgentEnvVar {
	best := make(map[string]model.AgentEnvVar, len(vars))
	for _, v := range vars {
		if cur, ok := best[v.Name]; !ok || agentEnvRank(v.Scope) > agentEnvRank(cur.Scope) {
			best[v.Name] = v
		}
	}
	out := make([]model.AgentEnvVar, 0, len(best))
	for _, v := range best {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func agentEnvSessionNotFound() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_env_session_not_found",
		"this key doesn't belong to a running agent session", nil)
}

func agentEnvOwnerID(v model.AgentEnvVar) uuid.UUID {
	switch {
	case v.Scope == model.AgentEnvScopeNamespace && v.NamespaceID != nil:
		return *v.NamespaceID
	case v.Scope == model.AgentEnvScopeProject && v.ProjectID != nil:
		return *v.ProjectID
	case v.Scope == model.AgentEnvScopeRepository && v.RepositoryID != nil:
		return *v.RepositoryID
	}
	return uuid.Nil
}

// SessionEnv returns the values of the names the caller's session picked at
// launch. Only a user API key held by a running session may ask: a login, a
// system key and a key whose session has ended are all told there is no such
// session. A picked name that no variable in reach answers to is reported in
// Missing, in the order the session picked, rather than failing the call.
func (s *AgentEnvService) SessionEnv(ctx context.Context, info *model.AuthInfo) (*AgentSessionEnv, error) {
	if info == nil || info.KeyType != model.KeyTypeUser || info.KeyID == uuid.Nil {
		return nil, agentEnvSessionNotFound()
	}
	sess, err := s.store.SessionByAPIKey(ctx, info.KeyID)
	if errors.Is(err, model.ErrNotFound) {
		return nil, agentEnvSessionNotFound()
	}
	if err != nil {
		return nil, fmt.Errorf("finding the agent session of an API key: %w", err)
	}
	vars, err := s.store.ListInReach(ctx, sess.NamespaceID, sess.ProjectID, sess.RepositoryID)
	if err != nil {
		return nil, fmt.Errorf("listing the agent env variables in reach: %w", err)
	}
	byName := make(map[string]model.AgentEnvVar, len(vars))
	for _, v := range effectiveAgentEnv(vars) {
		byName[v.Name] = v
	}
	out := &AgentSessionEnv{Variables: []AgentEnvValue{}, Missing: []string{}}
	seen := make(map[string]bool, len(sess.EnvNames))
	for _, name := range sess.EnvNames {
		if seen[name] {
			continue
		}
		seen[name] = true
		v, ok := byName[name]
		if !ok {
			out.Missing = append(out.Missing, name)
			continue
		}
		plain, err := s.cipher.Decrypt(v.ValueEnc)
		if err != nil {
			log.Ctx(ctx).Error().Err(err).Str("variable", v.Name).Str("owner_scope", v.Scope).
				Str("owner_id", agentEnvOwnerID(v).String()).Msg("agent env value could not be decrypted")
			return nil, model.NewKeyedError(ErrAgentEnvUndecryptable, "agent_env_decrypt_failed",
				"a stored value of "+v.Name+" could not be decrypted; replace it in Weaver", map[string]string{"name": v.Name})
		}
		out.Variables = append(out.Variables, AgentEnvValue{Name: v.Name, Value: plain})
	}
	sort.Slice(out.Variables, func(i, j int) bool { return out.Variables[i].Name < out.Variables[j].Name })
	log.Ctx(ctx).Info().Str("loom_session_row", sess.RowID.String()).Int("variables", len(out.Variables)).Msg("agent env served")
	return out, nil
}

// --- launch options ---

// AgentEnvOption is a variable a session can be given: the effective variable
// of its name in reach of the repository, never its value. Default says the
// Start dialog preselects it.
type AgentEnvOption struct {
	Name    string
	Secret  bool
	Scope   string
	Default bool
}

// Options returns the variables in reach of a session in repositoryID, one
// per name (repository over project over namespace), sorted by name. A
// variable is a default when it is the repository's own or its name is among
// the repository's default names. It does no RBAC: its callers have checked
// the caller's role on the work item.
func (s *AgentEnvService) Options(ctx context.Context, namespaceID *uuid.UUID, projectID, repositoryID uuid.UUID) ([]AgentEnvOption, error) {
	vars, err := s.store.ListInReach(ctx, namespaceID, projectID, &repositoryID)
	if err != nil {
		return nil, fmt.Errorf("listing agent env variables in reach: %w", err)
	}
	names, err := s.store.DefaultNames(ctx, repositoryID)
	if err != nil {
		return nil, fmt.Errorf("listing agent env default names: %w", err)
	}
	isDefault := make(map[string]bool, len(names))
	for _, n := range names {
		isDefault[n] = true
	}
	effective := effectiveAgentEnv(vars)
	out := make([]AgentEnvOption, 0, len(effective))
	for _, v := range effective {
		out = append(out, AgentEnvOption{
			Name: v.Name, Secret: v.Secret, Scope: v.Scope,
			Default: v.Scope == model.AgentEnvScopeRepository || isDefault[v.Name],
		})
	}
	return out, nil
}

// resolveAgentEnvPicks turns a start's picks into the names the session is
// given, sorted, without duplicates, never nil. When picked is false it is
// the options that are defaults. Otherwise the limit counts the request's
// list before duplicates are dropped, then every name must match the name
// pattern, then be one of options.
func resolveAgentEnvPicks(options []AgentEnvOption, picks []string, picked bool) ([]string, error) {
	out := []string{}
	if !picked {
		for _, o := range options {
			if o.Default {
				out = append(out, o.Name)
			}
		}
		return out, nil
	}
	if len(picks) > model.MaxAgentEnvNames {
		return nil, model.NewKeyedError(model.ErrValidation, "agent_env_picks_too_many",
			fmt.Sprintf("a session can be given at most %d variables", model.MaxAgentEnvNames),
			map[string]string{"max": strconv.Itoa(model.MaxAgentEnvNames)})
	}
	for _, n := range picks {
		if !model.ValidAgentEnvName(n) {
			return nil, agentEnvNameInvalid()
		}
	}
	inReach := make(map[string]bool, len(options))
	for _, o := range options {
		inReach[o.Name] = true
	}
	seen := make(map[string]bool, len(picks))
	for _, n := range picks {
		if !inReach[n] {
			return nil, model.NewKeyedError(model.ErrValidation, "agent_env_pick_unknown",
				n+" is not a variable this session can be given", map[string]string{"name": n})
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}
