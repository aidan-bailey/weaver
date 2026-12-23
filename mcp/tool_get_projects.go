package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// get_projects: the namespaces and projects the caller can see, or chosen
// projects with their statuses, milestones, repositories, members, queues and
// labels.

var getProjectsIncludes = []string{"statuses", "milestones", "repositories", "members", "queues", "labels"}

var getProjectsDefaultIncludes = []string{"statuses", "milestones", "repositories"}

func getProjectsTool(string) mcp.Tool {
	return rawTool("get_projects",
		"Without projects: every namespace and project you can see, with open and in-progress counts. With projects: each one's details and, by default, its statuses, milestones and repositories.",
		`{"type":"object","properties":{
"projects":{"type":"array","items":{"type":"string"},"description":"Project references: KEY or namespace/KEY"},
"include":{"type":"array","items":{"type":"string","enum":["statuses","milestones","repositories","members","queues","labels"]},"description":"Sections to add. Default: statuses, milestones, repositories"}}}`)
}

type getProjectsArgs struct {
	Projects []string `json:"projects"`
	Include  []string `json:"include"`
}

func handleGetProjects(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args getProjectsArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	for _, inc := range args.Include {
		if !slices.Contains(getProjectsIncludes, inc) {
			return mcp.NewToolResultError(fmt.Sprintf("unknown include %q; use any of %s", inc, strings.Join(getProjectsIncludes, ", "))), nil
		}
	}
	if len(args.Projects) == 0 && len(args.Include) > 0 {
		return mcp.NewToolResultError("include needs projects: name the projects whose sections you want"), nil
	}
	if err := checkTargets(len(args.Projects), "projects"); err != nil && len(args.Projects) > 0 {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	dir, err := projectDirectory(c, false)
	if err != nil {
		return mcp.NewToolResultError("listing projects: " + err.Error()), nil
	}
	if len(args.Projects) == 0 {
		return projectDirectoryResult(c, dir), nil
	}
	include := args.Include
	if len(include) == 0 {
		include = getProjectsDefaultIncludes
	}
	return projectDetailsResult(c, dir, args.Projects, include), nil
}

// projectDirectoryResult lists every namespace and its projects, one line
// each, so each can be passed back as a reference.
func projectDirectoryResult(c *Client, dir []Project) *mcp.CallToolResult {
	titles := map[string]string{}
	// The namespace list adds display names and namespaces without projects;
	// without it the directory alone still answers.
	if namespaces, err := c.ListNamespaces(); err == nil {
		for _, ns := range namespaces {
			slug := normalizeNamespace(ns.Slug)
			if ns.IsDefault {
				slug = defaultNamespace
			}
			titles[slug] = ns.DisplayName
		}
	}
	byNS := map[string][]Project{}
	for slug := range titles {
		byNS[slug] = nil
	}
	for _, p := range dir {
		byNS[p.NamespaceSlug] = append(byNS[p.NamespaceSlug], p)
	}
	slugs := slices.Sorted(maps.Keys(byNS))
	// The default namespace first, then the rest by slug.
	if i := slices.Index(slugs, defaultNamespace); i > 0 {
		slugs = append([]string{defaultNamespace}, slices.Delete(slugs, i, i+1)...)
	}

	var out output
	if len(dir) == 0 {
		out.add("You can see no projects.\n")
	}
	var notShown []string
	for _, slug := range slugs {
		head := "## Namespace " + slug
		if t := titles[slug]; t != "" && t != slug {
			head += " (" + t + ")"
		}
		block := head + "\n\n"
		projects := byNS[slug]
		slices.SortFunc(projects, func(a, b Project) int { return strings.Compare(a.Key, b.Key) })
		if len(projects) == 0 {
			block += "No projects you can see.\n"
		}
		for _, p := range projects {
			block += fmt.Sprintf("- %s: %s · %d open, %d in progress\n",
				showProject(c, projectLoc{Namespace: slug, Key: p.Key}), p.Name, p.OpenCount, p.InProgressCount)
		}
		block += "\n"
		if !out.add(block) {
			if _, cut := out.addCut(block); cut {
				notShown = append(notShown, slug)
			}
		}
	}
	if len(notShown) > 0 {
		out.left("projects of namespaces " + strings.Join(notShown, ", ") + " (some or all). Call get_projects with the projects you need, or find_items with namespace")
	}
	return out.result()
}

// projectJob is one read of get_projects' details: a project's own record
// (section "") or one of its sections.
type projectJob struct {
	project int
	section string
}

func projectDetailsResult(c *Client, dir []Project, refs []string, include []string) *mcp.CallToolResult {
	locs := make([]projectLoc, len(refs))
	errs := make([]error, len(refs))
	var jobs []projectJob
	for i, ref := range refs {
		locs[i], errs[i] = resolveProject(c, ref)
		if errs[i] != nil {
			continue
		}
		jobs = append(jobs, projectJob{project: i})
		for _, inc := range include {
			jobs = append(jobs, projectJob{project: i, section: inc})
		}
	}
	texts := parallelMap(len(jobs), func(j int) string {
		job := jobs[j]
		loc := locs[job.project]
		nc := c.in(loc.Namespace)
		if job.section == "" {
			return projectHead(c, nc, dir, loc)
		}
		return projectSection(nc, loc.Key, job.section)
	})
	heads := make([]string, len(refs))
	sections := make([]string, len(refs))
	for j, job := range jobs {
		if job.section == "" {
			heads[job.project] = texts[j]
		} else {
			sections[job.project] += texts[j]
		}
	}

	// When everything does not fit, each project gets an equal share.
	var out output
	total := 0
	for i := range refs {
		total += len(heads[i]) + len(sections[i]) + 100
	}
	fits := total <= out.room()
	share := max(1500, out.room()/max(1, len(refs)))
	failed := 0
	var notShown []string
	for i, ref := range refs {
		if errs[i] != nil {
			failed++
			out.add(fmt.Sprintf("## %s\n\nFAILED: %v\n\n", ref, errs[i]))
			continue
		}
		if strings.Contains(heads[i], "\n\nFAILED: ") {
			failed++
		}
		shown := showProject(c, locs[i])
		block := heads[i] + sections[i] + "\n"
		if fits && out.add(block) {
			continue
		}
		if out.room() < len(heads[i])+300 {
			notShown = append(notShown, shown)
			continue
		}
		budget := min(share, out.room())
		if len(block) <= budget {
			out.add(block)
			continue
		}
		kept, _ := cutToLines(block, max(len(heads[i]), budget-100))
		out.add(kept + "\n(cut short)\n\n")
		out.left(fmt.Sprintf("the rest of %s: call get_projects with projects [%s] and fewer includes", shown, shown))
	}
	if len(notShown) > 0 {
		out.left("projects not shown, call get_projects with them: " + strings.Join(notShown, ", "))
	}
	if failed == len(refs) {
		return mcp.NewToolResultError(out.text())
	}
	return out.result()
}

// projectHead prints a project's name, description and counts, or why it
// could not be read.
func projectHead(c, nc *Client, dir []Project, loc projectLoc) string {
	shown := showProject(c, loc)
	p, err := nc.GetProject(loc.Key)
	if err != nil {
		return fmt.Sprintf("## %s\n\nFAILED: %v\n", shown, err)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "## %s: %s\n\n", shown, p.Name)
	fmt.Fprintf(&sb, "- **Namespace**: %s\n", loc.Namespace)
	for _, d := range dir {
		if d.NamespaceSlug == loc.Namespace && d.Key == loc.Key {
			fmt.Fprintf(&sb, "- **Items**: %d open, %d in progress, %d created in all\n", d.OpenCount, d.InProgressCount, p.ItemCounter)
			break
		}
	}
	if p.Description != nil && strings.TrimSpace(*p.Description) != "" {
		fmt.Fprintf(&sb, "\n%s\n", strings.TrimRight(*p.Description, "\n"))
	}
	return sb.String()
}

// projectSection reads and prints one section of a project.
func projectSection(nc *Client, key, section string) string {
	switch section {
	case "statuses":
		return sectionOrError("Statuses", func() (string, error) {
			statuses, err := nc.ListProjectStatuses(key)
			if err != nil {
				return "", err
			}
			var sb strings.Builder
			for _, s := range statuses {
				fmt.Fprintf(&sb, "- %s", s.Name)
				if s.DisplayName != "" && s.DisplayName != s.Name {
					fmt.Fprintf(&sb, " (%q)", s.DisplayName)
				}
				fmt.Fprintf(&sb, " · %s\n", s.Category)
			}
			return sb.String(), nil
		})
	case "milestones":
		return sectionOrError("Milestones", func() (string, error) {
			ms, err := nc.ListMilestones(key)
			if err != nil {
				return "", err
			}
			var sb strings.Builder
			for _, m := range ms {
				fmt.Fprintf(&sb, "- %s · %s", m.Name, m.Status)
				if m.DueDate != nil && *m.DueDate != "" {
					fmt.Fprintf(&sb, " · due %s", *m.DueDate)
				}
				fmt.Fprintf(&sb, " · %d/%d closed\n", m.ClosedCount, m.TotalCount)
				if m.Description != nil && strings.TrimSpace(*m.Description) != "" {
					fmt.Fprintf(&sb, "  %s\n", oneLine(*m.Description))
				}
			}
			return sb.String(), nil
		})
	case "repositories":
		return sectionOrError("Repositories", func() (string, error) {
			repos, err := nc.ListProjectRepos(key)
			if err != nil {
				return "", err
			}
			var sb strings.Builder
			for _, r := range repos {
				fmt.Fprintf(&sb, "- %s", r.Name)
				if r.FullName != nil && *r.FullName != "" && *r.FullName != r.Name {
					fmt.Fprintf(&sb, " (%s)", *r.FullName)
				}
				if r.URL != "" {
					fmt.Fprintf(&sb, " · %s", r.URL)
				}
				if r.DefaultBranch != nil && *r.DefaultBranch != "" {
					fmt.Fprintf(&sb, " · default branch %s", *r.DefaultBranch)
				}
				if r.Archived != nil && *r.Archived {
					sb.WriteString(" · archived")
				}
				sb.WriteString("\n")
			}
			return sb.String(), nil
		})
	case "members":
		return sectionOrError("Members", func() (string, error) {
			members, err := nc.ListMembers(key)
			if err != nil {
				return "", err
			}
			var sb strings.Builder
			for _, m := range members {
				fmt.Fprintf(&sb, "- %s <%s> · %s", m.DisplayName, m.Email, m.Role)
				if m.Kind == kindAgent {
					sb.WriteString(" · agent")
				}
				sb.WriteString("\n")
			}
			return sb.String(), nil
		})
	case "labels":
		return sectionOrError("Labels", func() (string, error) {
			labels, err := nc.ListProjectLabels(key)
			if err != nil {
				return "", err
			}
			var sb strings.Builder
			for _, l := range labels {
				fmt.Fprintf(&sb, "- %s · %s\n", l.QualifiedName(), l.Scope)
				if strings.TrimSpace(l.Description) != "" {
					fmt.Fprintf(&sb, "  %s\n", oneLine(l.Description))
				}
			}
			return sb.String(), nil
		})
	case "queues":
		return sectionOrError("Queues", func() (string, error) {
			qs, err := nc.ListQueues(key)
			if err != nil {
				return "", err
			}
			var sb strings.Builder
			for _, q := range qs {
				public := "private"
				if q.IsPublic {
					public = "public"
				}
				fmt.Fprintf(&sb, "- %s · %s · %s · default priority %s\n", q.Name, q.QueueType, public, q.DefaultPriority)
				if q.Description != nil && strings.TrimSpace(*q.Description) != "" {
					fmt.Fprintf(&sb, "  %s\n", oneLine(*q.Description))
				}
			}
			return sb.String(), nil
		})
	}
	return ""
}
