package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// update_project: create a project or change one, with its members,
// milestones and queues, in one call.

func updateProjectToolV2(string) mcp.Tool {
	return rawTool("update_project",
		"Create or change a project: name, description, members, milestones and queues. Give project, or create for a new one. Runs name and description, then members, milestones, queues, in order; a failure does not stop the rest (a failed create skips everything) and nothing is rolled back.",
		`{"type":"object","properties":{
"project":{"type":"string","description":"KEY or namespace/KEY"},
"create":{"type":"object","required":["key","name"],"description":"A new project, in place of project","properties":{"namespace":{"type":"string","description":"Default: WEAVER_NAMESPACE, else default"},"key":{"type":"string","description":"2-10 uppercase letters or digits, starting with a letter"},"name":{"type":"string"}}},
"name":{"type":"string"},
"description":{"type":"string","description":"Markdown; an empty string clears it"},
"members":{"type":"array","items":{"type":"object","required":["user"],"properties":{"user":{"type":"string","description":"Email, exact name, 'me' or UUID"},"role":{"type":"string","description":"member (default), admin or owner: adds the user or changes their role"},"remove":{"type":"boolean"}}}},
"milestones":{"type":"array","items":{"type":"object","properties":{"milestone":{"type":"string","description":"Name or ID to change; omit to create one (needs name)"},"name":{"type":"string"},"description":{"type":"string","description":"An empty string clears it"},"due_date":{"type":"string","description":"YYYY-MM-DD, or 'none'"},"status":{"type":"string","enum":["open","closed"]}}}},
"queues":{"type":"array","items":{"type":"object","properties":{"queue":{"type":"string","description":"Name or ID to change; omit to create one (needs name and queue_type)"},"name":{"type":"string"},"description":{"type":"string","description":"An empty string clears it"},"queue_type":{"type":"string","description":"support, alerts, feedback or general"},"is_public":{"type":"boolean"},"default_priority":{"type":"string","description":"critical, high, medium or low"}}}}}}`)
}

type projectCreate struct {
	Namespace string `json:"namespace"`
	Key       string `json:"key"`
	Name      string `json:"name"`
}

type memberChange struct {
	User   string  `json:"user"`
	Role   *string `json:"role"`
	Remove bool    `json:"remove"`
}

type milestoneChange struct {
	Milestone   *string `json:"milestone"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
	DueDate     *string `json:"due_date"`
	Status      *string `json:"status"`
}

type queueChange struct {
	Queue           *string `json:"queue"`
	Name            *string `json:"name"`
	Description     *string `json:"description"`
	QueueType       *string `json:"queue_type"`
	IsPublic        *bool   `json:"is_public"`
	DefaultPriority *string `json:"default_priority"`
}

type updateProjectArgs struct {
	Project     *string           `json:"project"`
	Create      *projectCreate    `json:"create"`
	Name        *string           `json:"name"`
	Description *string           `json:"description"`
	Members     []memberChange    `json:"members"`
	Milestones  []milestoneChange `json:"milestones"`
	Queues      []queueChange     `json:"queues"`
}

// validate refuses a malformed call before any request.
func (a updateProjectArgs) validate() error {
	hasProject := a.Project != nil && strings.TrimSpace(*a.Project) != ""
	switch {
	case hasProject && a.Create != nil:
		return fmt.Errorf("give project or create, not both")
	case !hasProject && a.Create == nil:
		return fmt.Errorf("give project (KEY or namespace/KEY), or create for a new project")
	}
	if a.Create != nil {
		if strings.TrimSpace(a.Create.Key) == "" || strings.TrimSpace(a.Create.Name) == "" {
			return fmt.Errorf("create needs key and name")
		}
		if a.Name != nil {
			return fmt.Errorf("give a new project's name in create.name")
		}
	}
	if a.Name != nil && strings.TrimSpace(*a.Name) == "" {
		return fmt.Errorf("name cannot be empty")
	}
	for i, m := range a.Members {
		switch {
		case strings.TrimSpace(m.User) == "":
			return fmt.Errorf("members[%d] names no user", i)
		case m.Remove && m.Role != nil:
			return fmt.Errorf("members[%d]: give role or remove, not both", i)
		case m.Role != nil && strings.TrimSpace(*m.Role) == "":
			return fmt.Errorf("members[%d]: role cannot be empty", i)
		}
	}
	for i, m := range a.Milestones {
		if err := checkNamedChange("milestone", i, m.Milestone, m.Name, m.Description != nil || m.DueDate != nil || m.Status != nil); err != nil {
			return err
		}
		if m.Status != nil && *m.Status != "open" && *m.Status != "closed" {
			return fmt.Errorf("milestones[%d]: status must be open or closed", i)
		}
	}
	for i, q := range a.Queues {
		if err := checkNamedChange("queue", i, q.Queue, q.Name, q.Description != nil || q.QueueType != nil || q.IsPublic != nil || q.DefaultPriority != nil); err != nil {
			return err
		}
		if q.Queue == nil && (q.QueueType == nil || strings.TrimSpace(*q.QueueType) == "") {
			return fmt.Errorf("queues[%d] creates a queue and needs queue_type (support, alerts, feedback or general)", i)
		}
	}
	n := len(a.Members) + len(a.Milestones) + len(a.Queues)
	if a.Create != nil || a.Name != nil || a.Description != nil {
		n++
	}
	if n == 0 {
		return fmt.Errorf("nothing to do: give name, description, members, milestones or queues")
	}
	return checkTargets(n, "changes (members, milestones and queues together)")
}

// checkNamedChange checks one milestones or queues element: ref names the
// one to change; without it the element creates one and needs a name.
func checkNamedChange(what string, i int, ref, name *string, otherFields bool) error {
	switch {
	case ref != nil && strings.TrimSpace(*ref) == "":
		return fmt.Errorf("%ss[%d]: %s cannot be empty; omit it to create one", what, i, what)
	case name != nil && strings.TrimSpace(*name) == "":
		return fmt.Errorf("%ss[%d]: name cannot be empty", what, i)
	case ref == nil && name == nil:
		return fmt.Errorf("%ss[%d] creates a %s and needs name", what, i, what)
	case ref != nil && name == nil && !otherFields:
		return fmt.Errorf("%ss[%d] changes nothing: give at least one field", what, i)
	}
	return nil
}

func handleUpdateProjectV2(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args updateProjectArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if err := args.validate(); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	run := &projectRun{c: c}
	if args.Create != nil {
		if !run.create(*args.Create, args.Description) {
			run.skipAll(args)
			return run.rep.result(), nil
		}
	} else {
		loc, err := resolveProject(c, *args.Project)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		run.loc, run.label, run.nc = loc, showProject(c, loc), c.in(loc.Namespace)
		run.fields(args.Name, args.Description)
	}
	run.members(args.Members)
	for _, m := range args.Milestones {
		run.milestone(m)
	}
	for _, q := range args.Queues {
		run.queue(q)
	}
	if run.rep.done > 0 {
		resetLookups() // member lists and names cached before the changes are stale
	}
	return run.rep.result(), nil
}

// projectRun is the state one update_project call shares between its changes.
type projectRun struct {
	c, nc *Client // nc is placed in the project's namespace
	loc   projectLoc
	label string // the project as printed
	rep   report
}

// create makes the new project and reports whether it exists.
func (r *projectRun) create(cr projectCreate, description *string) bool {
	ns := cr.Namespace
	if strings.TrimSpace(ns) == "" {
		ns = os.Getenv("WEAVER_NAMESPACE")
	}
	ns = normalizeNamespace(ns)
	key := strings.TrimSpace(cr.Key)
	params := CreateProjectParams{Name: cr.Name, Key: key}
	if description != nil && *description != "" {
		params.Description = description
	}
	r.nc = r.c.in(ns)
	p, err := r.nc.CreateProject(params)
	if err != nil {
		r.rep.fail("create project "+ns+"/"+key, err)
		return false
	}
	resetLookups() // the project directory must list the new project
	if p.Key != "" {
		key = p.Key
	}
	r.loc = projectLoc{Namespace: ns, Key: key}
	r.label = ns + "/" + key
	r.rep.ok("created project %s (%s)", r.label, cr.Name)
	return true
}

// skipAll reports every change of the call as skipped.
func (r *projectRun) skipAll(args updateProjectArgs) {
	const why = "the project was not created"
	for _, m := range args.Members {
		r.rep.skip("member "+m.User, why)
	}
	for _, m := range args.Milestones {
		r.rep.skip("milestone "+*m.Name, why) // validate: a create has a name
	}
	for _, q := range args.Queues {
		r.rep.skip("queue "+*q.Name, why)
	}
}

// projectPatch collects a PATCH body and the list of what it changes.
type projectPatch struct {
	body    map[string]any
	changed []string
}

func newProjectPatch() *projectPatch { return &projectPatch{body: map[string]any{}} }

func (p *projectPatch) set(field string, v any, label string) {
	p.body[field] = v
	p.changed = append(p.changed, label)
}

// text sets a text field, or clears it (null) when clear holds.
func (p *projectPatch) text(field, label, v string, clear bool) {
	if clear {
		p.set(field, nil, label+" cleared")
		return
	}
	p.set(field, v, label)
}

func (p *projectPatch) String() string { return strings.Join(p.changed, ", ") }

// fields changes the project's name and description.
func (r *projectRun) fields(name, description *string) {
	if name == nil && description == nil {
		return
	}
	p := newProjectPatch()
	if name != nil {
		p.set("name", *name, "name → "+*name)
	}
	if description != nil {
		// The project route ignores a null description; an empty string
		// clears it.
		label := "description"
		if *description == "" {
			label = "description cleared"
		}
		p.set("description", *description, label)
	}
	if _, err := r.nc.UpdateProject(r.loc.Key, p.body); err != nil {
		r.rep.fail("project "+r.label, err)
		return
	}
	r.rep.ok("project %s: %s", r.label, p)
}

// members adds, re-roles and removes members, reading the member list once
// to tell an add from a role change.
func (r *projectRun) members(changes []memberChange) {
	var current []ProjectMember
	var listErr error
	listed := false
	for _, m := range changes {
		what := "member " + m.User
		id, err := resolveUser(r.c, m.User)
		if err != nil {
			r.rep.fail(what, err)
			continue
		}
		if m.Remove {
			if err := r.nc.RemoveMember(r.loc.Key, id); err != nil {
				r.rep.fail(what, err)
				continue
			}
			current = slices.DeleteFunc(current, func(p ProjectMember) bool { return p.UserID == id })
			r.rep.ok("removed %s from %s", m.User, r.label)
			continue
		}
		if !listed {
			current, listErr = r.nc.ListMembers(r.loc.Key)
			listed = true
		}
		if listErr != nil {
			r.rep.fail(what, fmt.Errorf("reading the members: %w", listErr))
			continue
		}
		role := "member"
		if m.Role != nil {
			role = strings.TrimSpace(*m.Role)
		}
		i := slices.IndexFunc(current, func(p ProjectMember) bool { return p.UserID == id })
		switch {
		case i < 0:
			if _, err := r.nc.AddMember(r.loc.Key, AddMemberParams{UserID: id, Role: role}); err != nil {
				r.rep.fail(what, err)
				continue
			}
			current = append(current, ProjectMember{UserID: id, Role: role})
			r.rep.ok("added %s to %s as %s", m.User, r.label, role)
		case m.Role == nil || strings.EqualFold(current[i].Role, role):
			r.rep.ok("%s is already a member of %s as %s; nothing changed", m.User, r.label, current[i].Role)
		default:
			if _, err := r.nc.UpdateMemberRole(r.loc.Key, id, role); err != nil {
				r.rep.fail(what, err)
				continue
			}
			r.rep.ok("%s: role %s → %s in %s", m.User, current[i].Role, role, r.label)
			current[i].Role = role
		}
	}
}

// milestone creates or changes one milestone.
func (r *projectRun) milestone(m milestoneChange) {
	if m.Milestone == nil {
		what := "milestone " + *m.Name
		params := CreateMilestoneParams{Name: *m.Name}
		if m.Description != nil && *m.Description != "" {
			params.Description = m.Description
		}
		if m.DueDate != nil && *m.DueDate != "" && !isNone(*m.DueDate) {
			params.DueDate = m.DueDate
		}
		ms, err := r.nc.CreateMilestone(r.loc.Key, params)
		if err != nil {
			r.rep.fail(what, err)
			return
		}
		resetLookups()
		line := fmt.Sprintf("created milestone %s in %s (id %s)", *m.Name, r.label, ms.ID)
		if m.Status != nil && *m.Status == "closed" {
			// The create route takes no status.
			if _, err := r.nc.UpdateMilestone(r.loc.Key, ms.ID, map[string]any{"status": "closed"}); err != nil {
				r.rep.fail(what, fmt.Errorf("created (id %s), but closing it failed: %w", ms.ID, err))
				return
			}
			line += ", closed"
		}
		r.rep.ok("%s", line)
		return
	}

	what := "milestone " + *m.Milestone
	found, err := resolveMilestone(r.nc, r.loc.Key, *m.Milestone)
	if err != nil {
		r.rep.fail(what, err)
		return
	}
	p := newProjectPatch()
	if m.Name != nil {
		p.set("name", *m.Name, "name → "+*m.Name)
	}
	if m.Description != nil {
		p.text("description", "description", *m.Description, *m.Description == "")
	}
	if m.DueDate != nil {
		if *m.DueDate == "" || isNone(*m.DueDate) {
			p.set("due_date", nil, "due date cleared")
		} else {
			p.set("due_date", *m.DueDate, "due "+*m.DueDate)
		}
	}
	if m.Status != nil {
		p.set("status", *m.Status, "status → "+*m.Status)
	}
	if _, err := r.nc.UpdateMilestone(r.loc.Key, found.ID, p.body); err != nil {
		r.rep.fail(what, err)
		return
	}
	resetLookups()
	r.rep.ok("milestone %s in %s: %s", found.Label, r.label, p)
}

// queue creates or changes one queue.
func (r *projectRun) queue(q queueChange) {
	if q.Queue == nil {
		what := "queue " + *q.Name
		params := CreateQueueParams{Name: *q.Name, QueueType: strings.TrimSpace(*q.QueueType)}
		if q.Description != nil && *q.Description != "" {
			params.Description = q.Description
		}
		if q.IsPublic != nil {
			params.IsPublic = *q.IsPublic
		}
		if q.DefaultPriority != nil {
			params.DefaultPriority = *q.DefaultPriority
		}
		created, err := r.nc.CreateQueue(r.loc.Key, params)
		if err != nil {
			r.rep.fail(what, err)
			return
		}
		resetLookups()
		r.rep.ok("created queue %s (%s) in %s (id %s)", *q.Name, params.QueueType, r.label, created.ID)
		return
	}

	what := "queue " + *q.Queue
	found, err := resolveQueue(r.nc, r.loc.Key, *q.Queue)
	if err != nil {
		r.rep.fail(what, err)
		return
	}
	p := newProjectPatch()
	if q.Name != nil {
		p.set("name", *q.Name, "name → "+*q.Name)
	}
	if q.Description != nil {
		p.text("description", "description", *q.Description, *q.Description == "")
	}
	if q.QueueType != nil {
		p.set("queue_type", *q.QueueType, "type → "+*q.QueueType)
	}
	if q.IsPublic != nil {
		p.set("is_public", *q.IsPublic, fmt.Sprintf("public → %t", *q.IsPublic))
	}
	if q.DefaultPriority != nil {
		p.set("default_priority", *q.DefaultPriority, "default priority → "+*q.DefaultPriority)
	}
	if _, err := r.nc.UpdateQueue(r.loc.Key, found.ID, p.body); err != nil {
		r.rep.fail(what, err)
		return
	}
	resetLookups()
	r.rep.ok("queue %s in %s: %s", found.Label, r.label, p)
}
