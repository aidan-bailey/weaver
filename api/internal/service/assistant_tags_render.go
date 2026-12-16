package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	tagTitleMax       = 200 // runes
	tagRepoDescMax    = 500 // runes
	tagShortSuffix    = " (details left out for size)"
	tagIndexCutNote   = "(index cut: find_memories searches the rest and reads files by path)"
	tagActivityLayout = "2006-01-02 15:04 UTC"
	tagDateLayout     = "2006-01-02"
)

// tagRenderer resolves one message's tag refs against the caller's scope. It
// loads the namespace list and the visible repositories at most once, and only
// when a ref needs them.
type tagRenderer struct {
	s        *AssistantTagService
	ctx      context.Context
	info     *model.AuthInfo
	scope    *model.ProjectScope
	byID     map[uuid.UUID]model.ScopedProject
	keyCount map[string]int
	ctxID    uuid.UUID
	base     string

	nss       []model.Namespace
	nssLoaded bool

	repos     []model.ScopedSourceRepo
	nameCount map[string]int
	reposDone bool
}

// Render validates the tag refs a message carries, resolves each against what
// the caller may see, and returns the tagged-context block together with the
// tags as the transcript stores them. A ref whose entity is missing or hidden
// fails the whole call with assistant_tag_unavailable. With no refs it returns
// an empty block.
func (s *AssistantTagService) Render(ctx context.Context, info *model.AuthInfo, refs []model.AssistantTagRef, c model.AssistantTagContext) (string, []model.AssistantStoredTag, error) {
	refs, err := validateTagRefs(refs)
	if err != nil {
		return "", nil, err
	}
	if len(refs) == 0 {
		return "", nil, nil
	}
	scope, err := s.scope.ResolveScope(ctx, info, model.ScopeQuery{})
	if err != nil {
		return "", nil, fmt.Errorf("resolving tag scope: %w", err)
	}
	r := &tagRenderer{
		s: s, ctx: ctx, info: info, scope: scope, byID: scope.ByID(),
		keyCount: make(map[string]int), base: strings.TrimRight(s.baseURL, "/"),
	}
	for _, p := range scope.Projects {
		r.keyCount[strings.ToLower(p.ProjectKey)]++
		if strings.EqualFold(p.NamespaceSlug, c.Namespace) && strings.EqualFold(p.ProjectKey, c.ProjectKey) {
			r.ctxID = p.ProjectID
		}
	}

	sections := make([]tagSection, 0, len(refs))
	tags := make([]model.AssistantStoredTag, 0, len(refs))
	for _, ref := range refs {
		sec, tag, err := r.render(ref)
		if err != nil {
			return "", nil, err
		}
		sections = append(sections, sec)
		tags = append(tags, tag)
	}
	return assembleTagBlock(sections), tags, nil
}

func (r *tagRenderer) render(ref model.AssistantTagRef) (tagSection, model.AssistantStoredTag, error) {
	switch ref.Kind {
	case model.AssistantTagWorkItem:
		return r.workItem(ref)
	case model.AssistantTagProject:
		return r.project(ref)
	case model.AssistantTagNamespace:
		return r.namespace(ref)
	case model.AssistantTagMilestone:
		return r.milestone(ref)
	case model.AssistantTagRepository:
		return r.repository(ref)
	default:
		return r.memories(ref)
	}
}

func (r *tagRenderer) scopedProject(ns, key string) (model.ScopedProject, bool) {
	for _, p := range r.scope.Projects {
		if p.NamespaceSlug == ns && p.ProjectKey == key {
			return p, true
		}
	}
	return model.ScopedProject{}, false
}

func (r *tagRenderer) qualifyKey(key string) bool { return r.keyCount[strings.ToLower(key)] > 1 }

func (r *tagRenderer) link(path string) string { return r.base + path }

func (r *tagRenderer) namespaces() ([]model.Namespace, error) {
	if !r.nssLoaded {
		nss, err := r.s.namespaces.ListUserNamespaces(r.ctx, r.info)
		if err != nil {
			return nil, fmt.Errorf("listing tag namespaces: %w", err)
		}
		r.nss, r.nssLoaded = nss, true
	}
	return r.nss, nil
}

func (r *tagRenderer) visibleRepo(id string) (model.ScopedSourceRepo, bool, error) {
	if !r.reposDone {
		repos, err := r.s.visibleRepos(r.ctx, r.info, r.scope)
		if err != nil {
			return model.ScopedSourceRepo{}, false, err
		}
		r.repos, r.nameCount, r.reposDone = repos, make(map[string]int), true
		for _, rp := range repos {
			r.nameCount[strings.ToLower(rp.Repo.Name)]++
		}
	}
	for _, rp := range r.repos {
		if rp.Repo.ID.String() == id {
			return rp, true, nil
		}
	}
	return model.ScopedSourceRepo{}, false, nil
}

// short is a section's stand-in when the block is out of budget: its heading
// plus the lines an assistant needs to find the entity.
func short(heading string, lines ...string) string {
	return strings.Join(append([]string{heading + tagShortSuffix}, lines...), "\n")
}

func (r *tagRenderer) workItem(ref model.AssistantTagRef) (tagSection, model.AssistantStoredTag, error) {
	p, ok := r.scopedProject(ref.Namespace, ref.ProjectKey)
	if !ok {
		return tagSection{}, model.AssistantStoredTag{}, errTagUnavailable(tagFallbackLabel(ref))
	}
	label := itemLabel(p.NamespaceSlug, p.ProjectKey, ref.Number, r.qualifyKey(p.ProjectKey))
	d, err := r.s.store.WorkItemDetail(r.ctx, p.ProjectID, ref.Number)
	if errors.Is(err, model.ErrNotFound) {
		return tagSection{}, model.AssistantStoredTag{}, errTagUnavailable(label)
	}
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, fmt.Errorf("reading tagged work item: %w", err)
	}

	path := itemPath(p.NamespaceSlug, p.ProjectKey, ref.Number)
	heading := fmt.Sprintf("### Work item %s: %s", qualifiedItem(p.NamespaceSlug, p.ProjectKey, ref.Number), cleanText(d.Title, tagTitleMax))
	linkLine := "Link: " + r.link(path)
	status := cleanText(d.Status, preambleMaxValueLen)
	if d.StatusCategory != "" {
		status += " (" + cleanText(d.StatusCategory, preambleMaxValueLen) + ")"
	}
	var labels []string
	for _, l := range d.Labels {
		if c := cleanText(l, preambleMaxValueLen); c != "" {
			labels = append(labels, c)
		}
	}
	desc, cut := cleanBlockText(deref(d.Description), tagItemDescMax)
	desc = strings.TrimSpace(desc)
	if desc == "" {
		desc = "(none)"
	}
	typeLine := "Type: " + cleanText(d.Type, preambleMaxValueLen) + " · Status: " + status + " · Priority: " + cleanText(d.Priority, preambleMaxValueLen)
	if d.Complexity != nil {
		typeLine += " · Complexity: " + cleanText(*d.Complexity, preambleMaxValueLen)
	}
	lines := []string{
		heading,
		linkLine,
		"Namespace: " + p.NamespaceSlug + " · Project: " + qualifiedProject(p.NamespaceSlug, p.ProjectKey),
		typeLine,
		"Assignee: " + nameOr(d.AssigneeName, "unassigned") + " · Milestone: " + nameOr(d.MilestoneName, "none") +
			" · Labels: " + joinOr(labels, "none") + " · Due: " + dateOr(d.DueDate),
		"Description:",
		desc,
	}
	if cut {
		lines = append(lines, fmt.Sprintf("(description cut at %d characters)", tagItemDescMax))
	}
	return tagSection{full: strings.Join(lines, "\n"), short: short(heading, linkLine)},
		model.AssistantStoredTag{Kind: ref.Kind, Label: label, Path: path, Ref: ref}, nil
}

func (r *tagRenderer) project(ref model.AssistantTagRef) (tagSection, model.AssistantStoredTag, error) {
	p, ok := r.scopedProject(ref.Namespace, ref.ProjectKey)
	if !ok {
		return tagSection{}, model.AssistantStoredTag{}, errTagUnavailable(tagFallbackLabel(ref))
	}
	label := projectLabel(p.NamespaceSlug, p.ProjectKey, r.qualifyKey(p.ProjectKey))
	proj, err := r.s.projects.GetByID(r.ctx, p.ProjectID)
	if errors.Is(err, model.ErrNotFound) {
		return tagSection{}, model.AssistantStoredTag{}, errTagUnavailable(label)
	}
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, fmt.Errorf("reading tagged project: %w", err)
	}
	counts, err := r.s.store.CategoryCounts(r.ctx, []uuid.UUID{p.ProjectID})
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, fmt.Errorf("counting tagged project items: %w", err)
	}
	progress, err := r.s.store.InProgressItems(r.ctx, p.ProjectID, tagInProgressLimit)
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, fmt.Errorf("listing tagged project's in-progress items: %w", err)
	}
	milestones, err := r.s.milestones.ListWithProgress(r.ctx, p.ProjectID)
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, fmt.Errorf("listing tagged project's milestones: %w", err)
	}
	since := r.s.now().UTC().Add(-tagActivityWindow)
	activity, err := r.s.store.ProjectActivity(r.ctx, p.ProjectID, since, tagActivityLimit)
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, fmt.Errorf("listing tagged project's activity: %w", err)
	}
	repos, err := r.s.projectRepos.ListByProject(r.ctx, p.ProjectID)
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, fmt.Errorf("listing tagged project's repositories: %w", err)
	}

	path := projectPath(p.NamespaceSlug, p.ProjectKey)
	projectRef := qualifiedProject(p.NamespaceSlug, p.ProjectKey)
	heading := "### Project " + projectRef + ": " + cleanText(p.ProjectName, tagTitleMax)
	linkLine := "Link: " + r.link(path)
	desc, _ := cleanBlockText(deref(proj.Description), tagItemDescMax)
	if desc = strings.TrimSpace(desc); desc == "" {
		desc = "(none)"
	}
	var repoNames []string
	for _, rp := range repos {
		repoNames = append(repoNames, cleanText(rp.Name, preambleMaxValueLen))
	}

	lines := []string{
		heading,
		linkLine,
		"Namespace: " + p.NamespaceSlug,
		"Description: " + desc,
		"Repositories: " + joinOr(repoNames, "none"),
		"Items by status category: " + categoryLine(counts[p.ProjectID]),
	}
	if len(progress) == 0 {
		lines = append(lines, "In progress: none")
	} else {
		lines = append(lines, "In progress:")
		for _, it := range progress {
			lines = append(lines, fmt.Sprintf("- %s-%d %s (%s)", projectRef, it.Number,
				cleanText(it.Title, tagTitleMax), nameOr(it.AssigneeName, "unassigned")))
		}
	}
	open := openMilestones(milestones)
	if len(open) == 0 {
		lines = append(lines, "Open milestones: none")
	} else {
		lines = append(lines, "Open milestones:")
		for _, m := range open {
			lines = append(lines, fmt.Sprintf("- %s · due %s · %d/%d done",
				cleanText(m.Name, preambleMaxValueLen), dateOr(m.DueDate), m.ClosedCount, m.TotalCount))
		}
	}
	if len(activity) == 0 {
		lines = append(lines, "Recent activity (last 14 days): none")
	} else {
		lines = append(lines, "Recent activity (last 14 days, newest first):")
		for _, a := range activity {
			lines = append(lines, "- "+activityLine(a, projectRef))
		}
	}
	return tagSection{full: strings.Join(lines, "\n"), short: short(heading, linkLine)},
		model.AssistantStoredTag{Kind: ref.Kind, Label: label, Path: path, Ref: ref}, nil
}

func (r *tagRenderer) namespace(ref model.AssistantTagRef) (tagSection, model.AssistantStoredTag, error) {
	label := namespaceLabel(ref.Namespace)
	nss, err := r.namespaces()
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, err
	}
	var ns *model.Namespace
	for i := range nss {
		if nss[i].Slug == ref.Namespace {
			ns = &nss[i]
			break
		}
	}
	if ns == nil {
		return tagSection{}, model.AssistantStoredTag{}, errTagUnavailable(label)
	}
	var projects []model.ScopedProject
	for _, p := range r.scope.Projects {
		if p.NamespaceSlug == ns.Slug {
			projects = append(projects, p)
		}
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].ProjectKey < projects[j].ProjectKey })
	projects = firstN(projects, tagNamespaceProjectsLimit)
	var counts map[uuid.UUID]map[string]int
	if len(projects) > 0 {
		ids := make([]uuid.UUID, len(projects))
		for i, p := range projects {
			ids[i] = p.ProjectID
		}
		if counts, err = r.s.store.CategoryCounts(r.ctx, ids); err != nil {
			return tagSection{}, model.AssistantStoredTag{}, fmt.Errorf("counting tagged namespace items: %w", err)
		}
	}

	path := namespacePath(ns.Slug)
	heading := "### Namespace " + ns.Slug + ": " + cleanText(ns.DisplayName, preambleMaxValueLen)
	linkLine := "Link: " + r.link(path)
	lines := []string{heading, linkLine}
	if len(projects) == 0 {
		lines = append(lines, "Projects: none")
	} else {
		lines = append(lines, "Projects:")
		for _, p := range projects {
			c := counts[p.ProjectID]
			lines = append(lines, fmt.Sprintf("- %s %s · to do %d · in progress %d", qualifiedProject(p.NamespaceSlug, p.ProjectKey),
				cleanText(p.ProjectName, tagTitleMax), c[model.CategoryTodo], c[model.CategoryInProgress]))
		}
	}
	return tagSection{full: strings.Join(lines, "\n"), short: short(heading, linkLine)},
		model.AssistantStoredTag{Kind: ref.Kind, Label: label, Path: path, Ref: ref}, nil
}

func (r *tagRenderer) milestone(ref model.AssistantTagRef) (tagSection, model.AssistantStoredTag, error) {
	unavailable := errTagUnavailable(tagFallbackLabel(ref))
	p, ok := r.scopedProject(ref.Namespace, ref.ProjectKey)
	if !ok {
		return tagSection{}, model.AssistantStoredTag{}, unavailable
	}
	id, _ := uuid.Parse(ref.MilestoneID) // validated by validateTagRefs
	m, err := r.s.milestones.GetByIDWithProgress(r.ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return tagSection{}, model.AssistantStoredTag{}, unavailable
	}
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, fmt.Errorf("reading tagged milestone: %w", err)
	}
	if m.ProjectID != p.ProjectID {
		return tagSection{}, model.AssistantStoredTag{}, unavailable
	}

	label := milestoneLabel(p.NamespaceSlug, p.ProjectKey, m.Name, r.qualifyKey(p.ProjectKey))
	path := milestonePath(p.NamespaceSlug, p.ProjectKey, m.ID)
	projectRef := qualifiedProject(p.NamespaceSlug, p.ProjectKey)
	heading := "### Milestone " + projectRef + ":" + cleanText(m.Name, preambleMaxValueLen)
	linkLine := "Link: " + r.link(path)
	desc, _ := cleanBlockText(deref(m.Description), tagMilestoneDescMax)
	if desc = strings.TrimSpace(desc); desc == "" {
		desc = "(none)"
	}
	lines := []string{
		heading,
		linkLine,
		fmt.Sprintf("Project: %s · Status: %s · Due: %s · Progress: %d/%d done",
			projectRef, cleanText(m.Status, preambleMaxValueLen), dateOr(m.DueDate), m.ClosedCount, m.TotalCount),
		"Description:",
		desc,
	}
	return tagSection{full: strings.Join(lines, "\n"), short: short(heading, linkLine)},
		model.AssistantStoredTag{Kind: ref.Kind, Label: label, Path: path, Ref: ref}, nil
}

func (r *tagRenderer) repository(ref model.AssistantTagRef) (tagSection, model.AssistantStoredTag, error) {
	rp, ok, err := r.visibleRepo(ref.RepositoryID)
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, err
	}
	if !ok {
		return tagSection{}, model.AssistantStoredTag{}, errTagUnavailable(tagFallbackLabel(ref))
	}
	label := repoLabel(rp.NamespaceSlug, rp.Repo.Name, r.nameCount[strings.ToLower(rp.Repo.Name)] > 1)
	path, _ := r.s.repoPaths(rp, r.ctxID, r.byID)

	var keys []string
	for _, id := range rp.LinkedProjectIDs {
		if p, ok := r.byID[id]; ok {
			keys = append(keys, qualifiedProject(p.NamespaceSlug, p.ProjectKey))
		}
	}
	sort.Strings(keys)

	heading := "### Repository " + cleanText(rp.Repo.Name, preambleMaxValueLen)
	var linkLines []string // the Weaver page first, when a linked project in scope gives one
	if path != "" {
		linkLines = append(linkLines, "Link: "+r.link(path))
	}
	urlLine := "URL: " + cleanText(rp.Repo.URL, tagTitleMax)
	idLine := "Repository ID: " + rp.Repo.ID.String() + " (pass it as repository to read_code and search_code)"
	branch := "unknown"
	if b := cleanText(deref(rp.Repo.DefaultBranch), preambleMaxValueLen); b != "" {
		branch = b
	}
	desc := cleanText(deref(rp.Repo.Description), tagRepoDescMax)
	if desc == "" {
		desc = "(none)"
	}
	lines := append([]string{heading}, linkLines...)
	lines = append(lines,
		urlLine,
		idLine,
		"Namespace: "+rp.NamespaceSlug+" · Full name: "+nameOr(rp.Repo.FullName, "none")+" · Default branch: "+branch,
		"Description: "+desc,
		"Linked projects: "+joinOr(keys, "none"),
	)
	shortLines := append([]string{"Tag: " + label}, linkLines...)
	return tagSection{full: strings.Join(lines, "\n"), short: short(heading, append(shortLines, idLine)...)},
		model.AssistantStoredTag{Kind: ref.Kind, Label: label, Path: path, Ref: ref}, nil
}

func (r *tagRenderer) memories(ref model.AssistantTagRef) (tagSection, model.AssistantStoredTag, error) {
	rp, ok, err := r.visibleRepo(ref.RepositoryID)
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, err
	}
	if !ok {
		return tagSection{}, model.AssistantStoredTag{}, errTagUnavailable(tagFallbackLabel(ref))
	}
	label := memoriesLabel(rp.NamespaceSlug, rp.Repo.Name, r.nameCount[strings.ToLower(rp.Repo.Name)] > 1)
	id, _ := uuid.Parse(ref.RepositoryID) // validated by validateTagRefs
	set, err := r.s.memories.List(r.ctx, r.info, id, false)
	if errors.Is(err, model.ErrForbidden) || errors.Is(err, model.ErrNotFound) {
		return tagSection{}, model.AssistantStoredTag{}, errTagUnavailable(label)
	}
	if err != nil {
		return tagSection{}, model.AssistantStoredTag{}, fmt.Errorf("reading tagged memories: %w", err)
	}
	_, path := r.s.repoPaths(rp, r.ctxID, r.byID)

	heading := "### Memories of " + cleanText(rp.Repo.Name, preambleMaxValueLen)
	var linkLines []string // the memories page, when a linked project in scope gives one
	if path != "" {
		linkLines = append(linkLines, "Link: "+r.link(path))
	}
	idLine := "Repository ID: " + rp.Repo.ID.String() + " (pass it as repository to find_memories)"
	index, cut := cutMemoryIndex(set.Index)
	index, _ = cleanBlockText(index, len(index))
	lines := append([]string{heading}, linkLines...)
	lines = append(lines, idLine,
		"Namespace: "+rp.NamespaceSlug+" · Repository: "+cleanText(rp.Repo.Name, preambleMaxValueLen),
		"Files: "+strconv.Itoa(len(set.Files)))
	if index = strings.TrimSpace(index); index != "" {
		lines = append(lines, index)
	}
	// set.IndexTruncated: the memory service already stopped the index at its
	// own line limit, which can leave a short index with files missing.
	if cut || set.IndexTruncated {
		lines = append(lines, tagIndexCutNote)
	}
	shortLines := append([]string{"Tag: " + label}, linkLines...)
	return tagSection{full: strings.Join(lines, "\n"), short: short(heading, append(shortLines, idLine)...)},
		model.AssistantStoredTag{Kind: ref.Kind, Label: label, Path: path, Ref: ref}, nil
}

// cutMemoryIndex cuts a memory index to tagMemoryIndexMax bytes on a whole
// line, reporting whether it cut.
func cutMemoryIndex(index string) (string, bool) {
	index = strings.TrimSpace(index)
	if len(index) <= tagMemoryIndexMax {
		return index, false
	}
	if index[tagMemoryIndexMax] == '\n' {
		return index[:tagMemoryIndexMax], true
	}
	head := index[:tagMemoryIndexMax]
	if i := strings.LastIndexByte(head, '\n'); i >= 0 {
		return head[:i], true
	}
	return "", true
}

// openMilestones keeps the open milestones, soonest due first and undated last,
// up to tagOpenMilestonesLimit.
func openMilestones(all []model.MilestoneWithProgress) []model.MilestoneWithProgress {
	var open []model.MilestoneWithProgress
	for _, m := range all {
		if m.Status == model.MilestoneStatusOpen {
			open = append(open, m)
		}
	}
	sort.SliceStable(open, func(i, j int) bool {
		a, b := open[i].DueDate, open[j].DueDate
		switch {
		case a == nil:
			return false
		case b == nil:
			return true
		}
		return a.Before(*b)
	})
	return firstN(open, tagOpenMilestonesLimit)
}

// categoryLine is the item count of each status category, in a fixed order:
// "to do N · in progress N · done N · cancelled N". A category missing from
// the counts prints as 0, and the "" category (a status its workflow lacks) is
// left out.
func categoryLine(c map[string]int) string {
	return fmt.Sprintf("to do %d · in progress %d · done %d · cancelled %d",
		c[model.CategoryTodo], c[model.CategoryInProgress], c[model.CategoryDone], c[model.CategoryCancelled])
}

// activityLine renders one recent event: "<time> · <actor> · namespace/KEY-N ·
// <phrase>", given the project as qualifiedProject names it.
func activityLine(a model.TagActivity, projectRef string) string {
	actor := cleanText(a.Actor, preambleMaxValueLen)
	if actor == "" {
		actor = "someone"
	}
	return fmt.Sprintf("%s · %s · %s-%d · %s", a.At.UTC().Format(tagActivityLayout), actor,
		projectRef, a.ItemNumber, activityPhrase(a))
}

func activityPhrase(a model.TagActivity) string {
	val := func(s *string) string {
		if c := cleanText(deref(s), preambleMaxValueLen); c != "" {
			return c
		}
		return "(none)"
	}
	switch a.EventType {
	case "created":
		return "created"
	case "status_changed":
		return "status " + val(a.OldValue) + " → " + val(a.NewValue)
	case "priority_changed":
		return "priority " + val(a.OldValue) + " → " + val(a.NewValue)
	case "assigned":
		return "assigned"
	case "unassigned":
		return "unassigned"
	case "comment_added":
		return "comment added"
	}
	phrase := cleanText(strings.ReplaceAll(a.EventType, "_", " "), preambleMaxValueLen)
	if a.OldValue != nil && a.NewValue != nil && !isUUID(*a.OldValue) && !isUUID(*a.NewValue) {
		phrase += " (" + val(a.OldValue) + " → " + val(a.NewValue) + ")"
	}
	return phrase
}

func isUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}

// nameOr is a person's or entity's name cleaned for one line, or def when empty.
func nameOr(s *string, def string) string {
	if c := cleanText(deref(s), preambleMaxValueLen); c != "" {
		return c
	}
	return def
}

func joinOr(items []string, def string) string {
	if len(items) == 0 {
		return def
	}
	return strings.Join(items, ", ")
}

func dateOr(t *time.Time) string {
	if t == nil {
		return "none"
	}
	return t.UTC().Format(tagDateLayout)
}
