# Assistant `@` Tags Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Typing `@` in the assistant chat opens an inline search of work items, projects, namespaces, milestones, repositories and repository memories. A picked tag sends that entity's summary to the assistant as context on that turn.

**Architecture:**
- **API:**
  - A new `AssistantTagService` searches tags (`GET /api/v1/assistant/tags`) and resolves the tag refs a message carries into a capped `[Weaver tagged context]` block.
  - `AssistantService.Send` joins that block between the page preamble and the user's text, and stores the resolved tags with the message.
  - A new `AssistantTagRepository` holds the tag queries. Repositories, memories, projects and milestones come from existing services and repositories behind narrow interfaces.
- **Web:**
  - `AssistantInput` keeps a list of picked tags beside its textarea, shows the counted ones as chips, and passes them to `onSend`.
  - The panel threads them to the API, to the optimistic message and to Retry.
  - The transcript renders stored tag labels as links.

**Tech Stack:**
- API: Go 1.x with chi, database/sql on Postgres, zerolog.
- Web: React and TypeScript, TanStack Query, react-i18next, lucide-react, Vitest with no DOM.
- E2E: Playwright, with the assistant stub runner.

**Spec:** `docs/superpowers/specs/2026-12-08-assistant-at-tags-design.md`

## Global Constraints

- Prefix every commit message with `[ADEVT-22]`, and never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Stage by path (`git add <paths>`), never `git add -A`, `git add .` or `git commit -a`.
- **Toolchain:** mise is not installed on this machine, so run Go, npm and make through `nix develop -c …`.
- **Builds and tests go through loom's queue, in the foreground:** `loom job run -d "<what>" -- <cmd>`. Never background a test job.
- **Go rules:**
  - Dependencies point `handler → service → repository`, and `service` declares the interfaces it consumes.
  - Wrap every returned error with `fmt.Errorf("…: %w", err)`.
  - Log with `log.Ctx(ctx)`.
  - Return user-facing validation errors as `model.NewKeyedError(model.ErrValidation, "<key>", "<english>", params)`.
  - Filter every soft-deletable table with `deleted_at IS NULL`. On the right side of a `LEFT JOIN`, put that filter in `ON`.
- **Error keys (stable snake_case):** `assistant_tag_invalid`, `assistant_tag_unavailable` (param `tag`), `assistant_tags_too_many` (param `max` = `"10"`).
- **Limits, verbatim from the spec:**
  - 10 tags per message
  - whole tag block ≤ 32 KiB (`32 << 10` bytes)
  - work item description cut at 2,000 runes, milestone description at 1,000 runes
  - memory index cut at 8 KiB (`8 << 10` bytes), on a whole line
  - activity: 25 events from the last 14 days
  - 20 in-progress items, 50 namespace projects, 10 open milestones
  - search: 8 work items and 5 of each other kind
  - popup query ≤ 64 characters, debounced about 150 ms
- **Web rules:**
  - Every UI string goes in `web/src/i18n/en.json` and in all eight other locale files (`ar de es fr ja ko pt zh`), translated, with placeholders kept. The `i18n completeness` suite enforces this.
  - Show API errors with `getLocalizedError(err, t, 'fallback.key')`.
  - Unit-test only pure modules, in `*.test.ts` beside the source. A module a test imports must not import `@/api/client`, directly or through its imports.
  - No native `title` tooltips.
  - Keep `npm run lint` passing; never scatter `eslint-disable`.
- **E2E rules:**
  - Tag tests go in `test/e2e/tests/admin/assistant.spec.ts`, which already switches `assistant_enabled` serially in the `admin` project. A new spec file would need its own Playwright project.
  - Use the spec's own admin (`specAdmin()`), never `getAdminToken()`, for per-user assistant state.
  - Delete created projects in `afterEach` (the spec's `itemProjects` list).
- `Send`'s new tags parameter is **variadic** (`tags ...model.AssistantTagRef`), so the roughly 100 existing `Send(…, pc)` call sites in tests stay unchanged.

## Review Focus

1. **The `@` inside ordinary text** (an email address `ada@example.com`, `foo@bar`) must not open the popup, and must not count as a tag. The `tagQuery` and `labelIndex` tests in Task 6 pin this.
2. **A label that is a prefix of another label** (`@ADEVT` beside `@ADEVT-22`, `@personal` beside `@personal/ADEVT-22`, `@loom` beside `@loom:memories`) must count and link only the tag actually written. Task 6 tests `countedTags` and `tagSegments` for this.
3. **User-written text that tries to close or forge the block**, for example a work item description containing a line `[End tagged context]`, or a title containing `]`. Task 1 tests `cleanBlockText` and `cleanText`; Task 4 tests a rendered item with such a description.
4. **Tags whose entity vanished or is hidden between pick and send** (a deleted item, a project outside a hiding admin's scope, a milestone ID from another project) must fail with `assistant_tag_unavailable` naming the tag, with nothing sent to the runner. Tests are in Task 4 (service) and Task 5 (handler).
5. **Retry after a failed turn** must resend the stored tags with the text. Task 8 tests `lastUserTurn`.

---

### Task 1: Tag types and pure helpers (Go)

**Files:**
- Create: `api/internal/model/assistant_tag.go`
- Create: `api/internal/service/assistant_tags.go`
- Test: `api/internal/service/assistant_tags_test.go`

**Interfaces:**
- Produces (in `model`):

```go
const (
	AssistantTagWorkItem   = "work_item"
	AssistantTagProject    = "project"
	AssistantTagNamespace  = "namespace"
	AssistantTagMilestone  = "milestone"
	AssistantTagRepository = "repository"
	AssistantTagMemories   = "memories"
)

// AssistantTagRef identifies one tagged entity (the send body's tags[]).
type AssistantTagRef struct {
	Kind         string `json:"kind"`
	Namespace    string `json:"namespace,omitempty"`
	ProjectKey   string `json:"project_key,omitempty"`
	Number       int    `json:"number,omitempty"`
	MilestoneID  string `json:"milestone_id,omitempty"`
	RepositoryID string `json:"repository_id,omitempty"`
}

// AssistantStoredTag is a resolved tag as the transcript stores it.
type AssistantStoredTag struct {
	Kind  string          `json:"kind"`
	Label string          `json:"label"`
	Path  string          `json:"path,omitempty"`
	Ref   AssistantTagRef `json:"ref"`
}

// AssistantTagResult is one row of the @ popup.
type AssistantTagResult struct {
	Kind     string          `json:"kind"`
	Label    string          `json:"label"`
	Title    string          `json:"title"`
	Subtitle string          `json:"subtitle,omitempty"`
	Path     string          `json:"path,omitempty"`
	Ref      AssistantTagRef `json:"ref"`
}

// AssistantTagContext is the chat's namespace and project; it ranks search
// results and picks a repository's link.
type AssistantTagContext struct {
	Namespace  string
	ProjectKey string
}
```

- Produces (in `service`, unexported, used by Tasks 3–5):

```go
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
	tagBlockStart             = "[Weaver tagged context: entities the user tagged in this message]"
	tagBlockEnd               = "[End tagged context]"
)

func validateTagRefs(refs []model.AssistantTagRef) ([]model.AssistantTagRef, error)
func tagFallbackLabel(ref model.AssistantTagRef) string
func itemLabel(ns, key string, n int, qualify bool) string
func projectLabel(ns, key string, qualify bool) string
func namespaceLabel(slug string) string
func milestoneLabel(ns, key, name string, qualify bool) string
func repoLabel(ns, name string, qualify bool) string
func memoriesLabel(ns, name string, qualify bool) string
func itemPath(ns, key string, n int) string
func projectPath(ns, key string) string
func namespacePath(slug string) string
func milestonePath(ns, key string, id uuid.UUID) string
func repoPath(ns, key string, repoID uuid.UUID) string
func memoriesPath(ns, key string, repoID uuid.UUID) string
func escapeLike(s string) string
func cleanBlockText(s string, max int) (string, bool)
type tagSection struct{ full, short string }
func assembleTagBlock(sections []tagSection) string
func errTagUnavailable(label string) error
```

- [ ] **Step 1: Write the failing tests** in `assistant_tags_test.go`:

```go
func TestValidateTagRefs(t *testing.T) {
	item := model.AssistantTagRef{Kind: "work_item", Namespace: "personal", ProjectKey: "ADEVT", Number: 22}
	got, err := validateTagRefs([]model.AssistantTagRef{item, item})
	if err != nil || len(got) != 1 { t.Fatalf("dedupe: %v %v", got, err) }
	eleven := make([]model.AssistantTagRef, 11)
	for i := range eleven { eleven[i] = model.AssistantTagRef{Kind: "work_item", Namespace: "personal", ProjectKey: "ADEVT", Number: i + 1} }
	if _, err := validateTagRefs(eleven); errKey(err) != "assistant_tags_too_many" { t.Fatalf("eleven: %v", err) }
	for name, bad := range map[string]model.AssistantTagRef{
		"unknown kind":      {Kind: "queue"},
		"item no number":    {Kind: "work_item", Namespace: "personal", ProjectKey: "ADEVT"},
		"item bad key":      {Kind: "work_item", Namespace: "personal", ProjectKey: "AD EVT", Number: 1},
		"project no ns":     {Kind: "project", ProjectKey: "ADEVT"},
		"namespace bad":     {Kind: "namespace", Namespace: "a/b"},
		"milestone bad id":  {Kind: "milestone", Namespace: "personal", ProjectKey: "ADEVT", MilestoneID: "#"},
		"repository bad id": {Kind: "repository", RepositoryID: "nope"},
		"memories no id":    {Kind: "memories"},
	} {
		if _, err := validateTagRefs([]model.AssistantTagRef{bad}); errKey(err) != "assistant_tag_invalid" { t.Errorf("%s: %v", name, err) }
	}
}

func TestTagLabelsAndPaths(t *testing.T) {
	id := uuid.MustParse("0193f3c2-0000-7000-8000-000000000001")
	cases := map[string]string{
		itemLabel("personal", "ADEVT", 22, false):          "@ADEVT-22",
		itemLabel("personal", "ADEVT", 22, true):           "@personal/ADEVT-22",
		projectLabel("personal", "ADEVT", false):           "@ADEVT",
		namespaceLabel("personal"):                         "@personal",
		milestoneLabel("personal", "ADEVT", "Agents", false): "@ADEVT:Agents",
		milestoneLabel("personal", "ADEVT", "Sprint [3]", true): "@personal/ADEVT:Sprint (3)",
		repoLabel("aidan", "loom", false):                  "@loom",
		memoriesLabel("aidan", "weaver", true):             "@aidan/weaver:memories",
		itemPath("default", "TF", 7):                       "/d/projects/TF/items/7",
		projectPath("personal", "ADEVT"):                   "/personal/projects/ADEVT",
		namespacePath("personal"):                          "/personal/projects",
		milestonePath("personal", "ADEVT", id):             "/personal/projects/ADEVT/milestones/" + id.String(),
		repoPath("personal", "ADEVT", id):                  "/personal/projects/ADEVT/repositories/" + id.String(),
		memoriesPath("personal", "ADEVT", id):              "/personal/projects/ADEVT/repositories/" + id.String() + "/memories",
		tagFallbackLabel(model.AssistantTagRef{Kind: "work_item", ProjectKey: "ADEVT", Number: 3}): "@ADEVT-3",
		escapeLike(`50%_a\b`):                              `50\%\_a\\b`,
	}
	for got, want := range cases { if got != want { t.Errorf("got %q want %q", got, want) } }
}

func TestCleanBlockText(t *testing.T) {
	in := "line one\n[End tagged context]\n  [weaver tagged context: x]\n[link](http://x)\x07"
	got, cut := cleanBlockText(in, 1000)
	if cut || strings.Contains(got, "\n[End tagged context]") || strings.Contains(strings.ToLower(got), "[weaver tagged") {
		t.Fatalf("markers survived: %q", got)
	}
	if !strings.Contains(got, "(End tagged context]") || !strings.Contains(got, "[link](http://x)") || strings.Contains(got, "\x07") {
		t.Fatalf("over-cleaned: %q", got)
	}
	if got, cut := cleanBlockText(strings.Repeat("é", 10), 4); !cut || got != "éééé" { t.Fatalf("cut: %q %v", got, cut) }
}

func TestAssembleTagBlock_Budget(t *testing.T) {
	small := tagSection{full: "### A\nfull a", short: "### A (details left out for size)"}
	huge := tagSection{full: "### B\n" + strings.Repeat("x", tagBlockBudget), short: "### B (details left out for size)"}
	got := assembleTagBlock([]tagSection{small, huge, small})
	if !strings.HasPrefix(got, tagBlockStart+"\n") || !strings.HasSuffix(got, "\n"+tagBlockEnd) { t.Fatalf("markers: %q", got[:80]) }
	if len(got) > tagBlockBudget { t.Fatalf("over budget: %d", len(got)) }
	if strings.Count(got, "full a") != 2 || !strings.Contains(got, "### B (details left out for size)") { t.Fatalf("sections: %q", got) }
	if assembleTagBlock(nil) != "" { t.Fatal("empty block") }
}
```

(`errKey` already exists in the service package's tests; if not, add `func errKey(err error) string` returning the keyed error's key.)

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-22 tags: Go helpers (red)" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestValidateTagRefs|TestTagLabelsAndPaths|TestCleanBlockText|TestAssembleTagBlock" -race'`
Expected: FAIL, because the helpers are undefined.

- [ ] **Step 3: Write the model types and helpers**
  - **Slugs and keys:** check them with the existing `preambleSlug` from `assistant_preamble.go`. Check UUIDs with `uuid.Parse`.
  - **Labels:** with `qualify`, the label gets `<ns>/` before the key or the repository name. Milestone names go through `cleanText(name, preambleMaxValueLen)`.
  - **Paths:** built from `weburl.Segment`, for example `"/" + weburl.Segment(ns) + "/projects/" + key + …`.
  - **`cleanBlockText`:**
    - Drop every control character except `\n` and `\t`.
    - Cut to `max` runes, reporting whether it cut.
    - On each line whose trimmed text starts, case-insensitively, with `[weaver ` or `[end `, replace that leading `[` with `(`.
  - **`assembleTagBlock`:** returns `""` for no sections. Otherwise it returns `tagBlockStart + "\n" + sections joined by "\n" + "\n" + tagBlockEnd`. Add each section's `full`, or its `short` when `full` would push the total past `tagBlockBudget`.
  - **`tagFallbackLabel(ref)`** is the label used when the entity can't be resolved, and is never qualified:
    - `work_item` → `@KEY-N`
    - `project` → `@KEY`
    - `namespace` → `@slug`
    - `milestone` → `@KEY:milestone`
    - `repository` → `@repository`
    - `memories` → `@repository:memories`
  - **`errTagUnavailable(label)`:** `model.NewKeyedError(model.ErrValidation, "assistant_tag_unavailable", label+" can't be found, or you can't see it", map[string]string{"tag": label})`.
  - **`validateTagRefs`:**
    - It collapses exact duplicates, keeping first-seen order.
    - More than 10 after collapsing gives `assistant_tags_too_many` with param `max`=`"10"`.
    - A shape failure gives `assistant_tag_invalid`. The required fields per kind are in spec §1. The number must be > 0.

- [ ] **Step 4: Run the tests and see them pass**

Run: the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/model/assistant_tag.go api/internal/service/assistant_tags.go api/internal/service/assistant_tags_test.go
git commit -m "[ADEVT-22] Assistant tags: ref types, labels, paths, block assembly"
```

---

### Task 2: Tag queries (repository)

**Files:**
- Modify: `api/internal/model/assistant_tag.go` (row types)
- Create: `api/internal/repository/assistant_tag.go`
- Test: `api/internal/repository/assistant_tag_test.go`

**Interfaces:**
- Produces (in `model`):

```go
type TagItemSearch struct {
	ProjectIDs     []uuid.UUID
	Query          string    // raw, trimmed; "" lists the most recently updated
	Pattern        string    // escapeLike(Query)
	ContextProject uuid.UUID // uuid.Nil when none
	Limit          int
}
type TagItemHit struct {
	ProjectID uuid.UUID
	Number    int
	Title     string
	Status    string
}
type TagMilestoneHit struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Name      string
	Status    string
	DueDate   *time.Time
}
type TagWorkItemDetail struct {
	Title, Type, Status, StatusCategory, Priority string
	AssigneeName, MilestoneName                   *string
	Labels                                        []string
	DueDate                                       *time.Time
	Description                                   *string
}
type TagItemLine struct {
	Number       int
	Title        string
	AssigneeName *string
}
type TagActivity struct {
	At                           time.Time
	Actor                        string
	ItemNumber                   int
	EventType                    string
	FieldName, OldValue, NewValue *string
}
```

- Produces (in `repository`): `NewAssistantTagRepository(db *sql.DB) *AssistantTagRepository`, with these methods:

```go
func (r *AssistantTagRepository) SearchWorkItems(ctx context.Context, s model.TagItemSearch) ([]model.TagItemHit, error)
func (r *AssistantTagRepository) SearchMilestones(ctx context.Context, projectIDs []uuid.UUID, query, pattern string, contextProject uuid.UUID, limit int) ([]model.TagMilestoneHit, error)
func (r *AssistantTagRepository) WorkItemDetail(ctx context.Context, projectID uuid.UUID, number int) (*model.TagWorkItemDetail, error) // model.ErrNotFound when absent or deleted
func (r *AssistantTagRepository) CategoryCounts(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]map[string]int, error)
func (r *AssistantTagRepository) InProgressItems(ctx context.Context, projectID uuid.UUID, limit int) ([]model.TagItemLine, error)
func (r *AssistantTagRepository) ProjectActivity(ctx context.Context, projectID uuid.UUID, since time.Time, limit int) ([]model.TagActivity, error)
func (r *AssistantTagRepository) MemoryFileCounts(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID]int, error)
```

The queries are package-level consts named `tagSearchItemsQuery`, `tagSearchMilestonesQuery`, `tagWorkItemDetailQuery`, `tagCategoryCountsQuery`, `tagInProgressQuery`, `tagActivityQuery` and `tagMemoryCountsQuery`. No Go test here reaches Postgres, which is the package's existing convention (`assistant_test.go`). The tests pin each query's shape, and the E2E spec in Task 9 proves the queries against Postgres.

- [ ] **Step 1: Write the failing shape tests**, one per query, in the style of `TestListOpenItemConversationsQuery_Shape`:

```go
func TestTagSearchItemsQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"wi.deleted_at IS NULL", "wi.project_id = ANY($1)",
		"(p.key || '-' || wi.item_number::text) ILIKE $3 || '%' ESCAPE '\\'",
		"wi.title ILIKE $3 || '%' ESCAPE '\\'", "wi.title ILIKE '% ' || $3 || '%' ESCAPE '\\'",
		"wi.project_id = $4 AND wi.item_number::text LIKE $3 || '%'",
		"ORDER BY lower(p.key || '-' || wi.item_number::text) = lower($2) DESC, wi.project_id = $4 DESC, wi.updated_at DESC",
		"LIMIT $5",
	} { if !strings.Contains(tagSearchItemsQuery, want) { t.Errorf("lacks %q", want) } }
}
```

The other six pin these strings:
- **`tagSearchMilestonesQuery`:**
  - `m.project_id = ANY($1)`
  - `m.name ILIKE $3 || '%' ESCAPE '\'`
  - `m.name ILIKE '% ' || $3 || '%' ESCAPE '\'`
  - `ORDER BY lower(m.name) = lower($2) DESC, m.project_id = $4 DESC, m.status = 'open' DESC, m.due_date ASC NULLS LAST`
  - `LIMIT $5`
- **`tagWorkItemDetailQuery`:**
  - `wi.project_id = $1 AND wi.item_number = $2 AND wi.deleted_at IS NULL`
  - `LEFT JOIN work_item_categories c ON c.work_item_id = wi.id`
  - `LEFT JOIN users u ON u.id = wi.assignee_id`
  - `LEFT JOIN milestones m ON m.id = wi.milestone_id`
- **`tagCategoryCountsQuery`:**
  - `FROM work_item_categories c`
  - `c.project_id = ANY($1)`
  - `GROUP BY c.project_id, c.category`
- **`tagInProgressQuery`:**
  - `c.category = 'in_progress'`
  - `wi.deleted_at IS NULL`
  - `ORDER BY wi.updated_at DESC`
  - `LIMIT $2`
- **`tagActivityQuery`:**
  - `JOIN work_items wi ON wi.id = e.work_item_id`
  - `wi.project_id = $1`
  - `wi.deleted_at IS NULL`
  - `e.created_at >= $2`
  - `LEFT JOIN users u ON u.id = e.actor_id`
  - `ORDER BY e.created_at DESC`
  - `LIMIT $3`
- **`tagMemoryCountsQuery`:**
  - `FROM memory_files f`
  - `f.source_repository_id = ANY($1)`
  - `f.deleted_at IS NULL`
  - `f.current_version_id IS NOT NULL`
  - `GROUP BY f.source_repository_id`

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-22 tags: repo queries (red)" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run "TestTag.*Query_Shape" -race'`
Expected: FAIL, because the consts are undefined.

- [ ] **Step 3: Write the queries and methods**
  - **Parameters:**
    - `SearchWorkItems`: `$1` `pq.Array(ProjectIDs)`, `$2` `Query`, `$3` `Pattern`, `$4` `ContextProject`, `$5` `Limit`.
    - `SearchMilestones`: `$1` the project IDs, `$2` `query`, `$3` `pattern`, `$4` `contextProject`, `$5` `limit`.
  - **An empty `Query` lists all:** the match clause is `($2 = '' OR …)`.
  - **Activity's actor:** `COALESCE(CASE WHEN e.actor_type = 'system_key' THEN e.metadata->>'key_name' END, u.display_name, '')`.
  - **Labels** scan with `pq.Array`.
  - **`WorkItemDetail`:** `sql.ErrNoRows` becomes `model.ErrNotFound`.
  - **Errors:** wrap every one, for example `fmt.Errorf("searching tag work items: %w", err)`.

- [ ] **Step 4: Run the tests and see them pass**

Run: the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/model/assistant_tag.go api/internal/repository/assistant_tag.go api/internal/repository/assistant_tag_test.go
git commit -m "[ADEVT-22] Assistant tags: search, detail, counts and activity queries"
```

---

### Task 3: Tag search (service)

**Files:**
- Create: `api/internal/service/assistant_tags_search.go`
- Modify: `api/internal/service/assistant_tags.go` (deps, constructor, `visibleRepos`)
- Test: `api/internal/service/assistant_tags_search_test.go`

**Interfaces:**
- Consumes:
  - Task 1's labels, paths, `escapeLike` and limits
  - Task 2's row types
  - existing signatures: `ProjectService.ResolveScope(ctx, info, model.ScopeQuery) (*model.ProjectScope, error)`, `NamespaceService.ListUserNamespaces(ctx, info) ([]model.Namespace, error)`, and `SourceRepoService.ListAcross(ctx, info, scope, namespaceFilter []string, includeCatalog bool, cursor *uuid.UUID, limit int) ([]model.ScopedSourceRepo, bool, error)`
- Produces:

```go
type AssistantTagStore interface { /* the seven methods of Task 2, same signatures */ }
type AssistantTagScope interface { ResolveScope(ctx context.Context, info *model.AuthInfo, q model.ScopeQuery) (*model.ProjectScope, error) }
type AssistantTagNamespaces interface { ListUserNamespaces(ctx context.Context, info *model.AuthInfo) ([]model.Namespace, error) }
type AssistantTagRepos interface { ListAcross(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope, namespaceFilter []string, includeCatalog bool, cursor *uuid.UUID, limit int) ([]model.ScopedSourceRepo, bool, error) }
type AssistantTagMemories interface { List(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, includeDeleted bool) (*MemorySet, error) }
type AssistantTagProjects interface { GetByID(ctx context.Context, id uuid.UUID) (*model.Project, error) }
type AssistantTagProjectRepos interface { ListByProject(ctx context.Context, projectID uuid.UUID) ([]model.SourceRepo, error) }
type AssistantTagMilestones interface {
	GetByIDWithProgress(ctx context.Context, id uuid.UUID) (*model.MilestoneWithProgress, error)
	ListWithProgress(ctx context.Context, projectID uuid.UUID) ([]model.MilestoneWithProgress, error)
}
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
func NewAssistantTagService(d AssistantTagDeps) *AssistantTagService
func (s *AssistantTagService) Search(ctx context.Context, info *model.AuthInfo, q string, c model.AssistantTagContext) ([]model.AssistantTagResult, error)
func (s *AssistantTagService) visibleRepos(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope) ([]model.ScopedSourceRepo, error)
```

- [ ] **Step 1: Write the failing tests** with in-package fakes of the eight interfaces. The fixture scope holds:
  - projects `personal/ADEVT` ("Agent dev", the context project), `acme/ADEVT` ("Acme dev") and `personal/WEB` ("Website")
  - namespaces `personal` and `acme`
  - repositories `aidan/loom`, which has 3 memory files and is linked to personal/ADEVT, and `aidan/weaver`, which has none

```go
func TestAssistantTagSearch_ItemsQualifiedAndRanked(t *testing.T) // store returns hits in personal/ADEVT #22 and acme/ADEVT #5 for q "ADEVT-": labels "@personal/ADEVT-22" and "@acme/ADEVT-5" (key ambiguous), the store got Pattern "ADEVT-", ContextProject = personal/ADEVT's ID, Limit 8; Path "/personal/projects/ADEVT/items/22"; Subtitle contains the status
func TestAssistantTagSearch_EmptyQueryUsesContext(t *testing.T) // q "": results are the context project's recent items (store got ProjectIDs = [ctx project]), then project "@personal/ADEVT", then namespace "@personal"; no milestones or repositories
func TestAssistantTagSearch_ProjectsNamespacesPrefix(t *testing.T) // q "we": project WEB ("@WEB", unqualified) and repository "@weaver" are returned; namespaces don't match; q "Acme" matches project "Acme dev" by name word and namespace "acme"
func TestAssistantTagSearch_RepositoriesAndMemories(t *testing.T) // q "lo": "@loom" then "@loom:memories" (count 3, Subtitle "3 files"), path through the linked context project; q "weav": "@weaver" alone (0 memory files: no memories row)
func TestAssistantTagSearch_QueryCut(t *testing.T) // a 100-rune query reaches the store as its first 64 runes
func TestAssistantTagSearch_ScopeErrorWrapped(t *testing.T) // ResolveScope fails → Search returns an error wrapping it
```

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-22 tags: search (red)" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestAssistantTagSearch" -race'`
Expected: FAIL, because `NewAssistantTagService` is undefined.

- [ ] **Step 3: Write `Search`, following spec §2**
  - **Query:** trim it and cut it to 64 runes.
  - **Scope:** call `ResolveScope` with an empty `model.ScopeQuery{}`. The context project is the scope project whose `NamespaceSlug` equals `c.Namespace` and whose `ProjectKey` equals `c.ProjectKey`, compared case-insensitively.
  - **Qualifying:** a label is qualified when its project key, compared case-insensitively, belongs to more than one scope project, or when its repository name belongs to more than one visible repository.
  - **Work items:**
    - Call `Store.SearchWorkItems` with limit 8.
    - With an empty query and a context project, `ProjectIDs` is just that project.
    - Title: the item title. Subtitle: `"<ns> · <status>"`.
  - **Projects** (in-memory filter over the scope):
    - Match a key prefix or the start of a name word.
    - Order: an exact key match first, then the context project, then namespace slug and key. Keep 5.
    - Title: the project name. Subtitle: the namespace name.
    - Empty query: only the context project.
  - **Namespaces** (in-memory over `ListUserNamespaces`):
    - Match a slug prefix or the start of a display-name word.
    - Order: an exact slug first, then the context namespace, then slug. Keep 5.
    - Title: the display name.
    - Empty query: only the context namespace.
  - **Milestones:** call `Store.SearchMilestones` with limit 5. Subtitle: `"<KEY> · <status>"`, plus `" · due YYYY-MM-DD"` when it has a due date. An empty query returns none.
  - **Repositories:**
    - Filter `visibleRepos` by a `Name` or `FullName` prefix.
    - Order: an exact name first, then repositories linked to the context project, then name. Keep 5.
    - After each repository row comes its memories row (title `"Memories of <name>"`, subtitle `"<n> files"`), but only when `MemoryFileCounts` gives n > 0.
    - An empty query returns none.
  - **Order of kinds in the result:** work items, projects, milestones, namespaces, then repositories with their memories rows.
  - **`visibleRepos`:** pages `ListAcross(ctx, info, scope, nil, true, cursor, 100)` while `hasMore` holds, up to 10 pages. The cursor is the last row's `Repo.ID`.
  - **A repository's path:** goes through the context project when it is in `LinkedProjectIDs`, otherwise through the first linked scope project ordered by namespace slug and then key. With none, the path is `""`.

- [ ] **Step 4: Run the tests and see them pass**

Run: the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/assistant_tags.go api/internal/service/assistant_tags_search.go api/internal/service/assistant_tags_search_test.go
git commit -m "[ADEVT-22] Assistant tags: prefix search across six kinds"
```

---

### Task 4: Tag resolution and the context block (service)

**Files:**
- Create: `api/internal/service/assistant_tags_render.go`
- Test: `api/internal/service/assistant_tags_render_test.go`

**Interfaces:**
- Consumes: Tasks 1–3 (fakes from Task 3's test file are reusable in the same package).
- Produces:

```go
func (s *AssistantTagService) Render(ctx context.Context, info *model.AuthInfo, refs []model.AssistantTagRef, c model.AssistantTagContext) (string, []model.AssistantStoredTag, error)
func activityLine(a model.TagActivity, projectKey string) string
```

**The section format.** Tests assert these lines. Values that people wrote go through `cleanText` on single-line fields and `cleanBlockText` on multi-line ones. Times are UTC: `2006-01-02 15:04 UTC` for activity, `2006-01-02` for dates.

```
### Work item ADEVT-22: <title>
Link: <base>/personal/projects/ADEVT/items/22
Namespace: personal · Project: ADEVT
Type: <type> · Status: <status> (<category>) · Priority: <priority>
Assignee: <name|unassigned> · Milestone: <name|none> · Labels: <a, b|none> · Due: <date|none>
Description:
<description, or "(none)">[\n(description cut at 2000 characters)]

### Project ADEVT: <name>
Link: <base>/personal/projects/ADEVT
Namespace: personal
Description: <first 2000 runes | (none)>
Repositories: <name, name | none>
Items by status category: to do N · in progress N · done N · cancelled N
In progress:
- ADEVT-22 <title> (<assignee|unassigned>)        (or "In progress: none")
Open milestones:
- <name> · due <date|none> · <closed>/<total> done (or "Open milestones: none")
Recent activity (last 14 days, newest first):
- <time> · <actor|someone> · ADEVT-22 · <phrase>  (or "Recent activity (last 14 days): none")

### Namespace personal: <display name>
Link: <base>/personal/projects
Projects:
- ADEVT <name> · to do N · in progress N

### Milestone ADEVT:<name>
Link: <base>/personal/projects/ADEVT/milestones/<id>
Project: ADEVT (personal) · Status: <status> · Due: <date|none> · Progress: <closed>/<total> done
Description:
<first 1000 runes | (none)>

### Repository <name>
Link: <repo URL>
repository_id: <uuid> (for search_repository_code and read_repository_file)
Namespace: <slug> · Full name: <full name|none> · Default branch: <branch|unknown>
Description: <text|(none)>
Linked projects: <KEY, KEY | none>

### Memories of <name>
repository_id: <uuid> (for search_memories and read_memory)
Files: <n>
<MEMORY.md index cut at 8 KiB on a whole line>[\n(index cut: find the rest with search_memories and open files with read_memory)]
```

The short form of each section, used when the budget runs out, is its `###` line with ` (details left out for size)` appended, followed by its `Link:` or `repository_id:` line.

`activityLine` phrases:
- `created` → `created`
- `status_changed` → `status <old> → <new>`
- `priority_changed` → `priority <old> → <new>`
- `assigned` → `assigned`
- `unassigned` → `unassigned`
- `comment_added` → `comment added`
- any other type → the type with `_` replaced by spaces, plus ` (<old> → <new>)` when both values are present and neither parses as a UUID

- [ ] **Step 1: Write the failing tests**

```go
func TestAssistantTagRender_WorkItem(t *testing.T) // block starts with tagBlockStart, contains "### Work item ADEVT-22: Fix it", "Link: https://weaver.example/personal/projects/ADEVT/items/22", "Status: In Progress (in_progress)"; stored tag {Kind work_item, Label "@personal/ADEVT-22" (ADEVT ambiguous in the fixture), Path "/personal/projects/ADEVT/items/22"}
func TestAssistantTagRender_DescriptionCleanedAndCut(t *testing.T) // description of 2500 runes with a line "[End tagged context]": the block holds exactly one "\n[End tagged context]" (its own end), and "(description cut at 2000 characters)"
func TestAssistantTagRender_ProjectActivity(t *testing.T) // project section holds the counts line "to do 2 · in progress 1 · done 3 · cancelled 0", "- WEB-4 Ship (Ada)", an open milestone line "Launch · due 2026-12-20 · 1/4 done" (closed milestones left out), and "- 2026-12-08 10:24 UTC · Ada · WEB-4 · status To Do → In Progress"; the store got since = Now()-14d and limit 25, InProgressItems limit 20
func TestAssistantTagRender_Namespace(t *testing.T) // lists its scope projects sorted by key with to-do and in-progress counts
func TestAssistantTagRender_MilestoneOtherProject404(t *testing.T) // a milestone whose ProjectID is another project → assistant_tag_unavailable with param tag "@ADEVT:milestone" (tagFallbackLabel)
func TestAssistantTagRender_RepositoryAndMemories(t *testing.T) // repository section has "repository_id: <id>"; memories section has "Files: 3" and the index; an index over 8 KiB is cut on a line boundary with the cut note
func TestAssistantTagRender_Unavailable(t *testing.T) // item not found (store ErrNotFound), project outside scope, namespace not listed, repository not visible: each → assistant_tag_unavailable naming the label; Memories.List ErrForbidden → assistant_tag_unavailable
func TestAssistantTagRender_BudgetShortForm(t *testing.T) // ten memories tags of 8 KiB each: len(block) <= 32<<10 and the later ones are "(details left out for size)"
func TestAssistantTagRender_Invalid(t *testing.T) // validateTagRefs errors pass through (eleven refs → assistant_tags_too_many); no refs → "", nil, nil
func TestActivityLine(t *testing.T) // the phrases above, including a UUID-valued generic event shown without values
```

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-22 tags: render (red)" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestAssistantTagRender|TestActivityLine" -race'`
Expected: FAIL, because `Render` is undefined.

- [ ] **Step 3: Write `Render`, following spec §5**
  - **Order of work:**
    1. Validate the refs.
    2. Resolve the scope once.
    3. List namespaces and visible repositories lazily, only if a ref needs them.
    4. Resolve each ref in order.
    5. Build its `tagSection` and `model.AssistantStoredTag`, with the label and path rules from Task 3.
    6. Assemble the block.
  - **Not found:** a missing or hidden entity returns `errTagUnavailable`. Use the resolved label when the entity is known, else `tagFallbackLabel(ref)`.
  - **Other dependency errors** are wrapped and returned as they are.
  - **Open milestones:** take `ListWithProgress`, filter to `Status == "open"`, sort by due date ascending with no date last, and keep 10.
  - **Namespace projects:** scope projects with that `NamespaceSlug`, sorted by key, keeping 50.
  - **Links in the block** are absolute: the service's `BaseURL` plus the path. A repository's `Link:` is its `Repo.URL`.

- [ ] **Step 4: Run the tests and see them pass**

Run: the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/assistant_tags_render.go api/internal/service/assistant_tags_render_test.go
git commit -m "[ADEVT-22] Assistant tags: resolve tags into a capped context block"
```

---

### Task 5: Wire tags into the assistant (service, handler, server, stub)

**Files:**
- Modify: `api/internal/service/assistant.go`
  - `AssistantDeps`, `AssistantService`, `NewAssistantService`
  - `Send` (about lines 529–690): its signature, the tag render before the lock, `joinTurn`, and the `stored` struct
- Modify: `api/internal/handler/assistant.go`
  - `Routes`: add `r.Get("/tags", h.Tags)`
  - `assistantSendRequest`: add `Tags []model.AssistantTagRef \`json:"tags,omitempty"\``
  - `send`: pass `req.Tags...`
- Modify: `api/cmd/server/main.go`
  - give `service.NewMemoryService(memoryDeps)` a variable
  - build `repository.NewAssistantTagRepository(db)` and `service.NewAssistantTagService(...)`
  - set `assistantDeps.Tags`
- Modify: `test/e2e/stubs/assistant/server.mjs` (`playTurn`: skip the tag block)
- Test: `api/internal/service/assistant_test.go`, `api/internal/handler/assistant_test.go`

**Interfaces:**
- Consumes: `AssistantTagService.Search` and `Render` (Tasks 3–4).
- Produces:

```go
// AssistantTags searches and renders @ tags (*AssistantTagService).
type AssistantTags interface {
	Search(ctx context.Context, info *model.AuthInfo, q string, c model.AssistantTagContext) ([]model.AssistantTagResult, error)
	Render(ctx context.Context, info *model.AuthInfo, refs []model.AssistantTagRef, c model.AssistantTagContext) (string, []model.AssistantStoredTag, error)
}
// AssistantDeps gains: Tags AssistantTags // nil: search returns no results, and a message with tags fails assistant_tag_unavailable
func (s *AssistantService) SearchTags(ctx context.Context, info *model.AuthInfo, q, namespace, project string) ([]model.AssistantTagResult, error)
func (s *AssistantService) Send(ctx context.Context, info *model.AuthInfo, conv uuid.UUID, text string, pc *model.AssistantPageContext, tags ...model.AssistantTagRef) (*model.AssistantMessage, error)
func (h *AssistantHandler) Tags(w http.ResponseWriter, r *http.Request) // GET /api/v1/assistant/tags?q=&namespace=&project= → 200 {"data":[AssistantTagResult…]} (never null)
```

The wire format:
- The send body gains an optional `tags` field.
- The stored user message content becomes `{"text":…, "skill"?:…, "tags"?:[AssistantStoredTag…]}`.
- The turn text is `joinTurn(skillBlock, preamble, tagBlock, request)`.

- [ ] **Step 1: Write the failing tests**
  - **Service** (`assistant_test.go`, with a fake `AssistantTags` that records its arguments):
    - `TestAssistantSend_TagsJoinedAndStored`: in a General chat with page context `{namespace "personal", project_key "ADEVT"}`, the runner's turn text is the preamble, then `"\n\n"`, then the fake's block, then `"\n\n"`, then the user text. The fake got context `{personal, ADEVT}`. The stored content's `tags` equals the fake's stored tags.
    - `TestAssistantSend_ItemChatTagContext`: in an item chat, the fake's context is the chat's item namespace and project.
    - `TestAssistantSend_TagErrorBeforeTurn`: the fake returns `errTagUnavailable("@ADEVT-9")`. `Send` returns it, the runner got no turn, no message was stored, and a following `Send` is not refused as turn-in-flight.
    - `TestAssistantSend_NilTagsRefusesTags`: with no `Tags` dep, `Send(…, ref)` returns `assistant_tag_unavailable`, while `Send(…)` with no tags works.
    - `TestAssistantSearchTags_Gate`: a non-admin gets `ErrForbidden`. With a nil `Tags`, an admin gets an empty, non-nil slice.
  - **Handler** (`assistant_test.go`, with a fake `Tags` added to `newAhtEnv`'s deps). The handler package can't call the service's unexported `errTagUnavailable`, so the fake builds its errors with `model.NewKeyedError(model.ErrValidation, …)`:
    - `TestAssistantHandler_Tags`: `GET /api/v1/assistant/tags?q=AD&namespace=personal&project=ADEVT` returns 200 with `data` from the fake, and the fake got `q "AD"` and `{personal, ADEVT}`. A non-admin gets 403. When the fake returns nil, the body is `{"data":[]}`.
    - `TestAssistantHandler_SendWithTags`: a body with `"tags":[{"kind":"work_item","namespace":"personal","project_key":"ADEVT","number":22}]` returns 201, the fake's `Render` got that ref, and the runner's turn text contains the fake block.
    - `TestAssistantHandler_SendTagErrors`: the fake returns `assistant_tags_too_many`, `assistant_tag_invalid` and `assistant_tag_unavailable` (with `tag`) in turn. Each gives 400 with that `error_key`. Use the existing `errorKeyOf` helper.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-22 tags: wiring (red)" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ -run "TestAssistantSend_Tag|TestAssistantSend_ItemChatTag|TestAssistantSend_NilTags|TestAssistantSearchTags|TestAssistantHandler_Tags|TestAssistantHandler_SendWithTags|TestAssistantHandler_SendTagErrors" -race'`
Expected: FAIL to compile, because `Tags` and `SearchTags` don't exist yet.

- [ ] **Step 3: Implement**
  - **`Send`:**
    - After `invokedSkill` and before `lock.Lock()`, compute the tag context. In an item chat it is `c.item.Namespace` and `c.item.ProjectKey`. Otherwise it is `validatePageContext(pc)`'s namespace and project when that is non-nil.
    - Then call `s.tags.Render`. With a nil `s.tags` and any tags, return `errTagUnavailable(tagFallbackLabel(tags[0]))`.
    - Add `Tags []model.AssistantStoredTag \`json:"tags,omitempty"\`` to the `stored` struct.
  - **`SearchTags`:** calls `s.gate` first.
  - **The `Tags` handler:** maps errors through `handleAssistantError`.
  - **`main.go`:** wire `AssistantTagDeps` with:
    - `Store`: the new repository
    - `Scope`: `projectService`
    - `Namespaces`: `namespaceService`
    - `Repos`: `sourceRepoService`
    - `Memories`: the memory service variable
    - `Projects`: `projectRepo`
    - `ProjectRepos`: `projectSourceRepoRepo`
    - `Milestones`: `milestoneRepo`
    - `BaseURL`: whatever `assistantDeps.BaseURL` uses
  - **The stub:** in `playTurn`, after computing `userText`, also drop everything up to and including `'[End tagged context]'` when it is present. Add `const TAGS_END = '[End tagged context]'` beside `PREAMBLE_END`.

- [ ] **Step 4: Run the tests and see them pass**, together with the whole assistant suites

Run: `loom job run -d "ADEVT-22 tags: api packages" -- nix develop -c sh -c 'cd api && go build ./... && go test ./internal/service/ ./internal/handler/ ./internal/repository/ -race'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/assistant.go api/internal/service/assistant_test.go api/internal/handler/assistant.go api/internal/handler/assistant_test.go api/cmd/server/main.go test/e2e/stubs/assistant/server.mjs
git commit -m "[ADEVT-22] Assistant: GET /assistant/tags and tags on send"
```

---

### Task 6: Tag helpers (web, pure)

**Files:**
- Modify: `web/src/api/assistantTypes.ts`
- Create: `web/src/utils/assistantTags.ts`
- Test: `web/src/utils/assistantTags.test.ts`

**Interfaces:**
- Produces (`assistantTypes.ts`):

```ts
export type AssistantTagKind = 'work_item' | 'project' | 'namespace' | 'milestone' | 'repository' | 'memories'
export interface AssistantTagRef { kind: AssistantTagKind; namespace?: string; project_key?: string; number?: number; milestone_id?: string; repository_id?: string }
export interface AssistantTagResult { kind: AssistantTagKind; label: string; title: string; subtitle?: string; path?: string; ref: AssistantTagRef }
export interface AssistantStoredTag { kind: AssistantTagKind; label: string; path?: string; ref: AssistantTagRef }
// AssistantMessageContent gains: tags?: AssistantStoredTag[]
```

- Produces (`assistantTags.ts`, which must stay free of `@/api/client`):

```ts
export const TAG_QUERY_MAX = 64
export const TAG_KIND_ORDER: AssistantTagKind[] = ['work_item', 'project', 'milestone', 'namespace', 'repository', 'memories']
export function tagQuery(text: string, caret: number): { start: number; query: string } | null
export function applyTagPick(text: string, start: number, caret: number, label: string): { text: string; caret: number }
export function addTagPick(picks: AssistantTagResult[], pick: AssistantTagResult): AssistantTagResult[]
export function labelIndex(text: string, label: string): number
export function countedTags<T extends { label: string }>(text: string, tags: T[]): T[]
export type TagSegment = { text: string; tag?: AssistantStoredTag }
export function tagSegments(text: string, tags: AssistantStoredTag[]): TagSegment[]
export function orderTagResults(results: AssistantTagResult[]): AssistantTagResult[]
export function storedFromResult(r: AssistantTagResult): AssistantStoredTag
```

- [ ] **Step 1: Write the failing tests**

```ts
describe('tagQuery', () => {
  it('opens at a leading @ and after whitespace or (', () => {
    expect(tagQuery('@', 1)).toEqual({ start: 0, query: '' })
    expect(tagQuery('see @AD', 7)).toEqual({ start: 4, query: 'AD' })
    expect(tagQuery('(@loo', 5)).toEqual({ start: 1, query: 'loo' })
  })
  it('stays shut inside words, after whitespace, past 64 chars, and before the @', () => {
    expect(tagQuery('ada@example.com', 15)).toBeNull()
    expect(tagQuery('@AD x', 5)).toBeNull()
    expect(tagQuery('@' + 'a'.repeat(65), 66)).toBeNull()
    expect(tagQuery('x @AD', 1)).toBeNull()
  })
})
describe('applyTagPick', () => {
  it('replaces the typed token with the label and a space, dropping one following space', () => {
    expect(applyTagPick('hi @ad more', 3, 6, '@ADEVT-22')).toEqual({ text: 'hi @ADEVT-22 more', caret: 13 })
    expect(applyTagPick('@adx', 0, 3, '@ADEVT')).toEqual({ text: '@ADEVT ', caret: 7 })
  })
})
describe('labels', () => {
  const t = (label: string) => ({ label })
  it('counts a label only when the next character is not a letter, digit, -, _, : or /', () => {
    expect(labelIndex('see @ADEVT-22.', '@ADEVT-22')).toBe(4)
    expect(labelIndex('@ADEVT-22', '@ADEVT')).toBe(-1)
    expect(labelIndex('@personal/ADEVT-22', '@personal')).toBe(-1)
    expect(labelIndex('@loom:memories', '@loom')).toBe(-1)
    expect(labelIndex('@ADEVT-22 and @ADEVT', '@ADEVT')).toBe(14)
  })
  it('keeps counted tags in order of first appearance', () => {
    expect(countedTags('@B then @A', [t('@A'), t('@C'), t('@B')])).toEqual([t('@B'), t('@A')])
  })
  it('lets the last pick of a label win', () => {
    const a = { kind: 'namespace', label: '@weaver', title: 'ns', ref: { kind: 'namespace', namespace: 'weaver' } } as const
    const b = { kind: 'repository', label: '@weaver', title: 'repo', ref: { kind: 'repository', repository_id: 'r' } } as const
    expect(addTagPick([a], b)).toEqual([b])
  })
})
describe('tagSegments', () => {
  it('links counted labels with a path, longest first, and leaves the rest as text', () => {
    const item = { kind: 'work_item', label: '@ADEVT-22', path: '/p/projects/ADEVT/items/22', ref: { kind: 'work_item' } } as const
    const project = { kind: 'project', label: '@ADEVT', path: '/p/projects/ADEVT', ref: { kind: 'project' } } as const
    const nopath = { kind: 'repository', label: '@loom', ref: { kind: 'repository' } } as const
    expect(tagSegments('a @ADEVT-22 b @ADEVT c @loom', [project, item, nopath])).toEqual([
      { text: 'a ' }, { text: '@ADEVT-22', tag: item }, { text: ' b ' }, { text: '@ADEVT', tag: project }, { text: ' c @loom' },
    ])
  })
})
describe('orderTagResults', () => {
  it('groups by kind in TAG_KIND_ORDER, keeping the server order inside a kind', () => {
    // namespace n1, work_item w1, repository r1, work_item w2, memories m1 → w1, w2, n1, r1, m1
  })
})
```

Write the last test out fully, with five result objects.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-22 tags: web helpers (red)" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantTags.test.ts'`
Expected: FAIL, because the module doesn't exist.

- [ ] **Step 3: Implement**
  - **`tagQuery`:** scans backwards from `caret - 1` over non-whitespace characters, takes the first `@` it meets, and requires that `@` to sit at index 0 or after whitespace or `(`, with at most 64 characters typed after it.
  - **`applyTagPick`:** extends the replaced range from `caret` over the token's remaining non-whitespace characters, then drops one following space or tab.
  - **Counting rule:** the character after a label must be absent or fail `/[A-Za-z0-9_:/-]/`.

- [ ] **Step 4: Run the tests and see them pass**

Run: the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/api/assistantTypes.ts web/src/utils/assistantTags.ts web/src/utils/assistantTags.test.ts
git commit -m "[ADEVT-22] Web: @ tag query, pick, counting and link helpers"
```

---

### Task 7: The `@` popup and chips in the input, sent through the panel (web)

**Files:**
- Modify: `web/src/api/assistant.ts` (`searchAssistantTags`; `sendAssistantMessage` gains `tags`)
- Modify: `web/src/hooks/useAssistant.ts` (`useSendAssistantMessage`'s variables gain `tags: AssistantTagRef[]`)
- Modify: `web/src/components/assistant/AssistantPanel.tsx`
  - `doSend(text, tags)` sends the refs on both paths
  - `tagContext`
  - tag error keys go to the input's error
- Create: `web/src/hooks/useAssistantTags.ts`
- Create: `web/src/components/assistant/TagPicker.tsx`
- Create: `web/src/components/assistant/TagChips.tsx`
- Modify: `web/src/components/assistant/AssistantInput.tsx`
- Modify: `web/src/i18n/en.json` and the eight other locale files in `web/src/i18n/`

**Interfaces:**
- Consumes: Task 6's helpers and types.
- Produces:

```ts
// web/src/api/assistant.ts
export async function searchAssistantTags(q: string, ctx: { namespace?: string; projectKey?: string }, signal?: AbortSignal): Promise<AssistantTagResult[]> // GET /assistant/tags?q=&namespace=&project=
export async function sendAssistantMessage(id: string, text: string, context: AssistantPageContext | null, tags: AssistantTagRef[] = []): Promise<AssistantMessage> // body includes `tags` only when non-empty
// web/src/hooks/useAssistantTags.ts
export function useAssistantTagSearch(query: string | null, ctx: { namespace?: string; projectKey?: string }) // useDebounce(query, 150); useQuery key ['assistant-tags', debounced, ns ?? '', key ?? ''], enabled when debounced !== null, placeholderData: keepPreviousData
// TagPicker.tsx
export function TagPicker(props: { results: AssistantTagResult[]; active: number; loading: boolean; error: string | null; onPick: (r: AssistantTagResult) => void }): ReactElement
// TagChips.tsx
export function TagChips(props: { tags: AssistantTagResult[] }): ReactElement | null
// AssistantInput props: onSend becomes (text: string, tags: AssistantStoredTag[]) => Promise<boolean>; new prop tagContext: { namespace?: string; projectKey?: string }
```

**i18n keys.** All keys are flat, in `en.json` and translated in all eight other locales:

| Key | English |
|---|---|
| `assistant.tags.picker` | "Tags" |
| `assistant.tags.kind.work_item` | "Work items" |
| `assistant.tags.kind.project` | "Projects" |
| `assistant.tags.kind.milestone` | "Milestones" |
| `assistant.tags.kind.namespace` | "Namespaces" |
| `assistant.tags.kind.repository` | "Repositories" |
| `assistant.tags.kind.memories` | "Repository memories" |
| `assistant.tags.loading` | "Searching…" |
| `assistant.tags.none` | "No matches" |
| `assistant.tags.searchFailed` | "Search failed" |
| `assistant.tags.chips` | "Tagged" |
| `errors.assistant_tag_invalid` | "A tag in this message isn't valid. Delete it and pick it again from the @ search." |
| `errors.assistant_tag_unavailable` | "{{tag}} can't be found, or you can't see it. Delete the tag and try again." |
| `errors.assistant_tags_too_many` | "A message can tag at most {{max}} things." |

- [ ] **Step 1: Write the components and wire the input**
  - **`TagPicker`** mirrors `SkillPicker`:
    - `role="listbox"` with `aria-label={t('assistant.tags.picker')}`
    - one `role="group"` per kind in result order, with the heading `t('assistant.tags.kind.<kind>')`
    - rows with `role="option"`, `aria-selected` and `data-testid="assistant-tag-option"`
    - `onMouseDown` calls `preventDefault` and then picks
    - the active row is scrolled into view
    - a row shows a lucide icon per kind (`FileText`, `FolderKanban`, `Flag`, `Building2`, `GitBranch`, `Brain`), then the label in mono, the title, and the subtitle, truncated
    - `loading` with no results shows `assistant.tags.loading`; no results shows `assistant.tags.none`; an `error` shows that text
  - **`TagChips`:** a list (`aria-label={t('assistant.tags.chips')}`) of read-only chips (`data-testid="assistant-tag-chip"`) showing the label and the title, styled like `ContextChip`'s `CHIP_CLASS`, with no button.
  - **`AssistantInput`:**
    - Keep `picks` state. The tag query is `pickerQuery(text, caret) === null ? tagQuery(text, caret) : null`. The tag popup is open when `!blocked && !dismissed && tq !== null`.
    - Results come from `orderTagResults(data ?? [])`. `loading` means `isLoading`. Show an error with `getLocalizedError(error, t, 'assistant.tags.searchFailed')`.
    - The arrow keys, Enter, Tab and Escape behave as they do for the skill picker. Enter or Tab with no results falls through to send.
    - **A pick** calls `applyTagPick(text, tq.start, caret, r.label)`, then `setPicks(p => addTagPick(p, r))`, then sets `pendingCaret` as the skill pick does.
    - **Chips:** render `<TagChips tags={countedTags(text, picks)} />` above the textarea row.
    - **Submit** calls `onSend(trimmed, countedTags(raw, picks).map(storedFromResult))`. On success it clears `picks` along with the text, under the same `cur === raw` condition.
    - **A prefill** sets `picks` to `[]`.
    - The outside-press close effect covers the tag popup's box as well.
  - **`AssistantPanel`:**
    - `doSend(text: string, tags: AssistantStoredTag[] = [])` sends `tags.map(t => t.ref)`, both through the draft path's `send.mutateAsync({ conversationId: tab.id, text, context: null, tags })` and through the normal path's call.
    - `useSendAssistantMessage` passes `tags` to `sendAssistantMessage`.
    - In `reportSendError`, route the error keys `assistant_tag_invalid`, `assistant_tag_unavailable` and `assistant_tags_too_many` to `setSkillError`, which shows under the box.
    - Pass `tagContext={skillContext}` to `AssistantInput`.
    - Retry keeps calling `doSend(lastUserText)` until Task 8.
  - Add the i18n keys to all nine locale files.

- [ ] **Step 2: Typecheck, lint and unit-test**

Run: `loom job run -d "ADEVT-22 tags: web input" -- nix develop -c sh -c 'cd web && npm run typecheck && npm run lint && npx vitest run'`
Expected: all three PASS, including the `i18n completeness` suite.

- [ ] **Step 3: Commit**

```bash
git add web/src/api/assistant.ts web/src/hooks/useAssistant.ts web/src/hooks/useAssistantTags.ts web/src/components/assistant/TagPicker.tsx web/src/components/assistant/TagChips.tsx web/src/components/assistant/AssistantInput.tsx web/src/components/assistant/AssistantPanel.tsx web/src/i18n/*.json
git commit -m "[ADEVT-22] Web: @ popup and tag chips, sent with the message"
```

---

### Task 8: Tags in the transcript, the optimistic message and Retry (web)

**Files:**
- Modify: `web/src/utils/assistantTranscript.ts`
- Test: `web/src/utils/assistantTranscript.test.ts` (create it if absent)
- Modify: `web/src/components/assistant/AssistantPanel.tsx`
- Modify: `web/src/components/assistant/AssistantMessageList.tsx`

**Interfaces:**
- Consumes: Task 6's `tagSegments` and `AssistantStoredTag`, and Task 7's `doSend(text, tags)`.
- Produces:

```ts
// assistantTranscript.ts
// TranscriptItem gains: tags?: AssistantStoredTag[]
export function addOptimisticUser(s: TranscriptState, text: string, tags: AssistantStoredTag[] = []): TranscriptState
export function lastUserTurn(items: TranscriptItem[]): { text: string; tags: AssistantStoredTag[] } | null
```

- [ ] **Step 1: Write the failing tests**

```ts
describe('lastUserTurn', () => {
  it('returns the last user message with its tags, or null', () => {
    const tag = { kind: 'work_item', label: '@ADEVT-22', path: '/p/projects/ADEVT/items/22', ref: { kind: 'work_item', namespace: 'p', project_key: 'ADEVT', number: 22 } } as const
    expect(lastUserTurn([])).toBeNull()
    expect(lastUserTurn([
      { key: '1', role: 'user', text: 'old' },
      { key: '2', role: 'user', text: '@ADEVT-22 go', tags: [tag] },
      { key: '3', role: 'assistant', text: 'ok' },
    ])).toEqual({ text: '@ADEVT-22 go', tags: [tag] })
  })
})
describe('transcript tags', () => {
  it('reads stored tags from a user message and puts them on the optimistic item', () => {
    // transcriptFromView with a user message whose content has tags → items[0].tags equals them;
    // addOptimisticUser(s, 'x', [tag]).items.at(-1)?.tags equals [tag]
  })
})
```

Write the second test out fully.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-22 tags: transcript (red)" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantTranscript.test.ts'`
Expected: FAIL.

- [ ] **Step 3: Implement**
  - **`itemFromMessage`'s `'user'` case** adds `tags` when `c.tags?.length`.
  - **`AssistantPanel`:**
    - The optimistic item gets `addOptimisticUser(s, text, tags)`.
    - Replace the `lastUserText` memo with `lastUser = useMemo(() => lastUserTurn(state?.items ?? []), [state])`.
    - `onRetry` becomes `lastUser && !turnInFlight ? () => void doSend(lastUser.text, lastUser.tags) : null`.
  - **`AssistantMessageList`'s user bubble:** render `tagSegments(item.text ?? '', item.tags ?? [])`. A segment with a tag becomes `<Link to={seg.tag.path} data-testid="assistant-user-tag" className="underline decoration-white/60 hover:decoration-white">`, using `react-router-dom`'s `Link`. The others render as plain text.

- [ ] **Step 4: Run the whole web gate**

Run: `loom job run -d "ADEVT-22 tags: web gate" -- nix develop -c make test-web`
Expected: PASS (npm ci, eslint, Vitest, `tsc -b && vite build`).

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/assistantTranscript.ts web/src/utils/assistantTranscript.test.ts web/src/components/assistant/AssistantPanel.tsx web/src/components/assistant/AssistantMessageList.tsx
git commit -m "[ADEVT-22] Web: tags in the transcript and on Retry"
```

---

### Task 9: E2E and docs

**Files:**
- Modify: `test/e2e/tests/admin/assistant.spec.ts` (two tests at the end of `test.describe('AI assistant (admin)')`)
- Modify: `docs/ARCHITECTURE.md` (the assistant section: one paragraph on `@` tags, the `/assistant/tags` endpoint, `AssistantTagService` and the tag block's place in the turn)

**Interfaces:**
- Consumes: the spec's helpers `freshChat`, `openPanel`, `adminTurns`, `projectKey`, `itemProjects` and `specAdmin`, plus `api.createProject`, `api.createWorkItem` and `api.updateWorkItem`. Also the test IDs `assistant-input`, `assistant-tag-option`, `assistant-tag-chip`, `assistant-user-tag` and `assistant-user-message`.

- [ ] **Step 1: Write the tests**

```ts
test('@ tags: the popup narrows as you type, a picked item reaches the assistant, and the message links it', async ({ page, request }) => {
  const seen = await freshChat(request);
  const key = projectKey();
  const word = 'tagz' + randomUUID().replace(/[^a-f]/g, '').slice(0, 6);
  await api.createProject(request, specAdmin().token, key, `Assistant ${key}`);
  itemProjects.push(key);
  await api.createWorkItem(request, specAdmin().token, key, { title: `${word} alpha`, type: 'task' });
  const beta = await api.createWorkItem(request, specAdmin().token, key, { title: `${word}zz beta`, type: 'task' });
  await page.goto(`/d/projects/${key}/items`);
  const panel = await openPanel(page);
  const input = panel.getByTestId('assistant-input');
  await expect(input).toBeEnabled({ timeout: 15000 });
  await input.pressSequentially(`@${word}`);
  await expect(panel.getByTestId('assistant-tag-option')).toHaveCount(2, { timeout: 10000 });
  await input.pressSequentially('zz');
  await expect(panel.getByTestId('assistant-tag-option')).toHaveCount(1);
  await input.press('Enter');
  const label = `@${key}-${beta.item_number}`;
  await expect(input).toHaveValue(`${label} `);
  await expect(panel.getByTestId('assistant-tag-chip')).toContainText(label);
  await input.pressSequentially('summarise this');
  await panel.getByRole('button', { name: 'Send', exact: true }).click();
  await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
  const turns = await adminTurns(request, seen);
  expect(turns).toHaveLength(1);
  expect(turns[0].text).toContain('[Weaver tagged context');
  expect(turns[0].text).toContain(`### Work item ${key}-${beta.item_number}: ${word}zz beta`);
  expect(turns[0].text.indexOf('[End tagged context]')).toBeLessThan(turns[0].text.indexOf('summarise this'));
  expect(turns[0].text.endsWith(`${label} summarise this`)).toBe(true);
  const link = panel.getByTestId('assistant-user-tag');
  await expect(link).toHaveText(label);
  await expect(link).toHaveAttribute('href', `/d/projects/${key}/items/${beta.item_number}`);
});

test('@ tags: a project tag sends its in-progress items and recent activity', async ({ page, request }) => {
  // create project key + item "Ship it"; api.updateWorkItem(..., { status: 'open' }) then { status: 'in_progress' } (the default workflow's path, as test/e2e/tests/workitems/done-effect.spec.ts walks it)
  // open the panel on /d/projects/${key}/items, type `@${key}`, click the option filtered by hasText `Assistant ${key}` (the project row), type ' what is happening', send, wait for the reply
  // turns[0].text contains `### Project ${key}: Assistant ${key}`, 'Items by status category:', 'In progress:', `${key}-${n} Ship it`, 'Recent activity (last 14 days, newest first):'
});
```

Write the second test out fully, in the first one's style.

- [ ] **Step 2: Run the spec in its own Docker stack** (procedure: `docs/claude/e2e-one-spec-docker.md`)

```bash
loom job run -d "ADEVT-22 e2e assistant spec" --mem 4 -- sh -c '
C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt22"
$C build && $C up -d --wait api web worker mailpit loom-stub assistant-stub github-stub graphiti-stub ollama-stub &&
mkdir -p /tmp/e2e-auth-adevt22 && chmod 777 /tmp/e2e-auth-adevt22 &&
R="$C run --rm --no-deps -v /tmp/e2e-auth-adevt22:/e2e/.auth playwright" &&
$R --project=setup && $R --project=admin --no-deps tests/admin/assistant.spec.ts; s=$?;
$C down -v --rmi local --remove-orphans; exit $s'
```

Expected: every test in `assistant.spec.ts` passes, the two new ones included.

- [ ] **Step 3: Update `docs/ARCHITECTURE.md`**, then run the docs lint

Run: `loom job run -d "ADEVT-22 lint-docs" -- nix develop -c make lint-docs`
Expected: PASS.

- [ ] **Step 4: Run the full gates**

```bash
loom job run -d "ADEVT-22 make test" -- nix develop -c make test
loom job run -d "ADEVT-22 make test-e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e
```

Expected: both PASS. Never run the second beside an `npm ci` in this worktree.

- [ ] **Step 5: Commit**

```bash
git add test/e2e/tests/admin/assistant.spec.ts docs/ARCHITECTURE.md
git commit -m "[ADEVT-22] E2E: @ tags reach the assistant; architecture note"
```
