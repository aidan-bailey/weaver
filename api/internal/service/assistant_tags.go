package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/weburl"
)

const (
	assistantMaxTags          = 10
	tagBlockBudget            = 32 << 10
	tagItemDescMax            = 2000 // runes
	tagMilestoneDescMax       = 1000 // runes
	tagMemoryIndexMax         = 8 << 10
	tagActivityLimit          = 25
	tagActivityWindow         = 14 * 24 * time.Hour
	tagInProgressLimit        = 20
	tagNamespaceProjectsLimit = 50
	tagOpenMilestonesLimit    = 10
	tagSearchItemLimit        = 8
	tagSearchOtherLimit       = 5
	tagQueryMaxRunes          = 64
	tagRepoPageSize           = 100
	tagRepoMaxPages           = 10
	tagBlockStart             = "[Weaver tagged context: entities the user tagged in this message]"
	tagBlockEnd               = "[End tagged context]"
)

// AssistantTagStore is the read-only query set behind tag search and rendering.
type AssistantTagStore interface {
	SearchWorkItems(ctx context.Context, s model.TagItemSearch) ([]model.TagItemHit, error)
	SearchMilestones(ctx context.Context, projectIDs []uuid.UUID, query, pattern string, contextProject uuid.UUID, limit int) ([]model.TagMilestoneHit, error)
	WorkItemDetail(ctx context.Context, projectID uuid.UUID, number int) (*model.TagWorkItemDetail, error)
	CategoryCounts(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]map[string]int, error)
	InProgressItems(ctx context.Context, projectID uuid.UUID, limit int) ([]model.TagItemLine, error)
	ProjectActivity(ctx context.Context, projectID uuid.UUID, since time.Time, limit int) ([]model.TagActivity, error)
	MemoryFileCounts(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID]int, error)
}

// AssistantTagScope resolves what the caller may see across namespaces.
type AssistantTagScope interface {
	ResolveScope(ctx context.Context, info *model.AuthInfo, q model.ScopeQuery) (*model.ProjectScope, error)
}

// AssistantTagNamespaces lists the caller's namespaces.
type AssistantTagNamespaces interface {
	ListUserNamespaces(ctx context.Context, info *model.AuthInfo) ([]model.Namespace, error)
}

// AssistantTagRepos lists the repositories the global Repositories page shows.
type AssistantTagRepos interface {
	ListAcross(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope, namespaceFilter []string, includeCatalog bool, cursor *uuid.UUID, limit int) ([]model.ScopedSourceRepo, bool, error)
}

// AssistantTagMemories reads a repository's memory set.
type AssistantTagMemories interface {
	List(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, includeDeleted bool) (*MemorySet, error)
}

// AssistantTagProjects reads one project by ID.
type AssistantTagProjects interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Project, error)
}

// AssistantTagProjectRepos lists the repositories linked to a project.
type AssistantTagProjectRepos interface {
	ListByProject(ctx context.Context, projectID uuid.UUID) ([]model.SourceRepo, error)
}

// AssistantTagMilestones reads milestones with their progress counts.
type AssistantTagMilestones interface {
	GetByIDWithProgress(ctx context.Context, id uuid.UUID) (*model.MilestoneWithProgress, error)
	ListWithProgress(ctx context.Context, projectID uuid.UUID) ([]model.MilestoneWithProgress, error)
}

// AssistantTagDeps are the collaborators of AssistantTagService.
type AssistantTagDeps struct {
	Store        AssistantTagStore
	Scope        AssistantTagScope
	Namespaces   AssistantTagNamespaces
	Repos        AssistantTagRepos
	Memories     AssistantTagMemories
	Projects     AssistantTagProjects
	ProjectRepos AssistantTagProjectRepos
	Milestones   AssistantTagMilestones
	BaseURL      string
	Now          func() time.Time
}

// AssistantTagService searches and renders the entities the assistant chat's
// @ tags point to.
type AssistantTagService struct {
	store        AssistantTagStore
	scope        AssistantTagScope
	namespaces   AssistantTagNamespaces
	repos        AssistantTagRepos
	memories     AssistantTagMemories
	projects     AssistantTagProjects
	projectRepos AssistantTagProjectRepos
	milestones   AssistantTagMilestones
	baseURL      string
	now          func() time.Time
}

// NewAssistantTagService creates an AssistantTagService. A nil Now means the
// wall clock.
func NewAssistantTagService(d AssistantTagDeps) *AssistantTagService {
	now := d.Now
	if now == nil {
		now = time.Now
	}
	return &AssistantTagService{
		store: d.Store, scope: d.Scope, namespaces: d.Namespaces, repos: d.Repos,
		memories: d.Memories, projects: d.Projects, projectRepos: d.ProjectRepos,
		milestones: d.Milestones, baseURL: d.BaseURL, now: now,
	}
}

// visibleRepos pages through the repositories the global Repositories page
// lists over the scope, up to tagRepoMaxPages pages of tagRepoPageSize.
func (s *AssistantTagService) visibleRepos(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope) ([]model.ScopedSourceRepo, error) {
	var all []model.ScopedSourceRepo
	var cursor *uuid.UUID
	for page := 0; page < tagRepoMaxPages; page++ {
		rows, hasMore, err := s.repos.ListAcross(ctx, info, scope, nil, true, cursor, tagRepoPageSize)
		if err != nil {
			return nil, fmt.Errorf("listing visible repositories: %w", err)
		}
		all = append(all, rows...)
		if !hasMore || len(rows) == 0 {
			break
		}
		last := rows[len(rows)-1].Repo.ID
		cursor = &last
	}
	return all, nil
}

// validateTagRefs checks each ref's shape, reduces it to the fields of its
// kind (with UUIDs in canonical form), collapses duplicates (keeping first-seen
// order) and enforces the per-message limit. It does not check that the
// entities exist or are visible; resolution does.
func validateTagRefs(refs []model.AssistantTagRef) ([]model.AssistantTagRef, error) {
	seen := make(map[model.AssistantTagRef]bool, len(refs))
	out := make([]model.AssistantTagRef, 0, len(refs))
	for _, ref := range refs {
		if !validTagRef(ref) {
			return nil, model.NewKeyedError(model.ErrValidation, "assistant_tag_invalid",
				"a tag is malformed", nil)
		}
		ref = normalizeTagRef(ref)
		if seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	if len(out) > assistantMaxTags {
		return nil, model.NewKeyedError(model.ErrValidation, "assistant_tags_too_many",
			"too many tags in one message", map[string]string{"max": strconv.Itoa(assistantMaxTags)})
	}
	return out, nil
}

// normalizeTagRef keeps only the fields that belong to a valid ref's kind and
// writes its UUIDs in canonical form, so equal refs compare equal.
func normalizeTagRef(ref model.AssistantTagRef) model.AssistantTagRef {
	canon := func(s string) string {
		id, _ := uuid.Parse(s)
		return id.String()
	}
	out := model.AssistantTagRef{Kind: ref.Kind}
	switch ref.Kind {
	case model.AssistantTagWorkItem:
		out.Namespace, out.ProjectKey, out.Number = ref.Namespace, ref.ProjectKey, ref.Number
	case model.AssistantTagProject:
		out.Namespace, out.ProjectKey = ref.Namespace, ref.ProjectKey
	case model.AssistantTagNamespace:
		out.Namespace = ref.Namespace
	case model.AssistantTagMilestone:
		out.Namespace, out.ProjectKey, out.MilestoneID = ref.Namespace, ref.ProjectKey, canon(ref.MilestoneID)
	case model.AssistantTagRepository, model.AssistantTagMemories:
		out.RepositoryID = canon(ref.RepositoryID)
	}
	return out
}

func validTagRef(ref model.AssistantTagRef) bool {
	slug := func(s string) bool { return preambleSlug.MatchString(s) }
	id := func(s string) bool { _, err := uuid.Parse(s); return err == nil }
	switch ref.Kind {
	case model.AssistantTagWorkItem:
		return slug(ref.Namespace) && slug(ref.ProjectKey) && ref.Number > 0
	case model.AssistantTagProject:
		return slug(ref.Namespace) && slug(ref.ProjectKey)
	case model.AssistantTagNamespace:
		return slug(ref.Namespace)
	case model.AssistantTagMilestone:
		return slug(ref.Namespace) && slug(ref.ProjectKey) && id(ref.MilestoneID)
	case model.AssistantTagRepository, model.AssistantTagMemories:
		return id(ref.RepositoryID)
	}
	return false
}

// tagFallbackLabel is the label for a tag whose entity can't be resolved. It is
// built from the ref alone and is never namespace-qualified.
func tagFallbackLabel(ref model.AssistantTagRef) string {
	switch ref.Kind {
	case model.AssistantTagWorkItem:
		return "@" + ref.ProjectKey + "-" + strconv.Itoa(ref.Number)
	case model.AssistantTagProject:
		return "@" + ref.ProjectKey
	case model.AssistantTagNamespace:
		return "@" + ref.Namespace
	case model.AssistantTagMilestone:
		return "@" + ref.ProjectKey + ":milestone"
	case model.AssistantTagMemories:
		return "@repository:memories"
	}
	return "@repository"
}

// nsPrefix is the "ns/" a tag label opens with when it is qualified, else "".
func nsPrefix(ns string, qualify bool) string {
	if qualify {
		return ns + "/"
	}
	return ""
}

func itemLabel(ns, key string, n int, qualify bool) string {
	return "@" + nsPrefix(ns, qualify) + key + "-" + strconv.Itoa(n)
}

func projectLabel(ns, key string, qualify bool) string {
	return "@" + nsPrefix(ns, qualify) + key
}

func namespaceLabel(slug string) string { return "@" + slug }

func milestoneLabel(ns, key, name string, qualify bool) string {
	return "@" + nsPrefix(ns, qualify) + key + ":" + cleanText(name, preambleMaxValueLen)
}

func repoLabel(ns, name string, qualify bool) string {
	return "@" + nsPrefix(ns, qualify) + cleanText(name, preambleMaxValueLen)
}

func memoriesLabel(ns, name string, qualify bool) string {
	return repoLabel(ns, name, qualify) + ":memories"
}

func itemPath(ns, key string, n int) string {
	return projectPath(ns, key) + "/items/" + strconv.Itoa(n)
}

func projectPath(ns, key string) string {
	return "/" + weburl.Segment(ns) + "/projects/" + key
}

func namespacePath(slug string) string {
	return "/" + weburl.Segment(slug) + "/projects"
}

func milestonePath(ns, key string, id uuid.UUID) string {
	return projectPath(ns, key) + "/milestones/" + id.String()
}

func repoPath(ns, key string, repoID uuid.UUID) string {
	return projectPath(ns, key) + "/repositories/" + repoID.String()
}

func memoriesPath(ns, key string, repoID uuid.UUID) string {
	return repoPath(ns, key, repoID) + "/memories"
}

// escapeLike makes s a literal inside a LIKE or ILIKE pattern (backslash is
// the default escape character).
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// cleanBlockText prepares multi-line user text for the tagged-context block.
// It drops control characters other than newline and tab and invisible format
// characters (zero-width spaces, the byte order mark), turns the Unicode
// line and paragraph separators into newlines, cuts to max runes
// (reporting whether it cut), and defuses any line that starts like a block
// marker ("[Weaver..." or "[End...", whatever follows) by turning its opening bracket into a
// parenthesis, so the text can neither close nor forge the block. Other
// brackets, links included, are kept.
func cleanBlockText(s string, max int) (string, bool) {
	var b strings.Builder
	n := 0
	cut := false
	for _, r := range s {
		if r == '\u2028' || r == '\u2029' {
			r = '\n'
		}
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.Is(unicode.Cf, r) {
			continue
		}
		if n == max {
			cut = true
			break
		}
		b.WriteRune(r)
		n++
	}
	lines := strings.Split(b.String(), "\n")
	for i, line := range lines {
		trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "[weaver") || strings.HasPrefix(lower, "[end") {
			lines[i] = line[:len(line)-len(trimmed)] + "(" + trimmed[1:]
		}
	}
	return strings.Join(lines, "\n"), cut
}

// tagSection is one tag's rendered text: full, and a short stand-in used when
// the full text would push the block over its budget.
type tagSection struct{ full, short string }

// assembleTagBlock joins the sections between the block markers. A section's
// full form is used only if it fits within tagBlockBudget together with the
// short forms of every section after it; otherwise its short form is used. The
// block stays within the budget as long as the short forms fit by themselves.
// It returns "" when there are no sections.
func assembleTagBlock(sections []tagSection) string {
	if len(sections) == 0 {
		return ""
	}
	// laterShorts[i] is the size of the short forms of sections i+1.. with their separators.
	laterShorts := make([]int, len(sections))
	for i := len(sections) - 2; i >= 0; i-- {
		laterShorts[i] = laterShorts[i+1] + 1 + len(sections[i+1].short)
	}
	size := len(tagBlockStart) + len(tagBlockEnd) + 2
	parts := make([]string, 0, len(sections))
	for i, sec := range sections {
		sep := 0
		if len(parts) > 0 {
			sep = 1
		}
		text := sec.full
		if size+sep+len(text)+laterShorts[i] > tagBlockBudget {
			text = sec.short
		}
		size += sep + len(text)
		parts = append(parts, text)
	}
	return tagBlockStart + "\n" + strings.Join(parts, "\n") + "\n" + tagBlockEnd
}

func errTagUnavailable(label string) error {
	return model.NewKeyedError(model.ErrValidation, "assistant_tag_unavailable",
		label+" can't be found, or you can't see it", map[string]string{"tag": label})
}
