package service

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// transitionKey names a transition the way the tests below list them.
func transitionKey(from, to, name string) string {
	return fmt.Sprintf("%s>%s:%s", from, to, name)
}

// TestSuperpowersWorkflow_Shape pins the seeded workflow's literal: its name,
// description and agent settings, its nine statuses in order and exactly its
// transitions, and that every action names one of the workflow's transitions.
func TestSuperpowersWorkflow_Shape(t *testing.T) {
	wf, actions := superpowersWorkflow()

	if wf.Name != "Superpowers Workflow" {
		t.Errorf("name = %q, want %q", wf.Name, "Superpowers Workflow")
	}
	if wf.Description == nil || *wf.Description != "One agent session takes an item from design to pull request." {
		t.Errorf("description = %v", wf.Description)
	}
	if wf.ProjectID != nil {
		t.Errorf("ProjectID = %v, want nil: the workflow is system-wide", wf.ProjectID)
	}
	if wf.ID == uuid.Nil {
		t.Error("the workflow has no ID: CreateWithActions needs the caller to set it")
	}
	if !wf.IsDefault || !wf.AgentMovesItems {
		t.Errorf("IsDefault = %v, AgentMovesItems = %v, want both true", wf.IsDefault, wf.AgentMovesItems)
	}
	if wf.MergedStatus == nil || *wf.MergedStatus != "done" {
		t.Errorf("MergedStatus = %v, want \"done\"", wf.MergedStatus)
	}

	type st struct{ name, display, category string }
	wantStatuses := []st{
		{"new", "New", model.CategoryTodo},
		{"backlog", "Backlog", model.CategoryTodo},
		{"open", "Open", model.CategoryTodo},
		{"design", "Design", model.CategoryInProgress},
		{"plan", "Plan", model.CategoryInProgress},
		{"execution", "Execution", model.CategoryInProgress},
		{"review", "Review", model.CategoryInProgress},
		{"done", "Done", model.CategoryDone},
		{"cancelled", "Cancelled", model.CategoryCancelled},
	}
	if len(wf.Statuses) != len(wantStatuses) {
		t.Fatalf("%d statuses, want %d", len(wf.Statuses), len(wantStatuses))
	}
	for i, want := range wantStatuses {
		got := wf.Statuses[i]
		if got.Position != i || got.Name != want.name || got.DisplayName != want.display || got.Category != want.category {
			t.Errorf("status %d = %d %q %q %q, want %d %q %q %q", i,
				got.Position, got.Name, got.DisplayName, got.Category, i, want.name, want.display, want.category)
		}
	}
	if err := validateStatusList(wf.Statuses); err != nil {
		t.Errorf("the statuses fail the workflow editor's own check: %v", err)
	}
	if err := checkMergedStatus(wf.MergedStatus, wf.Statuses); err != nil {
		t.Errorf("the merged status is not one of the statuses: %v", err)
	}

	var want []string
	add := func(name string, froms []string, to string) {
		for _, from := range froms {
			want = append(want, transitionKey(from, to, name))
		}
	}
	add("Defer", []string{"new"}, "backlog")
	add("Accept", []string{"new"}, "open")
	add("Prioritize", []string{"backlog"}, "open")
	add("Deprioritize", []string{"open"}, "backlog")
	add("Start Design", []string{"new", "backlog", "open"}, "design")
	add("Approve Design", []string{"design"}, "plan")
	add("Start Execution", []string{"plan"}, "execution")
	add("Submit for Review", []string{"execution"}, "review")
	add("Back to Design", []string{"plan", "execution", "review"}, "design")
	add("Back to Plan", []string{"execution", "review"}, "plan")
	add("Back to Execution", []string{"review"}, "execution")
	add("Merge", []string{"review"}, "done")
	add("Cancel", []string{"new", "backlog", "open", "design", "plan", "execution", "review"}, "cancelled")
	add("Reopen", []string{"done", "cancelled"}, "backlog")

	var got []string
	ids := map[uuid.UUID]bool{}
	pairs := map[string]bool{}
	statusNames := map[string]bool{}
	for _, s := range wf.Statuses {
		statusNames[s.Name] = true
	}
	for _, tr := range wf.Transitions {
		name := ""
		if tr.Name != nil {
			name = *tr.Name
		}
		got = append(got, transitionKey(tr.FromStatus, tr.ToStatus, name))
		if tr.ID == uuid.Nil || ids[tr.ID] {
			t.Errorf("transition %s>%s has a missing or repeated ID", tr.FromStatus, tr.ToStatus)
		}
		ids[tr.ID] = true
		pair := tr.FromStatus + ">" + tr.ToStatus
		if pairs[pair] {
			t.Errorf("transition %s appears twice", pair)
		}
		pairs[pair] = true
		if !statusNames[tr.FromStatus] || !statusNames[tr.ToStatus] {
			t.Errorf("transition %s names a status the workflow lacks", pair)
		}
	}
	slices.Sort(want)
	slices.Sort(got)
	if len(want) != 26 {
		t.Fatalf("the test's own table lists %d transitions, want 26", len(want))
	}
	if !slices.Equal(got, want) {
		t.Errorf("transitions differ\n got: %v\nwant: %v", got, want)
	}

	for i, a := range actions {
		if !ids[a.TransitionID] {
			t.Errorf("action %d names transition %s, which is not one of the workflow's", i, a.TransitionID)
		}
	}
}

// TestSuperpowersWorkflow_Actions pins the eight seeded actions: three start
// actions, four cancel-end actions and the end on review to done.
func TestSuperpowersWorkflow_Actions(t *testing.T) {
	wf, actions := superpowersWorkflow()

	byID := map[uuid.UUID]model.WorkflowTransition{}
	for _, tr := range wf.Transitions {
		byID[tr.ID] = tr
	}

	const startPrompt = "Moved from {{from_status}} to {{to_status}}."
	const cancelPrompt = "The item was cancelled. Commit any uncommitted work with a [{{display_id}}] message and push your branch. Post no comment."

	// Actions by their transition's from>to pair, in the order given.
	got := map[string][]model.TransitionAction{}
	for _, a := range actions {
		tr := byID[a.TransitionID]
		pair := tr.FromStatus + ">" + tr.ToStatus
		got[pair] = append(got[pair], a)
	}
	wantPairs := []string{
		"new>design", "backlog>design", "open>design",
		"design>cancelled", "plan>cancelled", "execution>cancelled", "review>cancelled",
		"review>done",
	}
	if len(actions) != len(wantPairs) {
		t.Fatalf("%d actions, want %d", len(actions), len(wantPairs))
	}
	for _, pair := range wantPairs {
		list := got[pair]
		if len(list) != 1 {
			t.Errorf("%s has %d actions, want 1", pair, len(list))
			continue
		}
		a := list[0]

		if a.ID == uuid.Nil {
			t.Errorf("%s: the action has no ID", pair)
		}
		if a.CreatedBy != nil || a.Agent != nil || a.AgentID != nil {
			t.Errorf("%s: CreatedBy, Agent and AgentID must be nil", pair)
		}
		if !a.Enabled || a.PostOutputAsComment || a.AllowHomeRepo {
			t.Errorf("%s: Enabled=%v PostOutputAsComment=%v AllowHomeRepo=%v, want true false false",
				pair, a.Enabled, a.PostOutputAsComment, a.AllowHomeRepo)
		}
		if a.Position != 0 {
			t.Errorf("%s: Position = %d, want 0 (the only action of its transition)", pair, a.Position)
		}
		if a.ContextFields == nil || len(a.ContextFields) != 0 {
			t.Errorf("%s: ContextFields = %#v, want an empty, non-nil slice (the column is NOT NULL)", pair, a.ContextFields)
		}

		switch {
		case strings.HasSuffix(pair, ">design"):
			if a.ActionType != model.TransitionActionStartSession || a.SessionPolicy != model.SessionPolicyNew {
				t.Errorf("%s: %s/%s, want start_session/new", pair, a.ActionType, a.SessionPolicy)
			}
			if a.SkillName == nil || *a.SkillName != "superpowers-workflow" {
				t.Errorf("%s: SkillName = %v, want superpowers-workflow", pair, a.SkillName)
			}
			if !a.ContinueBranch {
				t.Errorf("%s: ContinueBranch = false, want true", pair)
			}
			if a.Prompt == nil || *a.Prompt != startPrompt {
				t.Errorf("%s: Prompt = %v, want %q", pair, a.Prompt, startPrompt)
			}
		case strings.HasSuffix(pair, ">cancelled"):
			if a.ActionType != model.TransitionActionEndSession || a.SessionPolicy != model.SessionPolicyEnd {
				t.Errorf("%s: %s/%s, want end_session/end", pair, a.ActionType, a.SessionPolicy)
			}
			if a.SkillName != nil || a.ContinueBranch {
				t.Errorf("%s: SkillName = %v, ContinueBranch = %v, want none", pair, a.SkillName, a.ContinueBranch)
			}
			if a.Prompt == nil || *a.Prompt != cancelPrompt {
				t.Errorf("%s: Prompt = %v, want %q", pair, a.Prompt, cancelPrompt)
			}
		default: // review>done
			if a.ActionType != model.TransitionActionEndSession || a.SessionPolicy != model.SessionPolicyEnd {
				t.Errorf("%s: %s/%s, want end_session/end", pair, a.ActionType, a.SessionPolicy)
			}
			if a.SkillName != nil || a.ContinueBranch {
				t.Errorf("%s: SkillName = %v, ContinueBranch = %v, want none", pair, a.SkillName, a.ContinueBranch)
			}
			if a.Prompt != nil {
				t.Errorf("%s: Prompt = %q, want none", pair, *a.Prompt)
			}
		}
		if a.Prompt != nil {
			if _, err := parsePromptTemplate(*a.Prompt); err != nil {
				t.Errorf("%s: the prompt does not parse: %v", pair, err)
			}
		}
	}
}

// TestSuperpowersWorkflow_FreshIDs pins that each call returns new IDs, so a
// second workflow built from it never collides with the first.
func TestSuperpowersWorkflow_FreshIDs(t *testing.T) {
	if SuperpowersWorkflowName != "Superpowers Workflow" || SuperpowersWorkflowSkill != "superpowers-workflow" {
		t.Errorf("constants = %q, %q", SuperpowersWorkflowName, SuperpowersWorkflowSkill)
	}
	a, _ := superpowersWorkflow()
	b, _ := superpowersWorkflow()
	if a.ID == b.ID || a.Transitions[0].ID == b.Transitions[0].ID {
		t.Error("two calls share an ID")
	}
}

// TestSeedDefaultWorkflows_Superpowers pins that an empty store gets the
// third workflow through CreateWithActions with its eight actions, and that a
// second seed creates nothing.
func TestSeedDefaultWorkflows_Superpowers(t *testing.T) {
	svc, repo := newTestWorkflowService()
	ctx := context.Background()

	if err := svc.SeedDefaultWorkflows(ctx); err != nil {
		t.Fatal(err)
	}
	workflows, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, wf := range workflows {
		names = append(names, wf.Name)
	}
	if !slices.Equal(names, []string{"Superpowers Workflow", "Task Workflow", "Ticket Workflow"}) {
		t.Fatalf("seeded workflows = %v", names)
	}
	if repo.withCalls != 1 || len(repo.withActions) != 8 {
		t.Fatalf("CreateWithActions calls = %d with %d actions, want 1 with 8", repo.withCalls, len(repo.withActions))
	}
	sp := workflows[0]
	if sp.Name != SuperpowersWorkflowName {
		t.Fatalf("workflow 0 = %q", sp.Name)
	}
	stored, err := svc.GetByID(ctx, sp.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[uuid.UUID]bool{}
	for _, tr := range stored.Transitions {
		ids[tr.ID] = true
	}
	for _, a := range repo.withActions {
		if !ids[a.TransitionID] {
			t.Errorf("action %s names a transition the stored workflow lacks", a.ID)
		}
	}

	if err := svc.SeedDefaultWorkflows(ctx); err != nil {
		t.Fatalf("second seed: %v", err)
	}
	workflows, _ = svc.List(ctx)
	if len(workflows) != 3 || repo.withCalls != 1 || len(repo.withActions) != 8 {
		t.Errorf("second seed changed the store: %d workflows, %d calls, %d actions", len(workflows), repo.withCalls, len(repo.withActions))
	}
}

// TestSeedDefaultWorkflows_SuperpowersNeverRewrites pins that a restart
// after an admin removed one of the workflow's actions or transitions
// re-adds neither: the seed finds the workflow by name and stops.
func TestSeedDefaultWorkflows_SuperpowersNeverRewrites(t *testing.T) {
	svc, repo := newTestWorkflowService()
	ctx := context.Background()
	if err := svc.SeedDefaultWorkflows(ctx); err != nil {
		t.Fatal(err)
	}
	sp, err := repo.GetDefaultByName(ctx, SuperpowersWorkflowName)
	if err != nil {
		t.Fatal(err)
	}
	sp.Transitions = sp.Transitions[1:]
	before := len(sp.Transitions)

	if err := svc.SeedDefaultWorkflows(ctx); err != nil {
		t.Fatal(err)
	}
	after, _ := repo.GetDefaultByName(ctx, SuperpowersWorkflowName)
	if len(after.Transitions) != before || repo.withCalls != 1 {
		t.Errorf("transitions %d -> %d, CreateWithActions calls %d: the seed rewrote the workflow", before, len(after.Transitions), repo.withCalls)
	}
}

// TestSeedDefaultWorkflows_SuperpowersNameTaken pins that a system-wide
// workflow of that name which is not built in (any case) is left alone, with
// a warning, while Task and Ticket are still seeded.
func TestSeedDefaultWorkflows_SuperpowersNameTaken(t *testing.T) {
	svc, repo := newTestWorkflowService()
	var logs bytes.Buffer
	ctx := zerolog.New(&logs).WithContext(context.Background())

	custom := &model.Workflow{ID: uuid.New(), Name: "superpowers workflow", IsDefault: false}
	if err := repo.Create(ctx, custom); err != nil {
		t.Fatal(err)
	}

	if err := svc.SeedDefaultWorkflows(ctx); err != nil {
		t.Fatal(err)
	}

	workflows, _ := svc.List(ctx)
	var names []string
	for _, wf := range workflows {
		names = append(names, wf.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"Task Workflow", "Ticket Workflow", "superpowers workflow"}) {
		t.Errorf("workflows = %v, want Task, Ticket and the custom one only", names)
	}
	if repo.withCalls != 0 || len(repo.withActions) != 0 {
		t.Errorf("CreateWithActions ran %d times with %d actions", repo.withCalls, len(repo.withActions))
	}
	if got := repo.workflows[custom.ID]; got.IsDefault || len(got.Transitions) != 0 {
		t.Errorf("the custom workflow was changed: %+v", got)
	}
	out := logs.String()
	if !strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, "superpowers workflow") {
		t.Errorf("no warning naming the workflow was logged: %q", out)
	}
}

// superpowersSkillMigration is the migration that seeds the superpowers-workflow
// skill whose body names the workflow's statuses.
const superpowersSkillMigration = "../database/migrations/000115_seed_superpowers_workflow_skill.up.sql"

// TestSuperpowersWorkflowSkill_NamesOnlyTheWorkflowsStatuses pins that every
// status the seeded skill body tells a session to move to or work in is a
// status of superpowersWorkflow(), and that the body names all six it is known
// to (four stages, done and cancelled). The skill is seeded once by a migration,
// so a status renamed in the workflow leaves an installed body naming one that
// no longer exists unless this fails first.
func TestSuperpowersWorkflowSkill_NamesOnlyTheWorkflowsStatuses(t *testing.T) {
	raw, err := os.ReadFile(superpowersSkillMigration)
	if err != nil {
		t.Fatalf("reading %s: %v", superpowersSkillMigration, err)
	}
	const quote = "$superpowers_workflow_skill_body$"
	_, rest, ok := strings.Cut(string(raw), quote)
	if !ok {
		t.Fatalf("%s has no %s body", superpowersSkillMigration, quote)
	}
	body, _, ok := strings.Cut(rest, quote)
	if !ok {
		t.Fatalf("%s: the body is not closed by %s", superpowersSkillMigration, quote)
	}

	// A stage heading "## Design (status: design)", an instruction "move the item
	// to plan" and a prohibition "Never move it to cancelled" each name a status.
	named := map[string]bool{}
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`\(status: ([a-z_]+)\)`),
		regexp.MustCompile(`[Mm]ove (?:the item|it)(?: back)? to ([a-z_]+)`),
	} {
		for _, m := range re.FindAllStringSubmatch(body, -1) {
			if m[1] == "that" { // "move the item back to that stage" names no status
				continue
			}
			named[m[1]] = true
		}
	}

	wf, _ := superpowersWorkflow()
	have := map[string]bool{}
	for _, st := range wf.Statuses {
		have[st.Name] = true
	}
	for name := range named {
		if !have[name] {
			t.Errorf("the skill body names the status %q, which superpowersWorkflow() lacks", name)
		}
	}

	// Guard the matching itself: a body whose phrasing stopped matching would
	// pass the loop above with nothing in it.
	want := []string{"cancelled", "design", "done", "execution", "plan", "review"}
	got := make([]string, 0, len(named))
	for name := range named {
		got = append(got, name)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("the statuses found in the skill body = %v, want %v", got, want)
	}
}
