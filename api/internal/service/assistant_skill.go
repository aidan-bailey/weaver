package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	assistantSkillMaxDescriptionRunes = 200
	assistantSkillMaxBodyBytes        = 16384
	// assistantSkillReservedName is the namespace prefix word of /me:name, so
	// no skill may take it.
	assistantSkillReservedName = "me"
)

var assistantSkillNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

var (
	errAssistantSkillNameInvalid = model.NewKeyedError(model.ErrValidation, "assistant_skill_name_invalid",
		"skill name must be 1-64 lowercase letters, digits or hyphens, starting with a letter or digit", nil)
	errAssistantSkillNameReserved = model.NewKeyedError(model.ErrValidation, "assistant_skill_name_reserved",
		`"me" is reserved and cannot be a skill name`, nil)
	errAssistantSkillDescriptionInvalid = model.NewKeyedError(model.ErrValidation, "assistant_skill_description_invalid",
		"skill description must be 1-200 characters on one line", nil)
	errAssistantSkillBodyRequired = model.NewKeyedError(model.ErrValidation, "assistant_skill_body_required",
		"skill body must not be blank", nil)
	errAssistantSkillBodyTooLong = model.NewKeyedError(model.ErrValidation, "assistant_skill_body_too_long",
		"skill body is too long", map[string]string{"max": "16384"})
	errAssistantSkillNameTaken = model.NewKeyedError(model.ErrAlreadyExists, "assistant_skill_name_taken",
		"a skill with this name already exists in this scope", nil)
	errAssistantSkillNotFound = model.NewKeyedError(model.ErrNotFound, "assistant_skill_not_found",
		"no such skill", nil)
	errAssistantSkillVersionNotFound = model.NewKeyedError(model.ErrNotFound, "assistant_skill_version_not_found",
		"no such skill version", nil)
)

// AssistantSkillRepo is the storage the skill service needs.
type AssistantSkillRepo interface {
	ListByScope(ctx context.Context, scope string, scopeID *uuid.UUID) ([]model.AssistantSkill, error)
	ListForContext(ctx context.Context, namespaceID, projectID *uuid.UUID, userID uuid.UUID) ([]model.AssistantSkill, error)
	GetByID(ctx context.Context, id uuid.UUID, includeDeleted bool) (*model.AssistantSkill, error)
	Create(ctx context.Context, s *model.AssistantSkill) error
	Update(ctx context.Context, w model.AssistantSkillWrite) (*model.AssistantSkill, bool, error)
	SoftDelete(ctx context.Context, id, by uuid.UUID) error
	ListVersions(ctx context.Context, skillID uuid.UUID) ([]model.AssistantSkillVersion, error)
	GetVersion(ctx context.Context, skillID uuid.UUID, version int) (*model.AssistantSkillVersion, error)
}

// AssistantSkillNamespaces resolves namespaces.
type AssistantSkillNamespaces interface {
	GetBySlug(ctx context.Context, slug string) (*model.Namespace, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.Namespace, error)
}

// AssistantSkillNamespaceMembers looks up a user's namespace membership.
type AssistantSkillNamespaceMembers interface {
	GetByNamespaceAndUser(ctx context.Context, namespaceID, userID uuid.UUID) (*model.NamespaceMember, error)
}

// AssistantSkillProjects resolves projects. GetByKey honours the namespace in
// ctx.
type AssistantSkillProjects interface {
	GetByKey(ctx context.Context, key string) (*model.Project, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.Project, error)
}

// AssistantSkillProjectMembers looks up a user's project membership.
type AssistantSkillProjectMembers interface {
	GetByProjectAndUser(ctx context.Context, projectID, userID uuid.UUID) (*model.ProjectMember, error)
}

// AssistantSkillDeps are the dependencies of AssistantSkillService.
type AssistantSkillDeps struct {
	Repo             AssistantSkillRepo
	Namespaces       AssistantSkillNamespaces
	NamespaceMembers AssistantSkillNamespaceMembers
	Projects         AssistantSkillProjects
	ProjectMembers   AssistantSkillProjectMembers
}

// AssistantSkillService manages assistant skills: who may read and write each
// scope, validation, and the version history.
type AssistantSkillService struct {
	repo             AssistantSkillRepo
	namespaces       AssistantSkillNamespaces
	namespaceMembers AssistantSkillNamespaceMembers
	projects         AssistantSkillProjects
	projectMembers   AssistantSkillProjectMembers
}

// NewAssistantSkillService creates an AssistantSkillService.
func NewAssistantSkillService(d AssistantSkillDeps) *AssistantSkillService {
	return &AssistantSkillService{
		repo:             d.Repo,
		namespaces:       d.Namespaces,
		namespaceMembers: d.NamespaceMembers,
		projects:         d.Projects,
		projectMembers:   d.ProjectMembers,
	}
}

// AssistantSkillScopeRef names the scope of a collection route. Namespace is
// a slug (namespace scope); ProjectKey is a project key (project scope), whose
// namespace comes from ctx.
type AssistantSkillScopeRef struct {
	Scope, Namespace, ProjectKey string
}

// AssistantSkillInput is a new skill's text.
type AssistantSkillInput struct {
	Name, Description, Body string
}

// AssistantSkillPatch is an edit: a nil field keeps its current value.
type AssistantSkillPatch struct {
	Name, Description, Body *string
}

// AssistantSkillView is a skill with the labels of its scope. Namespace is set
// for namespace and project skills, ProjectKey for project skills.
type AssistantSkillView struct {
	Skill      model.AssistantSkill
	Namespace  string
	ProjectKey string
}

// validateAssistantSkill checks the non-nil fields, in the order name
// pattern, reserved name, description, body blank, body size.
func validateAssistantSkill(name, description, body *string) error {
	if name != nil {
		if !assistantSkillNamePattern.MatchString(*name) {
			return errAssistantSkillNameInvalid
		}
		if *name == assistantSkillReservedName {
			return errAssistantSkillNameReserved
		}
	}
	if description != nil {
		n := utf8.RuneCountInString(*description)
		if n < 1 || n > assistantSkillMaxDescriptionRunes || strings.TrimSpace(*description) == "" || strings.IndexFunc(*description, unicode.IsControl) >= 0 {
			return errAssistantSkillDescriptionInvalid
		}
	}
	if body != nil {
		if strings.TrimSpace(*body) == "" {
			return errAssistantSkillBodyRequired
		}
		if len(*body) > assistantSkillMaxBodyBytes {
			return errAssistantSkillBodyTooLong
		}
	}
	return nil
}

// --- permissions ---

// canManage reports whether the caller may write the scope's skills: a system
// admin for global; a namespace or project owner or admin (or a system admin)
// for those scopes; only the owner for a user scope, with no admin bypass.
// It returns model.ErrNotFound for a non-member and model.ErrForbidden for a
// member of the wrong role.
func (s *AssistantSkillService) canManage(ctx context.Context, info *model.AuthInfo, scope string, scopeID *uuid.UUID) error {
	switch scope {
	case model.AssistantSkillScopeGlobal:
		return requireAdmin(info)
	case model.AssistantSkillScopeNamespace:
		if scopeID == nil {
			return fmt.Errorf("namespace skill without a namespace: %w", model.ErrNotFound)
		}
		if info.GlobalRole == model.RoleAdmin {
			return nil
		}
		m, err := s.namespaceMembers.GetByNamespaceAndUser(ctx, *scopeID, info.UserID)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return model.ErrNotFound
			}
			return fmt.Errorf("checking namespace membership: %w", err)
		}
		if !hasRole(m.Role, []string{model.NamespaceRoleOwner, model.NamespaceRoleAdmin}) {
			return model.ErrForbidden
		}
		return nil
	case model.AssistantSkillScopeProject:
		if scopeID == nil {
			return fmt.Errorf("project skill without a project: %w", model.ErrNotFound)
		}
		if info.GlobalRole == model.RoleAdmin {
			return nil
		}
		m, err := s.projectMembers.GetByProjectAndUser(ctx, *scopeID, info.UserID)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return model.ErrNotFound
			}
			return fmt.Errorf("checking project membership: %w", err)
		}
		if !hasRole(m.Role, []string{model.ProjectRoleOwner, model.ProjectRoleAdmin}) {
			return model.ErrForbidden
		}
		return nil
	case model.AssistantSkillScopeUser:
		if scopeID == nil || *scopeID != info.UserID {
			return model.ErrForbidden
		}
		return nil
	}
	return fmt.Errorf("unknown assistant skill scope %q: %w", scope, model.ErrValidation)
}

// canRead reports whether the caller may read the scope's skills. Today only
// those who manage a scope read it, because only admins have the assistant;
// this is where it widens when non-admins get the assistant (spec §6.1).
func (s *AssistantSkillService) canRead(ctx context.Context, info *model.AuthInfo, scope string, scopeID *uuid.UUID) error {
	return s.canManage(ctx, info, scope, scopeID)
}

// isDenied reports whether err is an authorization failure a by-ID route
// hides as a missing skill.
func isDenied(err error) bool {
	return errors.Is(err, model.ErrNotFound) || errors.Is(err, model.ErrForbidden)
}

// resolveRef resolves a collection route's scope to its scope ID.
func (s *AssistantSkillService) resolveRef(ctx context.Context, info *model.AuthInfo, ref AssistantSkillScopeRef) (*uuid.UUID, error) {
	switch ref.Scope {
	case model.AssistantSkillScopeGlobal:
		return nil, nil
	case model.AssistantSkillScopeNamespace:
		ns, err := s.namespaces.GetBySlug(ctx, ref.Namespace)
		if err != nil {
			return nil, fmt.Errorf("resolving namespace: %w", err)
		}
		return &ns.ID, nil
	case model.AssistantSkillScopeProject:
		p, err := s.projects.GetByKey(ctx, ref.ProjectKey)
		if err != nil {
			return nil, fmt.Errorf("resolving project: %w", err)
		}
		return &p.ID, nil
	case model.AssistantSkillScopeUser:
		id := info.UserID
		return &id, nil
	}
	return nil, fmt.Errorf("unknown assistant skill scope %q: %w", ref.Scope, model.ErrValidation)
}

// loadForCaller loads a skill by ID for a by-ID route, with the labels of its
// scope. A skill the caller can't read, that is missing, or whose namespace or
// project has been deleted is assistant_skill_not_found: a deleted scope's
// skills are unreachable (spec §5.1, §6.2), even for a former member or a
// system admin.
func (s *AssistantSkillService) loadForCaller(ctx context.Context, info *model.AuthInfo, id uuid.UUID, includeDeleted bool, check func(context.Context, *model.AuthInfo, string, *uuid.UUID) error) (*AssistantSkillView, error) {
	sk, err := s.repo.GetByID(ctx, id, includeDeleted)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAssistantSkillNotFound
		}
		return nil, fmt.Errorf("getting assistant skill: %w", err)
	}
	if err := check(ctx, info, sk.Scope, sk.ScopeID); err != nil {
		if isDenied(err) {
			return nil, errAssistantSkillNotFound
		}
		return nil, err
	}
	ns, key, err := s.labels(ctx, sk.Scope, sk.ScopeID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAssistantSkillNotFound
		}
		return nil, err
	}
	return &AssistantSkillView{Skill: *sk, Namespace: ns, ProjectKey: key}, nil
}

// labels returns the namespace slug and project key of a scope, empty where
// the scope has none.
func (s *AssistantSkillService) labels(ctx context.Context, scope string, scopeID *uuid.UUID) (namespace, projectKey string, err error) {
	if scopeID == nil {
		return "", "", nil
	}
	switch scope {
	case model.AssistantSkillScopeNamespace:
		ns, err := s.namespaces.GetByID(ctx, *scopeID)
		if err != nil {
			return "", "", fmt.Errorf("getting namespace: %w", err)
		}
		return ns.Slug, "", nil
	case model.AssistantSkillScopeProject:
		p, err := s.projects.GetByID(ctx, *scopeID)
		if err != nil {
			return "", "", fmt.Errorf("getting project: %w", err)
		}
		if p.NamespaceID != nil {
			ns, err := s.namespaces.GetByID(ctx, *p.NamespaceID)
			if err != nil {
				return "", "", fmt.Errorf("getting namespace: %w", err)
			}
			namespace = ns.Slug
		}
		return namespace, p.Key, nil
	}
	return "", "", nil
}

func (s *AssistantSkillService) view(ctx context.Context, sk model.AssistantSkill) (*AssistantSkillView, error) {
	ns, key, err := s.labels(ctx, sk.Scope, sk.ScopeID)
	if err != nil {
		return nil, err
	}
	return &AssistantSkillView{Skill: sk, Namespace: ns, ProjectKey: key}, nil
}

// mapAssistantSkillWriteError turns a repository name clash into
// assistant_skill_name_taken and a skill deleted mid-request into not found.
func mapAssistantSkillWriteError(err error, what string) error {
	switch {
	case errors.Is(err, model.ErrAlreadyExists):
		return errAssistantSkillNameTaken
	case errors.Is(err, model.ErrNotFound):
		return errAssistantSkillNotFound
	}
	return fmt.Errorf("%s: %w", what, err)
}

// --- collection routes ---

// List returns the live skills of a scope, with bodies, by name.
func (s *AssistantSkillService) List(ctx context.Context, info *model.AuthInfo, ref AssistantSkillScopeRef) ([]AssistantSkillView, error) {
	scopeID, err := s.resolveRef(ctx, info, ref)
	if err != nil {
		return nil, err
	}
	if err := s.canRead(ctx, info, ref.Scope, scopeID); err != nil {
		return nil, err
	}
	skills, err := s.repo.ListByScope(ctx, ref.Scope, scopeID)
	if err != nil {
		return nil, fmt.Errorf("listing assistant skills: %w", err)
	}
	ns, key, err := s.labels(ctx, ref.Scope, scopeID)
	if err != nil {
		return nil, err
	}
	out := make([]AssistantSkillView, 0, len(skills))
	for _, sk := range skills {
		out = append(out, AssistantSkillView{Skill: sk, Namespace: ns, ProjectKey: key})
	}
	return out, nil
}

// Create adds a skill to a scope as version 1.
func (s *AssistantSkillService) Create(ctx context.Context, info *model.AuthInfo, ref AssistantSkillScopeRef, in AssistantSkillInput) (*AssistantSkillView, error) {
	scopeID, err := s.resolveRef(ctx, info, ref)
	if err != nil {
		return nil, err
	}
	if err := s.canManage(ctx, info, ref.Scope, scopeID); err != nil {
		return nil, err
	}
	if err := validateAssistantSkill(&in.Name, &in.Description, &in.Body); err != nil {
		return nil, err
	}
	createdBy := info.UserID
	sk := &model.AssistantSkill{
		Scope:       ref.Scope,
		ScopeID:     scopeID,
		Name:        in.Name,
		Description: in.Description,
		Body:        in.Body,
		CreatedBy:   &createdBy,
	}
	if err := s.repo.Create(ctx, sk); err != nil {
		return nil, mapAssistantSkillWriteError(err, "creating assistant skill")
	}
	return s.view(ctx, *sk)
}

// --- by-ID routes ---

// Get returns a live skill the caller may read.
func (s *AssistantSkillService) Get(ctx context.Context, info *model.AuthInfo, id uuid.UUID) (*AssistantSkillView, error) {
	return s.loadForCaller(ctx, info, id, false, s.canRead)
}

// Update edits a skill: a changed text is its next version, an edit that
// changes nothing writes no version.
func (s *AssistantSkillService) Update(ctx context.Context, info *model.AuthInfo, id uuid.UUID, p AssistantSkillPatch) (*AssistantSkillView, error) {
	cur, err := s.loadForCaller(ctx, info, id, false, s.canManage)
	if err != nil {
		return nil, err
	}
	if err := validateAssistantSkill(p.Name, p.Description, p.Body); err != nil {
		return nil, err
	}
	sk, _, err := s.repo.Update(ctx, model.AssistantSkillWrite{
		SkillID:     id,
		Name:        p.Name,
		Description: p.Description,
		Body:        p.Body,
		EditedBy:    info.UserID,
	})
	if err != nil {
		return nil, mapAssistantSkillWriteError(err, "updating assistant skill")
	}
	cur.Skill = *sk
	return cur, nil
}

// Delete soft-deletes a skill; its versions stay readable.
func (s *AssistantSkillService) Delete(ctx context.Context, info *model.AuthInfo, id uuid.UUID) error {
	if _, err := s.loadForCaller(ctx, info, id, false, s.canManage); err != nil {
		return err
	}
	if err := s.repo.SoftDelete(ctx, id, info.UserID); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return errAssistantSkillNotFound
		}
		return fmt.Errorf("deleting assistant skill: %w", err)
	}
	return nil
}

// ListVersions returns a skill's versions newest first, without bodies. A
// deleted skill's history stays readable to those who could read it.
func (s *AssistantSkillService) ListVersions(ctx context.Context, info *model.AuthInfo, id uuid.UUID) ([]model.AssistantSkillVersion, error) {
	if _, err := s.loadForCaller(ctx, info, id, true, s.canRead); err != nil {
		return nil, err
	}
	vs, err := s.repo.ListVersions(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("listing assistant skill versions: %w", err)
	}
	return vs, nil
}

// GetVersion returns one version with its body.
func (s *AssistantSkillService) GetVersion(ctx context.Context, info *model.AuthInfo, id uuid.UUID, version int) (*model.AssistantSkillVersion, error) {
	if _, err := s.loadForCaller(ctx, info, id, true, s.canRead); err != nil {
		return nil, err
	}
	v, err := s.repo.GetVersion(ctx, id, version)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAssistantSkillVersionNotFound
		}
		return nil, fmt.Errorf("getting assistant skill version: %w", err)
	}
	return v, nil
}

// Restore copies an earlier version's text into a new version. Restoring the
// current text writes nothing.
func (s *AssistantSkillService) Restore(ctx context.Context, info *model.AuthInfo, id uuid.UUID, version int) (*AssistantSkillView, error) {
	cur, err := s.loadForCaller(ctx, info, id, false, s.canManage)
	if err != nil {
		return nil, err
	}
	v, err := s.repo.GetVersion(ctx, id, version)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAssistantSkillVersionNotFound
		}
		return nil, fmt.Errorf("getting assistant skill version: %w", err)
	}
	sk, _, err := s.repo.Update(ctx, model.AssistantSkillWrite{
		SkillID:      id,
		Name:         &v.Name,
		Description:  &v.Description,
		Body:         &v.Body,
		RestoredFrom: &v.Version,
		EditedBy:     info.UserID,
	})
	if err != nil {
		return nil, mapAssistantSkillWriteError(err, "restoring assistant skill version")
	}
	cur.Skill = *sk
	return cur, nil
}

// --- resolution ---

// assistantSkillPrecedence ranks the shared scopes: a higher rank overrides a
// lower one of the same name.
var assistantSkillPrecedence = map[string]int{
	model.AssistantSkillScopeGlobal:    0,
	model.AssistantSkillScopeNamespace: 1,
	model.AssistantSkillScopeProject:   2,
}

// effectiveSkills applies the precedence rule to the rows of one context: one
// shared skill per name, from the most specific scope (project, then
// namespace, then global), and every user row as personal. Both lists are
// sorted by name.
func effectiveSkills(rows []model.AssistantSkill) model.AssistantSkillsInEffect {
	shared := map[string]model.AssistantSkill{}
	personal := []model.AssistantSkill{}
	for _, r := range rows {
		if r.Scope == model.AssistantSkillScopeUser {
			personal = append(personal, r)
			continue
		}
		rank, known := assistantSkillPrecedence[r.Scope]
		if !known {
			continue
		}
		if cur, ok := shared[r.Name]; !ok || rank > assistantSkillPrecedence[cur.Scope] {
			shared[r.Name] = r
		}
	}
	out := model.AssistantSkillsInEffect{Shared: make([]model.AssistantSkill, 0, len(shared)), Personal: personal}
	for _, sk := range shared {
		out.Shared = append(out.Shared, sk)
	}
	byName := func(l []model.AssistantSkill) {
		sort.Slice(l, func(i, j int) bool { return l[i].Name < l[j].Name })
	}
	byName(out.Shared)
	byName(out.Personal)
	return out
}

// InEffect returns the skills a caller can invoke in a chat's context: the
// global skills, those of the namespace and project they may read, and their
// own. An empty or unknown namespace slug, a project key that is not in that
// namespace, or a level the caller may not read drops that level without an
// error: the picker shows what Send would resolve, never a reason.
func (s *AssistantSkillService) InEffect(ctx context.Context, info *model.AuthInfo, namespace, projectKey string) (*model.AssistantSkillsInEffect, error) {
	var nsID, projectID *uuid.UUID
	if namespace != "" {
		ns, err := s.namespaces.GetBySlug(ctx, namespace)
		switch {
		case err == nil:
			// A project is looked up whenever its namespace exists: a
			// project member need not belong to the namespace.
			if nsID, err = s.readableScope(ctx, info, model.AssistantSkillScopeNamespace, ns.ID); err != nil {
				return nil, err
			}
			if projectKey != "" {
				p, err := s.projects.GetByKey(model.ContextWithNamespaceID(ctx, ns.ID), projectKey)
				switch {
				case err == nil:
					if projectID, err = s.readableScope(ctx, info, model.AssistantSkillScopeProject, p.ID); err != nil {
						return nil, err
					}
				case !errors.Is(err, model.ErrNotFound):
					return nil, fmt.Errorf("resolving project: %w", err)
				}
			}
		case !errors.Is(err, model.ErrNotFound):
			return nil, fmt.Errorf("resolving namespace: %w", err)
		}
	}
	rows, err := s.repo.ListForContext(ctx, nsID, projectID, info.UserID)
	if err != nil {
		return nil, fmt.Errorf("listing assistant skills for context: %w", err)
	}
	eff := effectiveSkills(rows)
	return &eff, nil
}

// readableScope returns &id when the caller may read the scope, nil when they
// may not, and an error only for a failed lookup.
func (s *AssistantSkillService) readableScope(ctx context.Context, info *model.AuthInfo, scope string, id uuid.UUID) (*uuid.UUID, error) {
	if err := s.canRead(ctx, info, scope, &id); err != nil {
		if isDenied(err) {
			return nil, nil
		}
		return nil, err
	}
	return &id, nil
}

// Find returns the skill a /name (or, when personal, /me:name) invocation
// names in the context, with its body, or assistant_skill_not_found.
func (s *AssistantSkillService) Find(ctx context.Context, info *model.AuthInfo, namespace, projectKey string, personal bool, name string) (*model.AssistantSkill, error) {
	eff, err := s.InEffect(ctx, info, namespace, projectKey)
	if err != nil {
		return nil, err
	}
	list := eff.Shared
	if personal {
		list = eff.Personal
	}
	for i := range list {
		if list[i].Name == name {
			return &list[i], nil
		}
	}
	return nil, errAssistantSkillNotFound
}
