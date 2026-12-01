package devseed

import (
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/aidan-bailey/weaver/internal/model"
)

// NamespaceSpec describes a generated namespace.
type NamespaceSpec struct {
	Slug        string
	DisplayName string
	Icon        string
	Color       string
}

// RepoSpec describes a generated repository in a namespace catalog.
type RepoSpec struct {
	Name string
	URL  string
}

// ProjectSpec describes a generated project inside a namespace.
type ProjectSpec struct {
	Key         string
	Name        string
	Description string
}

// WorkItemSpec describes a generated work item for a project.
type WorkItemSpec struct {
	Type         string
	Title        string
	Description  string
	Priority     string
	Labels       []string
	TargetStatus string
}

var namespaceTemplates = []struct {
	slug        string
	displayName string
	icon        string
	color       string
}{
	{"acme", "Acme Engineering", "building2", "blue"},
	{"nova", "Nova Labs", "rocket", "purple"},
	{"forge", "Forge Platform", "cpu", "orange"},
	{"atlas", "Atlas Cloud", "globe", "teal"},
	{"pulse", "Pulse Product", "zap", "amber"},
	{"shield", "Shield Security", "shield", "red"},
	{"lattice", "Lattice Data", "layers", "indigo"},
	{"compass", "Compass Ops", "compass", "green"},
}

var namespaceIcons = []string{
	"building2", "rocket", "cpu", "globe", "zap", "shield", "layers", "compass", "code", "briefcase",
}

var namespaceColors = []string{
	"blue", "purple", "orange", "teal", "amber", "red", "indigo", "green", "slate", "pink",
}

var repoTemplates = []struct {
	slug string
	name string
}{
	{"core-api", "Core API"},
	{"web-app", "Web App"},
	{"worker-jobs", "Worker Jobs"},
	{"infra-terraform", "Infra Terraform"},
	{"cli-tools", "CLI Tools"},
	{"design-system", "Design System"},
	{"docs-portal", "Docs Portal"},
	{"sdk-go", "Go SDK"},
}

var projectTemplates = []struct {
	keyPrefix string
	name      string
	desc      string
}{
	{"CORE", "Core Platform", "Core services, auth, and shared APIs."},
	{"WEB", "Web Experience", "Frontend application, navigation, and UI workflows."},
	{"INF", "Infrastructure", "Deployment pipelines, observability, and runtime tooling."},
	{"MOB", "Mobile Client", "Cross-platform mobile triage and offline sync."},
	{"DATA", "Data Pipeline", "Search indexing, analytics rollups, and reporting."},
	{"SEC", "Security & Auth", "Access control, audit trails, and credential hygiene."},
	{"DEVX", "Developer Experience", "CLIs, SDKs, and local development workflows."},
	{"DOCS", "Documentation", "Guides, API references, and onboarding docs."},
}

var reservedProjectKeys = map[string]bool{
	"API":   true,
	"SYS":   true,
	"ADMIN": true,
	"NEW":   true,
	"ALL":   true,
}

var workItemTitles = []string{
	"Add cursor pagination to activity feed",
	"Fix race condition in webhook retry scheduler",
	"Migrate session cache to structured keys",
	"Improve error banner copy on permission denied",
	"Add keyboard shortcut for quick status switch",
	"Audit timeout defaults for background jobs",
	"Support filtering board items by repository",
	"Consolidate duplicate validation helpers",
	"Reduce cold-start memory usage in worker",
	"Track SLA breach threshold warnings in timeline",
	"Handle empty state on repository catalog view",
	"Add smoke test coverage for project archive flow",
}

var workItemTypes = []string{
	model.WorkItemTypeTask,
	model.WorkItemTypeBug,
	model.WorkItemTypeEpic,
}

var workItemPriorities = []string{
	model.PriorityCritical,
	model.PriorityHigh,
	model.PriorityMedium,
	model.PriorityLow,
}

var workItemStatuses = []string{
	"backlog",
	"open",
	"in_progress",
	"done",
}

var workItemLabelPool = []string{
	"backend", "frontend", "api", "infra", "ux", "security", "perf", "docs",
}

// PickNamespaceSpecs generates count unique, valid NamespaceSpec entries.
func PickNamespaceSpecs(rng *rand.Rand, count int) []NamespaceSpec {
	if count <= 0 {
		return nil
	}
	offset := 0
	if rng != nil {
		offset = rng.IntN(len(namespaceTemplates))
	}

	specs := make([]NamespaceSpec, 0, count)
	used := make(map[string]bool, count)
	for i := range count {
		tmpl := namespaceTemplates[(offset+i)%len(namespaceTemplates)]
		slug := tmpl.slug
		displayName := tmpl.displayName
		if used[slug] {
			round := 2
			for {
				candidate := fmt.Sprintf("%s-%d", tmpl.slug, round)
				if len(candidate) > 30 {
					candidate = fmt.Sprintf("%s-%d", tmpl.slug[:25], round)
				}
				if !used[candidate] {
					slug = candidate
					displayName = fmt.Sprintf("%s %d", tmpl.displayName, round)
					break
				}
				round++
			}
		}
		used[slug] = true

		icon := tmpl.icon
		color := tmpl.color
		if !model.ValidNamespaceIcons[icon] {
			icon = namespaceIcons[i%len(namespaceIcons)]
		}
		if !model.ValidNamespaceColors[color] {
			color = namespaceColors[i%len(namespaceColors)]
		}

		specs = append(specs, NamespaceSpec{
			Slug:        slug,
			DisplayName: displayName,
			Icon:        icon,
			Color:       color,
		})
	}
	return specs
}

// PickRepoSpecs generates count unique generic-Git RepoSpec entries for nsSlug.
func PickRepoSpecs(rng *rand.Rand, nsSlug string, count int) []RepoSpec {
	if count <= 0 {
		return nil
	}
	offset := 0
	if rng != nil {
		offset = rng.IntN(len(repoTemplates))
	}

	specs := make([]RepoSpec, 0, count)
	used := make(map[string]bool, count)
	for i := range count {
		tmpl := repoTemplates[(offset+i)%len(repoTemplates)]
		slug := tmpl.slug
		name := tmpl.name
		if used[slug] {
			round := 2
			for {
				candidate := fmt.Sprintf("%s-%d", tmpl.slug, round)
				if !used[candidate] {
					slug = candidate
					name = fmt.Sprintf("%s %d", tmpl.name, round)
					break
				}
				round++
			}
		}
		used[slug] = true

		specs = append(specs, RepoSpec{
			Name: name,
			URL:  fmt.Sprintf("https://git.weaver.local/%s/%s.git", nsSlug, slug),
		})
	}
	return specs
}

// PickProjectSpecs generates count unique ProjectSpec entries avoiding usedKeys and reserved keys.
func PickProjectSpecs(rng *rand.Rand, nsSlug string, count int, usedKeys map[string]bool) []ProjectSpec {
	if count <= 0 {
		return nil
	}
	taken := make(map[string]bool, len(usedKeys)+len(reservedProjectKeys)+count)
	for k, v := range reservedProjectKeys {
		if v {
			taken[k] = true
		}
	}
	for k, v := range usedKeys {
		if v {
			taken[strings.ToUpper(k)] = true
		}
	}

	offset := 0
	if rng != nil {
		offset = rng.IntN(len(projectTemplates))
	}

	specs := make([]ProjectSpec, 0, count)
	for i := range count {
		tmpl := projectTemplates[(offset+i)%len(projectTemplates)]
		key := allocateProjectKey(tmpl.keyPrefix, taken)
		taken[key] = true

		name := tmpl.name
		if key != tmpl.keyPrefix {
			name = fmt.Sprintf("%s (%s)", tmpl.name, key)
		}

		specs = append(specs, ProjectSpec{
			Key:         key,
			Name:        name,
			Description: fmt.Sprintf("[%s] %s", nsSlug, tmpl.desc),
		})
	}
	return specs
}

func allocateProjectKey(prefix string, taken map[string]bool) string {
	base := strings.ToUpper(prefix)
	if len(base) >= 2 && len(base) <= 5 && !taken[base] {
		return base
	}
	stem := base
	if len(stem) > 3 {
		stem = stem[:3]
	}
	for n := 1; n < 100; n++ {
		candidate := fmt.Sprintf("%s%d", stem, n)
		if len(candidate) <= 5 && !taken[candidate] {
			return candidate
		}
	}
	short := base[:1]
	for n := 1; ; n++ {
		candidate := fmt.Sprintf("%s%d", short, n)
		if len(candidate) <= 5 && !taken[candidate] {
			return candidate
		}
	}
}

// PickWorkItemSpec generates a varied WorkItemSpec for the given project key and item index.
func PickWorkItemSpec(rng *rand.Rand, projectKey string, index int) WorkItemSpec {
	offset := 0
	if rng != nil {
		offset = rng.IntN(len(workItemTitles))
	}
	titleIdx := (offset + index) % len(workItemTitles)
	title := workItemTitles[titleIdx]
	if index >= len(workItemTitles) {
		title = fmt.Sprintf("%s (#%d)", title, index+1)
	}

	labelA := workItemLabelPool[index%len(workItemLabelPool)]
	labelB := workItemLabelPool[(index+3)%len(workItemLabelPool)]
	labels := []string{labelA}
	if labelB != labelA {
		labels = append(labels, labelB)
	}

	itemType := workItemTypes[index%len(workItemTypes)]
	priority := workItemPriorities[index%len(workItemPriorities)]
	targetStatus := workItemStatuses[index%len(workItemStatuses)]
	desc := fmt.Sprintf(
		"Seeded dev %s for **%s**.\n\n- Target status: `%s`\n- Priority: `%s`",
		itemType, projectKey, targetStatus, priority,
	)

	return WorkItemSpec{
		Type:         itemType,
		Title:        title,
		Description:  desc,
		Priority:     priority,
		Labels:       labels,
		TargetStatus: targetStatus,
	}
}
