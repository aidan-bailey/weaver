# Namespace Source Repositories, Part 1: Backend Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Namespaces keep a catalog of source repositories, projects choose which catalog repos they use, work items link to 0..* of them, and the worker fetches GitHub metadata. Part 1 delivers the Go API and worker; Part 2 (`2026-11-28-namespace-repositories-2-frontend.md`) and Part 3 (`2026-11-28-namespace-repositories-3-mcp-e2e-docs.md`) build on it.

**Architecture:** There are three tables (`source_repositories`, `project_source_repositories`, `work_item_source_repositories`), with repositories in `api/internal/repository`. `SourceRepoService` owns the catalog and project assignment. `WorkItemService` owns item links, so it can record activity events. A `vcs` package normalizes URLs and defines a `Provider` interface, and `vcs/github` implements it. The worker's `repository.sync` task and `repository.refresh` periodic task call a shared `RepoSyncer`.

**Tech Stack:** Go, `database/sql` + `lib/pq`, chi, zerolog, NATS JetStream (existing dispatcher), golang-migrate.

**Spec:** `docs/superpowers/specs/2026-11-28-namespace-repositories-design.md`.

---

## Repo rules that apply to every task

These come from `CLAUDE.md` and `api/CLAUDE.md` and hold for all of Part 1:

- Run Go through mise: `cd api && mise exec -- go test ./internal/<pkg>/... -race`. Do not use a bare `go`.
- Dependencies point `handler → service → repository`. `service` declares the interfaces that `repository` implements.
- Wrap every returned error with `%w` and context. User-facing validation errors are `model.NewKeyedError(sentinel, "snake_key", "english message", params)`.
- Log through `log.Ctx(ctx)` in the API. Workers use their injected `zerolog.Logger` field, which is the existing workers pattern.
- Every query on `source_repositories` filters `deleted_at IS NULL`. Write times in UTC.
- **Never** add a `Co-Authored-By` trailer to a commit (`.githooks/commit-msg` rejects it).
- No work item display ID was given, so commit messages have no `[KEY-N]` prefix.

## Contract (names every task and Parts 2–3 rely on)

**Model** (`api/internal/model/source_repo.go`):
- `SourceRepo`, `SourceRepoMetadata`, `SourceRepoSyncResult`, `WorkItemSourceRepo`, `RepositorySyncEvent`.
- Constants: `SourceRepoProviderGitHub|Generic`, `SourceRepoSync{Pending,OK,Error,Unsupported}`, `SourceRepoErr{NotFound,AuthFailed,RateLimited,FetchFailed}`, `EventRepositorySync = "repository.sync"`, `WorkItemEventRepositoryLinked = "repository_linked"`, `WorkItemEventRepositoryUnlinked = "repository_unlinked"`.

**HTTP API.** All routes are under `/api/v1` and use the `{"data": ...}` envelope.

| Method | Path | Who | Result |
|---|---|---|---|
| GET | `/namespaces/{slug}/repositories?include_archived=true` | namespace member | `[Repo]` |
| POST | `/namespaces/{slug}/repositories` `{url, name?, token?}` | ns owner/admin | 201 `Repo` |
| GET | `/namespaces/{slug}/repositories/{repoId}` | ns member | `Repo` |
| PATCH | `/namespaces/{slug}/repositories/{repoId}` `{name?, token?}` | ns owner/admin | `Repo` (`token: ""` clears) |
| DELETE | `/namespaces/{slug}/repositories/{repoId}` | ns owner/admin | 204 |
| POST | `/namespaces/{slug}/repositories/{repoId}/sync` | ns owner/admin | 202 |
| GET | `/{ns}/projects/{key}/repositories` | project member | `[Repo]` assigned |
| GET | `/{ns}/projects/{key}/repositories/available` | project owner/admin | `[Repo]` in the namespace, not yet assigned |
| POST | `/{ns}/projects/{key}/repositories` `{repository_id}` | project owner/admin | 201 new / 200 existing, `Repo` |
| DELETE | `/{ns}/projects/{key}/repositories/{repoId}` | project owner/admin | 204 |
| GET | `/{ns}/projects/{key}/items/{n}/repositories` | project member | `[ItemRepo]` |
| POST | `/{ns}/projects/{key}/items/{n}/repositories` `{repository_id}` | owner/admin/member | 201 new / 200 existing, `ItemRepo` |
| DELETE | `/{ns}/projects/{key}/items/{n}/repositories/{repoId}` | owner/admin/member | 204 |

System admins (`GlobalRole == admin`) pass every role check. That is how the default namespace's catalog is managed (Part 2 adds a System Settings page for it).

`Repo` JSON is `{id, namespace_id, name, url, provider, has_token, full_name, description, default_branch, visibility, archived, stars, sync_status, sync_error, last_synced_at, created_at, updated_at}`. The nullable fields are `full_name` through `stars`, plus `sync_error` and `last_synced_at`. `ItemRepo` is `Repo` plus `{assigned, linked_by, linked_at}`.

The additive changes to existing endpoints are:
- `POST .../items` accepts `repository_ids: [uuid]`.
- `GET .../items` accepts `repositories=<uuid>,<uuid>,none`.
- Saved-search filters accept `repositories: [string]`.

**Error keys:** `repo_url_invalid`, `repo_url_in_use`, `repo_not_in_namespace`, `repo_not_assigned_to_project`, `repo_token_unsupported`, `repo_sync_unsupported`. Sync results use `repo_not_found`, `repo_auth_failed`, `repo_rate_limited` and `repo_fetch_failed`.

## Deviations from the spec (decided while planning; Task 14 records them in the spec)

1. **Links in the create request are not in the item's transaction.** `WorkItemRepository.Create` owns its own transaction and the codebase has no cross-repository transactions. `Create` therefore validates every `repository_ids` entry **before** inserting the item, then inserts all links in one `INSERT … SELECT unnest(...)` statement. If that statement fails, the item still exists, so the failure is logged at error level and not returned. This is the same handling the codebase gives create-time watchers.
2. **Activity events use `recordEventWithMetadata`** with `{repository_id, repository_name, repository_url}`, the same as `relation_added`, not `field_name = "repository"`.
3. **`vcs.Provider` has no `Matches`.** `vcs.Normalize` picks the provider from the host. `Fetch` returns `model.SourceRepoMetadata` instead of a separate `vcs.Metadata` type.
4. **A new `GET .../repositories/available` endpoint**, so project owners and admins can pick from the catalog without namespace membership.
5. **Migrating a project to another namespace clears its repo assignments.** Existing links remain, with `assigned: false`. Linking also re-checks that the repo is in the project's namespace.
6. **`SavedSearchFilters` is a typed struct**, so it gains a `Repositories` field. Without it, saved searches would silently drop the filter.
7. **The repository layer maps unique violation `23505` on create to `model.ErrAlreadyExists`**, which covers a concurrent create of the same URL.

## File map

| File | Responsibility |
|---|---|
| `api/internal/database/migrations/000063_create_source_repositories.{up,down}.sql` | schema |
| `api/internal/model/source_repo.go` (+ `_test.go`) | domain types and constants |
| `api/internal/model/workitem.go` | `WorkItemFilter.SourceRepoIDs/SourceRepoNone` |
| `api/internal/model/saved_search.go` | `SavedSearchFilters.Repositories` |
| `api/internal/vcs/vcs.go` (+ `_test.go`) | `Normalize`, `DefaultName`, `Provider`, sentinels |
| `api/internal/vcs/github/github.go` (+ `_test.go`) | GitHub REST client |
| `api/internal/repository/source_repo.go` | catalog SQL and shared scanner |
| `api/internal/repository/project_source_repo.go` | project assignment SQL |
| `api/internal/repository/workitem_source_repo.go` | item link SQL |
| `api/internal/repository/workitem.go` | list filter on repositories |
| `api/internal/service/source_repo.go` (+ `_test.go`) | catalog and assignment rules |
| `api/internal/service/workitem_source_repo.go` (+ `_test.go`) | item link rules and create-time links |
| `api/internal/service/workitem.go` | fields, option, `CreateWorkItemInput.RepositoryIDs`, create hooks |
| `api/internal/service/namespace.go` (+ test) | clear assignments on project migration |
| `api/internal/handler/source_repo.go` (+ `_test.go`) | catalog and assignment endpoints, `Repo` DTO |
| `api/internal/handler/workitem_source_repo.go` (+ `_test.go`) | item link endpoints |
| `api/internal/handler/source_repo_fakes_test.go` | in-memory fakes shared by the two handler test files |
| `api/internal/handler/workitem.go`, `paths.go` | `repository_ids`, `repositories=` param, `PathRepositories` |
| `api/internal/config/config.go` | `RepoSyncInterval` |
| `api/internal/workers/repo_sync.go` (+ `_test.go`) | `RepoSyncer`, `RepoSyncTask`, `RepoRefreshTask` |
| `api/cmd/server/main.go`, `api/cmd/worker/main.go` | wiring |

---

### Task 1: Migration

**Files:**
- Create: `api/internal/database/migrations/000063_create_source_repositories.up.sql`
- Create: `api/internal/database/migrations/000063_create_source_repositories.down.sql`

- [ ] **Step 1: Generate the pair** (never hand-pick the number)

Run: `make migrate-new name=create_source_repositories`
Expected: two empty files numbered `000063_…`. If the number differs, `main` has moved; use the generated number everywhere this plan says `000063`.

- [ ] **Step 2: Write the up migration**

```sql
-- Source repositories registered in a namespace's catalog.
CREATE TABLE source_repositories (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    namespace_id   UUID NOT NULL REFERENCES namespaces(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    url            TEXT NOT NULL,
    provider       TEXT NOT NULL CHECK (provider IN ('github', 'generic')),
    token_enc      TEXT,
    full_name      TEXT,
    description    TEXT,
    default_branch TEXT,
    visibility     TEXT CHECK (visibility IN ('public', 'private', 'internal')),
    archived       BOOLEAN,
    stars          INTEGER,
    sync_status    TEXT NOT NULL DEFAULT 'pending'
                   CHECK (sync_status IN ('pending', 'ok', 'error', 'unsupported')),
    sync_error     TEXT,
    last_synced_at TIMESTAMPTZ,
    created_by     UUID NOT NULL REFERENCES users(id),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at     TIMESTAMPTZ
);

CREATE UNIQUE INDEX idx_source_repositories_ns_url
    ON source_repositories (namespace_id, lower(url)) WHERE deleted_at IS NULL;
CREATE INDEX idx_source_repositories_namespace
    ON source_repositories (namespace_id) WHERE deleted_at IS NULL;

-- Catalog repositories a project may link its items to.
CREATE TABLE project_source_repositories (
    project_id           UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, source_repository_id)
);

-- Work item <-> repository links (0..* per item).
CREATE TABLE work_item_source_repositories (
    work_item_id         UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    created_by           UUID NOT NULL REFERENCES users(id),
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (work_item_id, source_repository_id)
);

CREATE INDEX idx_work_item_source_repositories_repo
    ON work_item_source_repositories (source_repository_id);
```

- [ ] **Step 3: Write the down migration**

```sql
DROP TABLE IF EXISTS work_item_source_repositories;
DROP TABLE IF EXISTS project_source_repositories;
DROP TABLE IF EXISTS source_repositories;
```

- [ ] **Step 4: Apply it against the dev database**

Run: `make dev-services`, then `make migrate`
Expected: exits 0 and the migrate log reports version 63. A failing CHECK or FK shows here, not in unit tests.

- [ ] **Step 5: Commit**

```bash
git add api/internal/database/migrations/000063_create_source_repositories.*.sql
git commit -m "Add source repository tables"
```

---

### Task 2: Domain model

**Files:**
- Create: `api/internal/model/source_repo.go`
- Create: `api/internal/model/source_repo_test.go`
- Modify: `api/internal/model/workitem.go` (the `WorkItemFilter` struct, after `MilestoneNone`)
- Modify: `api/internal/model/saved_search.go` (`SavedSearchFilters`)

- [ ] **Step 1: Write the failing test**

`api/internal/model/source_repo_test.go`:

```go
package model

import "testing"

func TestSourceRepoHasToken(t *testing.T) {
	empty := ""
	enc := "ciphertext"
	cases := []struct {
		name  string
		token *string
		want  bool
	}{
		{"nil", nil, false},
		{"empty", &empty, false},
		{"set", &enc, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &SourceRepo{TokenEnc: tc.token}
			if got := r.HasToken(); got != tc.want {
				t.Fatalf("HasToken() = %v, want %v", got, tc.want)
			}
		})
	}
}
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `cd api && mise exec -- go test ./internal/model/ -run TestSourceRepoHasToken -v`
Expected: FAIL with `undefined: SourceRepo`.

- [ ] **Step 3: Create `api/internal/model/source_repo.go`**

```go
package model

import (
	"time"

	"github.com/google/uuid"
)

// Source repository providers. A provider decides whether metadata can be fetched.
const (
	SourceRepoProviderGitHub  = "github"
	SourceRepoProviderGeneric = "generic"
)

// Source repository sync statuses.
const (
	SourceRepoSyncPending     = "pending"
	SourceRepoSyncOK          = "ok"
	SourceRepoSyncError       = "error"
	SourceRepoSyncUnsupported = "unsupported"
)

// Source repository sync error keys. They are stored in sync_error and the web
// app translates them as errors.<key>, so never rename one.
const (
	SourceRepoErrNotFound    = "repo_not_found"
	SourceRepoErrAuthFailed  = "repo_auth_failed"
	SourceRepoErrRateLimited = "repo_rate_limited"
	SourceRepoErrFetchFailed = "repo_fetch_failed"
)

// EventRepositorySync is published (subject weaver.repository.sync) to ask the
// worker to fetch a repository's metadata. The worker's RepoSyncTask returns
// this from Name().
const EventRepositorySync = "repository.sync"

// Work item event types recorded when a repository is linked or unlinked.
const (
	WorkItemEventRepositoryLinked   = "repository_linked"
	WorkItemEventRepositoryUnlinked = "repository_unlinked"
)

// SourceRepo is a source code repository in a namespace's catalog. It has no
// JSON tags on purpose: handlers map it to a DTO, so the encrypted token can
// never be serialized by accident.
type SourceRepo struct {
	ID            uuid.UUID
	NamespaceID   uuid.UUID
	Name          string
	URL           string
	Provider      string
	TokenEnc      *string // AES-256-GCM ciphertext from crypto.Encryptor
	FullName      *string
	Description   *string
	DefaultBranch *string
	Visibility    *string
	Archived      *bool
	Stars         *int
	SyncStatus    string
	SyncError     *string
	LastSyncedAt  *time.Time // time of the last sync attempt, successful or not
	CreatedBy     uuid.UUID
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// HasToken reports whether an access token is stored for the repository.
func (r *SourceRepo) HasToken() bool {
	return r.TokenEnc != nil && *r.TokenEnc != ""
}

// SourceRepoMetadata is the provider metadata a successful sync writes.
type SourceRepoMetadata struct {
	FullName      string
	Description   string
	DefaultBranch string
	Visibility    string
	Archived      bool
	Stars         int
}

// SourceRepoSyncResult is the outcome of one sync attempt.
type SourceRepoSyncResult struct {
	Status   string              // one of SourceRepoSync*
	ErrorKey *string             // set when Status is SourceRepoSyncError
	Metadata *SourceRepoMetadata // set when Status is SourceRepoSyncOK
	SyncedAt time.Time
}

// WorkItemSourceRepo is a repository linked to a work item.
type WorkItemSourceRepo struct {
	SourceRepo
	Assigned bool // the repository is still assigned to the item's project
	LinkedBy uuid.UUID
	LinkedAt time.Time
}

// RepositorySyncEvent is the payload of EventRepositorySync. It carries only
// the ID: the worker loads and decrypts the token itself, so no secret is
// ever persisted in JetStream.
type RepositorySyncEvent struct {
	RepositoryID uuid.UUID `json:"repository_id"`
}
```

- [ ] **Step 4: Add the filter fields to `WorkItemFilter`** in `api/internal/model/workitem.go`, directly after the `MilestoneNone` line:

```go
	SourceRepoIDs  []uuid.UUID // filter by linked source repository (any of)
	SourceRepoNone bool        // true = items with no linked (non-deleted) repository
```

- [ ] **Step 5: Add the saved-search field** in `api/internal/model/saved_search.go`, after `Milestone` in `SavedSearchFilters`:

```go
	Repositories []string `json:"repositories,omitempty"`
```

- [ ] **Step 6: Run the tests**

Run: `cd api && mise exec -- go test ./internal/model/ -v -race`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add api/internal/model/source_repo.go api/internal/model/source_repo_test.go api/internal/model/workitem.go api/internal/model/saved_search.go
git commit -m "Add source repository domain model"
```

---

### Task 3: `vcs` package: URL normalization

**Files:**
- Create: `api/internal/vcs/vcs.go`
- Create: `api/internal/vcs/vcs_test.go`

- [ ] **Step 1: Write the failing tests**

`api/internal/vcs/vcs_test.go`:

```go
package vcs

import (
	"errors"
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestNormalize(t *testing.T) {
	const gh = "https://github.com/acme/api"
	github := model.SourceRepoProviderGitHub
	generic := model.SourceRepoProviderGeneric
	cases := []struct {
		in, want, provider string
	}{
		{"https://github.com/acme/api", gh, github},
		{"https://github.com/acme/api.git", gh, github},
		{"https://github.com/acme/api/", gh, github},
		{"http://www.GitHub.com/acme/api", gh, github},
		{"  https://github.com/acme/api  ", gh, github},
		{"git@github.com:acme/api.git", gh, github},
		{"ssh://git@github.com/acme/api.git", gh, github},
		{"github.com/acme/api", gh, github},
		{"https://github.com/acme/api/tree/main?tab=readme#top", gh, github},
		{"https://github.com/acme/api/issues/4", gh, github},
		{"https://gitlab.com/group/sub/proj.git", "https://gitlab.com/group/sub/proj", generic},
		{"https://git.example.com:8443/team/repo", "https://git.example.com:8443/team/repo", generic},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, provider, err := Normalize(tc.in)
			if err != nil {
				t.Fatalf("Normalize(%q) error: %v", tc.in, err)
			}
			if got != tc.want || provider != tc.provider {
				t.Fatalf("Normalize(%q) = (%q, %q), want (%q, %q)", tc.in, got, provider, tc.want, tc.provider)
			}
		})
	}
}

func TestNormalize_Invalid(t *testing.T) {
	for _, in := range []string{
		"",
		"   ",
		"https://github.com",
		"https://github.com/acme",
		"ftp://github.com/acme/api",
		"https://not a host/x",
		"https://gitlab.com/.git",
		"git@github.com",
	} {
		t.Run(in, func(t *testing.T) {
			if _, _, err := Normalize(in); !errors.Is(err, ErrInvalidURL) {
				t.Fatalf("Normalize(%q) error = %v, want ErrInvalidURL", in, err)
			}
		})
	}
}

func TestDefaultName(t *testing.T) {
	cases := map[string]string{
		"https://github.com/acme/api":       "acme/api",
		"https://gitlab.com/group/sub/proj": "group/sub/proj",
	}
	for in, want := range cases {
		if got := DefaultName(in); got != want {
			t.Errorf("DefaultName(%q) = %q, want %q", in, got, want)
		}
	}
}
```

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/vcs/ -v`
Expected: FAIL (build error: `undefined: Normalize`).

- [ ] **Step 3: Implement `api/internal/vcs/vcs.go`**

```go
// Package vcs normalizes source repository URLs and defines the interface for
// fetching repository metadata from a hosting provider.
package vcs

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/aidan-bailey/weaver/internal/model"
)

// Sentinel errors. A Provider returns ErrNotFound, ErrAuth or ErrRateLimited
// for outcomes that retrying immediately cannot change.
var (
	ErrInvalidURL  = errors.New("invalid repository URL")
	ErrNotFound    = errors.New("repository not found")
	ErrAuth        = errors.New("repository auth failed")
	ErrRateLimited = errors.New("provider rate limited")
)

// Provider fetches metadata for repositories hosted by one provider.
type Provider interface {
	// Name returns the provider stored in source_repositories.provider.
	Name() string
	// Fetch returns metadata for the normalized repoURL. token may be empty.
	Fetch(ctx context.Context, repoURL, token string) (model.SourceRepoMetadata, error)
}

const githubHost = "github.com"

// Normalize returns the canonical https URL for raw and the provider hosting
// it. It accepts https/http/ssh URLs, scp-like "git@host:owner/repo" and a
// bare "host/path". The host is lower-cased and loses "www."; a trailing "/"
// and ".git" are dropped. github.com URLs keep only "owner/repo", so links to
// /tree/main or /issues/4 resolve to the repository.
func Normalize(raw string) (string, string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", ErrInvalidURL
	}
	if !strings.Contains(s, "://") {
		if at, colon := strings.Index(s, "@"), strings.Index(s, ":"); at >= 0 && colon > at {
			s = "ssh://" + s[:colon] + "/" + s[colon+1:]
		} else {
			s = "https://" + s
		}
	}

	u, err := url.Parse(s)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	switch u.Scheme {
	case "https", "http", "ssh":
	default:
		return "", "", ErrInvalidURL
	}

	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if host == "" {
		return "", "", ErrInvalidURL
	}
	if port := u.Port(); port != "" && u.Scheme != "ssh" {
		host += ":" + port
	}

	segments := splitPath(u.Path)
	if host == githubHost {
		if len(segments) < 2 {
			return "", "", ErrInvalidURL
		}
		segments = segments[:2]
	}
	if len(segments) == 0 {
		return "", "", ErrInvalidURL
	}
	last := len(segments) - 1
	segments[last] = strings.TrimSuffix(segments[last], ".git")
	if segments[last] == "" {
		return "", "", ErrInvalidURL
	}

	provider := model.SourceRepoProviderGeneric
	if host == githubHost {
		provider = model.SourceRepoProviderGitHub
	}
	return "https://" + host + "/" + strings.Join(segments, "/"), provider, nil
}

// DefaultName returns the display name for a normalized URL: its path
// without the leading slash ("owner/repo" on GitHub).
func DefaultName(normalized string) string {
	u, err := url.Parse(normalized)
	if err != nil {
		return normalized
	}
	return strings.Trim(u.Path, "/")
}

func splitPath(p string) []string {
	var out []string
	for _, seg := range strings.Split(p, "/") {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}
```

- [ ] **Step 4: Run the tests**

Run: `cd api && mise exec -- go test ./internal/vcs/ -v -race -cover`
Expected: PASS, coverage ≥ 90%.

- [ ] **Step 5: Commit**

```bash
git add api/internal/vcs/vcs.go api/internal/vcs/vcs_test.go
git commit -m "Add vcs package with repository URL normalization"
```

---

### Task 4: `vcs/github` provider

**Files:**
- Create: `api/internal/vcs/github/github.go`
- Create: `api/internal/vcs/github/github_test.go`

The contract below was verified against the GitHub REST docs on 2026-11-28:
- `GET /repos/{owner}/{repo}` returns 200, 301 (the client follows it), 403 or 404.
- The primary rate limit returns 403 or 429 with `x-ratelimit-remaining: 0`. The secondary limit sends `retry-after`.
- `User-Agent` is required.
- `X-GitHub-Api-Version: 2022-11-28` is supported and is the default.

- [ ] **Step 1: Write the failing tests**

`api/internal/vcs/github/github_test.go`:

```go
package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

func newTestProvider(t *testing.T, h http.HandlerFunc) *Provider {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(srv.URL, srv.Client())
}

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, body)
}

func TestName(t *testing.T) {
	if got := New(DefaultBaseURL, nil).Name(); got != model.SourceRepoProviderGitHub {
		t.Fatalf("Name() = %q", got)
	}
}

func TestFetch_MapsMetadataAndSendsHeaders(t *testing.T) {
	var gotPath string
	var gotHeader http.Header
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotHeader = r.Header.Clone()
		writeJSON(w, `{"full_name":"acme/api","description":"The API","default_branch":"main",
			"visibility":"public","private":false,"archived":true,"stargazers_count":42}`)
	})

	md, err := p.Fetch(context.Background(), "https://github.com/acme/api", "")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	want := model.SourceRepoMetadata{
		FullName: "acme/api", Description: "The API", DefaultBranch: "main",
		Visibility: "public", Archived: true, Stars: 42,
	}
	if md != want {
		t.Fatalf("metadata = %+v, want %+v", md, want)
	}
	if gotPath != "/repos/acme/api" {
		t.Errorf("path = %q", gotPath)
	}
	for header, want := range map[string]string{
		"Accept":               "application/vnd.github+json",
		"X-Github-Api-Version": "2022-11-28",
		"User-Agent":           "Weaver",
		"Authorization":        "",
	} {
		if got := gotHeader.Get(header); got != want {
			t.Errorf("header %s = %q, want %q", header, got, want)
		}
	}
}

func TestFetch_SendsBearerTokenWhenSet(t *testing.T) {
	var auth string
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		writeJSON(w, `{"full_name":"acme/api","visibility":"private","private":true}`)
	})
	if _, err := p.Fetch(context.Background(), "https://github.com/acme/api", "tok"); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if auth != "Bearer tok" {
		t.Fatalf("Authorization = %q", auth)
	}
}

func TestFetch_StatusMapping(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		headers map[string]string
		want    error
	}{
		{"not found", http.StatusNotFound, nil, vcs.ErrNotFound},
		{"unauthorized", http.StatusUnauthorized, nil, vcs.ErrAuth},
		{"forbidden", http.StatusForbidden, nil, vcs.ErrAuth},
		{"primary rate limit", http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0"}, vcs.ErrRateLimited},
		{"secondary rate limit", http.StatusForbidden, map[string]string{"Retry-After": "60"}, vcs.ErrRateLimited},
		{"too many requests", http.StatusTooManyRequests, nil, vcs.ErrRateLimited},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range tc.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
			})
			_, err := p.Fetch(context.Background(), "https://github.com/acme/api", "")
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestFetch_TransientErrorsMatchNoSentinel(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"server error": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
		"bad json":     func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, `{not json`) },
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := newTestProvider(t, h).Fetch(context.Background(), "https://github.com/acme/api", "")
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, sentinel := range []error{vcs.ErrNotFound, vcs.ErrAuth, vcs.ErrRateLimited, vcs.ErrInvalidURL} {
				if errors.Is(err, sentinel) {
					t.Fatalf("transient error %v must not match %v", err, sentinel)
				}
			}
		})
	}
}

func TestFetch_VisibilityFallbackAndNullDescription(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"missing, private":  {`{"full_name":"a/b","private":true,"description":null}`, "private"},
		"unknown, public":   {`{"full_name":"a/b","visibility":"secret","private":false}`, "public"},
		"internal is valid": {`{"full_name":"a/b","visibility":"internal"}`, "internal"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, tc.body) })
			md, err := p.Fetch(context.Background(), "https://github.com/a/b", "")
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if md.Visibility != tc.want || md.Description != "" {
				t.Fatalf("visibility = %q, description = %q", md.Visibility, md.Description)
			}
		})
	}
}

func TestFetch_InvalidURLMakesNoRequest(t *testing.T) {
	called := false
	p := newTestProvider(t, func(http.ResponseWriter, *http.Request) { called = true })
	if _, err := p.Fetch(context.Background(), "https://github.com/acme", ""); !errors.Is(err, vcs.ErrInvalidURL) {
		t.Fatalf("error = %v, want ErrInvalidURL", err)
	}
	if called {
		t.Fatal("server was called for an invalid URL")
	}
}
```

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/vcs/github/ -v`
Expected: FAIL (build error: `undefined: New`).

- [ ] **Step 3: Implement `api/internal/vcs/github/github.go`**

```go
// Package github fetches repository metadata from the GitHub REST API.
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

// DefaultBaseURL is the public GitHub REST API.
const DefaultBaseURL = "https://api.github.com"

const (
	apiVersion   = "2022-11-28"
	fetchTimeout = 10 * time.Second
	maxBodyBytes = 1 << 20
)

// Provider implements vcs.Provider for github.com.
type Provider struct {
	baseURL string
	client  *http.Client
}

// New returns a Provider calling the API at baseURL (DefaultBaseURL in
// production, an httptest server in tests). A nil client uses http.DefaultClient.
func New(baseURL string, client *http.Client) *Provider {
	if client == nil {
		client = http.DefaultClient
	}
	return &Provider{baseURL: strings.TrimRight(baseURL, "/"), client: client}
}

// Name returns model.SourceRepoProviderGitHub.
func (p *Provider) Name() string { return model.SourceRepoProviderGitHub }

type repoResponse struct {
	FullName        string  `json:"full_name"`
	Description     *string `json:"description"`
	DefaultBranch   string  `json:"default_branch"`
	Visibility      string  `json:"visibility"`
	Private         bool    `json:"private"`
	Archived        bool    `json:"archived"`
	StargazersCount int     `json:"stargazers_count"`
}

// Fetch calls GET /repos/{owner}/{repo}. A 404 is vcs.ErrNotFound (GitHub
// also answers 404 for a private repository requested without a token), a
// rate limit is vcs.ErrRateLimited, other 401/403s are vcs.ErrAuth, and
// anything else that fails is a transient error matching no sentinel.
func (p *Provider) Fetch(ctx context.Context, repoURL, token string) (model.SourceRepoMetadata, error) {
	owner, repo, err := ownerRepo(repoURL)
	if err != nil {
		return model.SourceRepoMetadata{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	endpoint := fmt.Sprintf("%s/repos/%s/%s", p.baseURL, url.PathEscape(owner), url.PathEscape(repo))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return model.SourceRepoMetadata{}, fmt.Errorf("building github request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "Weaver")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return model.SourceRepoMetadata{}, fmt.Errorf("calling github: %w", err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound:
		return model.SourceRepoMetadata{}, vcs.ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && isRateLimited(resp.Header):
		return model.SourceRepoMetadata{}, vcs.ErrRateLimited
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return model.SourceRepoMetadata{}, vcs.ErrAuth
	default:
		return model.SourceRepoMetadata{}, fmt.Errorf("github returned status %d", resp.StatusCode)
	}

	var body repoResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(&body); err != nil {
		return model.SourceRepoMetadata{}, fmt.Errorf("decoding github response: %w", err)
	}

	md := model.SourceRepoMetadata{
		FullName:      body.FullName,
		DefaultBranch: body.DefaultBranch,
		Visibility:    visibilityOf(body),
		Archived:      body.Archived,
		Stars:         body.StargazersCount,
	}
	if body.Description != nil {
		md.Description = *body.Description
	}
	return md, nil
}

func isRateLimited(h http.Header) bool {
	return h.Get("X-RateLimit-Remaining") == "0" || h.Get("Retry-After") != ""
}

// visibilityOf keeps the column's CHECK constraint satisfied: unknown values
// fall back to the private flag.
func visibilityOf(body repoResponse) string {
	switch body.Visibility {
	case "public", "private", "internal":
		return body.Visibility
	}
	if body.Private {
		return "private"
	}
	return "public"
}

func ownerRepo(repoURL string) (string, string, error) {
	u, err := url.Parse(repoURL)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", vcs.ErrInvalidURL, err)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", vcs.ErrInvalidURL
	}
	return parts[0], parts[1], nil
}
```

- [ ] **Step 4: Run the tests**

Run: `cd api && mise exec -- go test ./internal/vcs/... -v -race -cover`
Expected: PASS for both packages, coverage ≥ 85%.

- [ ] **Step 5: Commit**

```bash
git add api/internal/vcs/github/
git commit -m "Add GitHub metadata provider"
```

---

### Task 5: Repository layer (SQL)

**Files:**
- Create: `api/internal/repository/source_repo.go`
- Create: `api/internal/repository/project_source_repo.go`
- Create: `api/internal/repository/workitem_source_repo.go`
- Modify: `api/internal/repository/workitem.go` (the `List` method, directly after the `// Milestone filter` block ending near line 181)

The `repository` package has no unit tests in this codebase. The SQL is exercised by the E2E spec in Part 3, and Step 5 runs every query against the dev database by hand.

- [ ] **Step 1: Create `api/internal/repository/source_repo.go`**

```go
package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// sourceRepoColumns lists source_repositories columns, aliased sr, in the
// order scanSourceRepo reads them.
const sourceRepoColumns = `sr.id, sr.namespace_id, sr.name, sr.url, sr.provider, sr.token_enc,
	sr.full_name, sr.description, sr.default_branch, sr.visibility, sr.archived, sr.stars,
	sr.sync_status, sr.sync_error, sr.last_synced_at, sr.created_by, sr.created_at, sr.updated_at`

// sourceRepoScanner is satisfied by *sql.Row and *sql.Rows.
type sourceRepoScanner interface {
	Scan(dest ...any) error
}

// scanSourceRepo reads sourceRepoColumns into r, followed by any extra
// destinations for columns selected after them.
func scanSourceRepo(s sourceRepoScanner, r *model.SourceRepo, extra ...any) error {
	var tokenEnc, fullName, description, defaultBranch, visibility, syncError sql.NullString
	var archived sql.NullBool
	var stars sql.NullInt64
	var lastSynced sql.NullTime

	dest := []any{&r.ID, &r.NamespaceID, &r.Name, &r.URL, &r.Provider, &tokenEnc,
		&fullName, &description, &defaultBranch, &visibility, &archived, &stars,
		&r.SyncStatus, &syncError, &lastSynced, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt}
	if err := s.Scan(append(dest, extra...)...); err != nil {
		return err
	}

	r.TokenEnc = sourceRepoNullString(tokenEnc)
	r.FullName = sourceRepoNullString(fullName)
	r.Description = sourceRepoNullString(description)
	r.DefaultBranch = sourceRepoNullString(defaultBranch)
	r.Visibility = sourceRepoNullString(visibility)
	r.SyncError = sourceRepoNullString(syncError)
	if archived.Valid {
		v := archived.Bool
		r.Archived = &v
	}
	if stars.Valid {
		v := int(stars.Int64)
		r.Stars = &v
	}
	if lastSynced.Valid {
		v := lastSynced.Time.UTC()
		r.LastSyncedAt = &v
	}
	return nil
}

func sourceRepoNullString(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	s := ns.String
	return &s
}

func scanSourceRepoRows(rows *sql.Rows) ([]model.SourceRepo, error) {
	defer rows.Close()
	var repos []model.SourceRepo
	for rows.Next() {
		var r model.SourceRepo
		if err := scanSourceRepo(rows, &r); err != nil {
			return nil, fmt.Errorf("scanning source repository row: %w", err)
		}
		repos = append(repos, r)
	}
	return repos, rows.Err()
}

// SourceRepoRepository handles source repository catalog persistence.
type SourceRepoRepository struct {
	db *sql.DB
}

// NewSourceRepoRepository creates a new SourceRepoRepository.
func NewSourceRepoRepository(db *sql.DB) *SourceRepoRepository {
	return &SourceRepoRepository{db: db}
}

// Create inserts repo and fills its timestamps. A URL already registered in
// the namespace returns model.ErrAlreadyExists.
func (r *SourceRepoRepository) Create(ctx context.Context, repo *model.SourceRepo) error {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO source_repositories (id, namespace_id, name, url, provider, token_enc, sync_status, created_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		 RETURNING created_at, updated_at`,
		repo.ID, repo.NamespaceID, repo.Name, repo.URL, repo.Provider, repo.TokenEnc, repo.SyncStatus, repo.CreatedBy,
	).Scan(&repo.CreatedAt, &repo.UpdatedAt)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return model.ErrAlreadyExists
		}
		return fmt.Errorf("inserting source repository: %w", err)
	}
	return nil
}

// GetByID returns a non-deleted repository.
func (r *SourceRepoRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 WHERE sr.id = $1 AND sr.deleted_at IS NULL`, id)
	var repo model.SourceRepo
	if err := scanSourceRepo(row, &repo); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting source repository: %w", err)
	}
	return &repo, nil
}

// GetByNamespaceAndURL returns the non-deleted repository with url (compared
// case-insensitively, like the unique index) in a namespace.
func (r *SourceRepoRepository) GetByNamespaceAndURL(ctx context.Context, namespaceID uuid.UUID, url string) (*model.SourceRepo, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 WHERE sr.namespace_id = $1 AND lower(sr.url) = lower($2) AND sr.deleted_at IS NULL`, namespaceID, url)
	var repo model.SourceRepo
	if err := scanSourceRepo(row, &repo); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting source repository by url: %w", err)
	}
	return &repo, nil
}

// ListByNamespace returns a namespace's repositories by name. Archived ones
// are left out unless includeArchived is set.
func (r *SourceRepoRepository) ListByNamespace(ctx context.Context, namespaceID uuid.UUID, includeArchived bool) ([]model.SourceRepo, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 WHERE sr.namespace_id = $1 AND sr.deleted_at IS NULL AND ($2 OR sr.archived IS NOT TRUE)
		 ORDER BY lower(sr.name)`, namespaceID, includeArchived)
	if err != nil {
		return nil, fmt.Errorf("listing source repositories: %w", err)
	}
	return scanSourceRepoRows(rows)
}

// Update writes the fields a client can change (name, token) and the sync
// status the service resets alongside a token change.
func (r *SourceRepoRepository) Update(ctx context.Context, repo *model.SourceRepo) error {
	err := r.db.QueryRowContext(ctx,
		`UPDATE source_repositories
		 SET name = $2, token_enc = $3, sync_status = $4, sync_error = $5, updated_at = now()
		 WHERE id = $1 AND deleted_at IS NULL
		 RETURNING updated_at`,
		repo.ID, repo.Name, repo.TokenEnc, repo.SyncStatus, repo.SyncError,
	).Scan(&repo.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.ErrNotFound
		}
		return fmt.Errorf("updating source repository: %w", err)
	}
	return nil
}

// SoftDelete sets deleted_at; the repository's links stop showing everywhere.
func (r *SourceRepoRepository) SoftDelete(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE source_repositories SET deleted_at = now(), updated_at = now()
		 WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return fmt.Errorf("deleting source repository: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// RecordSync stores one sync attempt. Metadata is overwritten only when the
// attempt succeeded; a failure keeps the last good metadata.
func (r *SourceRepoRepository) RecordSync(ctx context.Context, id uuid.UUID, result model.SourceRepoSyncResult) error {
	var res sql.Result
	var err error
	syncedAt := result.SyncedAt.UTC()
	if m := result.Metadata; m != nil {
		res, err = r.db.ExecContext(ctx,
			`UPDATE source_repositories
			 SET full_name = NULLIF($2, ''), description = NULLIF($3, ''), default_branch = NULLIF($4, ''),
			     visibility = NULLIF($5, ''), archived = $6, stars = $7,
			     sync_status = $8, sync_error = $9, last_synced_at = $10, updated_at = now()
			 WHERE id = $1 AND deleted_at IS NULL`,
			id, m.FullName, m.Description, m.DefaultBranch, m.Visibility, m.Archived, m.Stars,
			result.Status, result.ErrorKey, syncedAt)
	} else {
		res, err = r.db.ExecContext(ctx,
			`UPDATE source_repositories
			 SET sync_status = $2, sync_error = $3, last_synced_at = $4, updated_at = now()
			 WHERE id = $1 AND deleted_at IS NULL`,
			id, result.Status, result.ErrorKey, syncedAt)
	}
	if err != nil {
		return fmt.Errorf("recording source repository sync: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// ListStale returns up to limit GitHub repositories, oldest first, last
// synced before staleBefore, or never synced and created before pendingBefore.
func (r *SourceRepoRepository) ListStale(ctx context.Context, staleBefore, pendingBefore time.Time, limit int) ([]model.SourceRepo, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 WHERE sr.deleted_at IS NULL AND sr.provider = $1
		   AND ((sr.last_synced_at IS NOT NULL AND sr.last_synced_at < $2)
		     OR (sr.last_synced_at IS NULL AND sr.created_at < $3))
		 ORDER BY COALESCE(sr.last_synced_at, sr.created_at)
		 LIMIT $4`,
		model.SourceRepoProviderGitHub, staleBefore.UTC(), pendingBefore.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("listing stale source repositories: %w", err)
	}
	return scanSourceRepoRows(rows)
}
```

- [ ] **Step 2: Create `api/internal/repository/project_source_repo.go`**

```go
package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ProjectSourceRepoRepository handles which catalog repositories a project uses.
type ProjectSourceRepoRepository struct {
	db *sql.DB
}

// NewProjectSourceRepoRepository creates a new ProjectSourceRepoRepository.
func NewProjectSourceRepoRepository(db *sql.DB) *ProjectSourceRepoRepository {
	return &ProjectSourceRepoRepository{db: db}
}

// Assign makes a repository available to a project. It reports false when
// the assignment already existed.
func (r *ProjectSourceRepoRepository) Assign(ctx context.Context, projectID, repoID uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO project_source_repositories (project_id, source_repository_id)
		 VALUES ($1, $2) ON CONFLICT DO NOTHING`, projectID, repoID)
	if err != nil {
		return false, fmt.Errorf("assigning source repository to project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	return n > 0, nil
}

// Unassign removes an assignment. Existing item links are kept.
func (r *ProjectSourceRepoRepository) Unassign(ctx context.Context, projectID, repoID uuid.UUID) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM project_source_repositories WHERE project_id = $1 AND source_repository_id = $2`,
		projectID, repoID)
	if err != nil {
		return fmt.Errorf("unassigning source repository from project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// IsAssigned reports whether a non-deleted repository is assigned to a project.
func (r *ProjectSourceRepoRepository) IsAssigned(ctx context.Context, projectID, repoID uuid.UUID) (bool, error) {
	var ok bool
	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS (
		   SELECT 1 FROM project_source_repositories psr
		   JOIN source_repositories sr ON sr.id = psr.source_repository_id AND sr.deleted_at IS NULL
		   WHERE psr.project_id = $1 AND psr.source_repository_id = $2)`,
		projectID, repoID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("checking source repository assignment: %w", err)
	}
	return ok, nil
}

// ListByProject returns the non-deleted repositories assigned to a project
// that belong to the project's current namespace, by name.
func (r *ProjectSourceRepoRepository) ListByProject(ctx context.Context, projectID uuid.UUID) ([]model.SourceRepo, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 JOIN project_source_repositories psr ON psr.source_repository_id = sr.id
		 JOIN projects p ON p.id = psr.project_id
		 WHERE psr.project_id = $1 AND sr.deleted_at IS NULL AND sr.namespace_id = p.namespace_id
		 ORDER BY lower(sr.name)`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing project source repositories: %w", err)
	}
	return scanSourceRepoRows(rows)
}

// UnassignAllForProject removes every assignment of a project (used when the
// project moves to another namespace).
func (r *ProjectSourceRepoRepository) UnassignAllForProject(ctx context.Context, projectID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx,
		`DELETE FROM project_source_repositories WHERE project_id = $1`, projectID); err != nil {
		return fmt.Errorf("clearing project source repositories: %w", err)
	}
	return nil
}
```

- [ ] **Step 3: Create `api/internal/repository/workitem_source_repo.go`**

```go
package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// WorkItemSourceRepoRepository handles work item <-> repository links.
type WorkItemSourceRepoRepository struct {
	db *sql.DB
}

// NewWorkItemSourceRepoRepository creates a new WorkItemSourceRepoRepository.
func NewWorkItemSourceRepoRepository(db *sql.DB) *WorkItemSourceRepoRepository {
	return &WorkItemSourceRepoRepository{db: db}
}

// Link links a repository to a work item. It reports false when the link
// already existed.
func (r *WorkItemSourceRepoRepository) Link(ctx context.Context, workItemID, repoID, userID uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO work_item_source_repositories (work_item_id, source_repository_id, created_by)
		 VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, workItemID, repoID, userID)
	if err != nil {
		return false, fmt.Errorf("linking source repository: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	return n > 0, nil
}

// LinkMany links several repositories to a work item in one statement.
func (r *WorkItemSourceRepoRepository) LinkMany(ctx context.Context, workItemID uuid.UUID, repoIDs []uuid.UUID, userID uuid.UUID) error {
	if len(repoIDs) == 0 {
		return nil
	}
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO work_item_source_repositories (work_item_id, source_repository_id, created_by)
		 SELECT $1, unnest($2::uuid[]), $3
		 ON CONFLICT DO NOTHING`, workItemID, pq.Array(repoIDs), userID); err != nil {
		return fmt.Errorf("linking source repositories: %w", err)
	}
	return nil
}

// Unlink removes a link.
func (r *WorkItemSourceRepoRepository) Unlink(ctx context.Context, workItemID, repoID uuid.UUID) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM work_item_source_repositories WHERE work_item_id = $1 AND source_repository_id = $2`,
		workItemID, repoID)
	if err != nil {
		return fmt.Errorf("unlinking source repository: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// ListByWorkItem returns a work item's links to non-deleted repositories, by
// name. Assigned reports whether the repository is still assigned to projectID.
func (r *WorkItemSourceRepoRepository) ListByWorkItem(ctx context.Context, workItemID, projectID uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+sourceRepoColumns+`, (psr.project_id IS NOT NULL), wsr.created_by, wsr.created_at
		 FROM work_item_source_repositories wsr
		 JOIN source_repositories sr ON sr.id = wsr.source_repository_id AND sr.deleted_at IS NULL
		 LEFT JOIN project_source_repositories psr
		   ON psr.source_repository_id = sr.id AND psr.project_id = $2
		 WHERE wsr.work_item_id = $1
		 ORDER BY lower(sr.name)`, workItemID, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing work item source repositories: %w", err)
	}
	defer rows.Close()

	var links []model.WorkItemSourceRepo
	for rows.Next() {
		var l model.WorkItemSourceRepo
		if err := scanSourceRepo(rows, &l.SourceRepo, &l.Assigned, &l.LinkedBy, &l.LinkedAt); err != nil {
			return nil, fmt.Errorf("scanning work item source repository row: %w", err)
		}
		l.LinkedAt = l.LinkedAt.UTC()
		links = append(links, l)
	}
	return links, rows.Err()
}
```

- [ ] **Step 4: Add the list filter** in `api/internal/repository/workitem.go`, directly after the closing `}` of the `// Milestone filter` block (before `// Labels filter`). The outer list and count queries both alias `work_items` as `wi` (lines ~210 and ~272), so `wi.id` resolves:

```go
	// Source repository filter. A link to a soft-deleted repository does not count.
	const linkedRepoExists = `EXISTS (SELECT 1 FROM work_item_source_repositories wsr
		JOIN source_repositories sr ON sr.id = wsr.source_repository_id AND sr.deleted_at IS NULL
		WHERE wsr.work_item_id = wi.id`
	if filter.SourceRepoNone && len(filter.SourceRepoIDs) > 0 {
		qb.add("(NOT "+linkedRepoExists+") OR "+linkedRepoExists+" AND wsr.source_repository_id = ANY(?)))",
			pq.Array(filter.SourceRepoIDs))
	} else if filter.SourceRepoNone {
		qb.addRaw("NOT " + linkedRepoExists + ")")
	} else if len(filter.SourceRepoIDs) > 0 {
		qb.add(linkedRepoExists+" AND wsr.source_repository_id = ANY(?))", pq.Array(filter.SourceRepoIDs))
	}
```

- [ ] **Step 5: Build, then run every new query against the dev database**

Run: `cd api && mise exec -- go build ./... && mise exec -- go vet ./internal/repository/`
Expected: no output.

Then run the following in `psql "$DATABASE_URL"` (with `.env` sourced). It uses a throwaway transaction and checks the SQL shapes before any service depends on them:

```sql
BEGIN;
INSERT INTO source_repositories (namespace_id, name, url, provider, created_by)
SELECT id, 'acme/api', 'https://github.com/acme/api', 'github', created_by FROM namespaces WHERE is_default;
-- the unique index is case-insensitive: this must fail with 23505
SAVEPOINT s; INSERT INTO source_repositories (namespace_id, name, url, provider, created_by)
SELECT id, 'x', 'https://GITHUB.com/acme/api', 'github', created_by FROM namespaces WHERE is_default;
ROLLBACK TO s;
SELECT count(*) FROM source_repositories sr WHERE sr.deleted_at IS NULL AND (true OR sr.archived IS NOT TRUE);
ROLLBACK;
```
Expected: the second insert fails with `duplicate key value violates unique constraint "idx_source_repositories_ns_url"`, and the count is 1.

- [ ] **Step 6: Commit**

```bash
git add api/internal/repository/source_repo.go api/internal/repository/project_source_repo.go api/internal/repository/workitem_source_repo.go api/internal/repository/workitem.go
git commit -m "Add source repository persistence and list filter"
```

---

### Task 6: `SourceRepoService` (catalog and project assignment)

**Files:**
- Create: `api/internal/service/source_repo.go`
- Create: `api/internal/service/source_repo_test.go`

Existing test helpers reused from the `service` package:
- `newMockNamespaceRepo()` (`.Create`) and `newMockNamespaceMemberRepo()` (`.Add`), from `namespace_test.go`.
- `newMockProjectRepo()` (`.Create`, which stores the pointer) and `newMockProjectMemberRepo()` (`.Add`), from `project_test.go`.
- `userAuthInfo()` (`project_test.go:405`).

- [ ] **Step 1: Write the failing tests**

`api/internal/service/source_repo_test.go`:

```go
package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// --- In-memory fakes for the source repository interfaces ---

type srFakeCatalog struct {
	repos   map[uuid.UUID]*model.SourceRepo
	deleted map[uuid.UUID]bool
}

func newSRFakeCatalog() *srFakeCatalog {
	return &srFakeCatalog{repos: map[uuid.UUID]*model.SourceRepo{}, deleted: map[uuid.UUID]bool{}}
}

func (f *srFakeCatalog) Create(_ context.Context, r *model.SourceRepo) error {
	for id, existing := range f.repos {
		if !f.deleted[id] && existing.NamespaceID == r.NamespaceID && strings.EqualFold(existing.URL, r.URL) {
			return model.ErrAlreadyExists
		}
	}
	r.CreatedAt, r.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	cp := *r
	f.repos[r.ID] = &cp
	return nil
}

func (f *srFakeCatalog) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	r, ok := f.repos[id]
	if !ok || f.deleted[id] {
		return nil, model.ErrNotFound
	}
	cp := *r
	return &cp, nil
}

func (f *srFakeCatalog) GetByNamespaceAndURL(_ context.Context, nsID uuid.UUID, url string) (*model.SourceRepo, error) {
	for id, r := range f.repos {
		if !f.deleted[id] && r.NamespaceID == nsID && strings.EqualFold(r.URL, url) {
			cp := *r
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *srFakeCatalog) ListByNamespace(_ context.Context, nsID uuid.UUID, includeArchived bool) ([]model.SourceRepo, error) {
	var out []model.SourceRepo
	for id, r := range f.repos {
		if f.deleted[id] || r.NamespaceID != nsID {
			continue
		}
		if !includeArchived && r.Archived != nil && *r.Archived {
			continue
		}
		out = append(out, *r)
	}
	return out, nil
}

func (f *srFakeCatalog) Update(_ context.Context, r *model.SourceRepo) error {
	if _, ok := f.repos[r.ID]; !ok || f.deleted[r.ID] {
		return model.ErrNotFound
	}
	cp := *r
	f.repos[r.ID] = &cp
	return nil
}

func (f *srFakeCatalog) SoftDelete(_ context.Context, id uuid.UUID) error {
	if _, ok := f.repos[id]; !ok || f.deleted[id] {
		return model.ErrNotFound
	}
	f.deleted[id] = true
	return nil
}

type srFakeAssignments struct {
	catalog *srFakeCatalog
	pairs   map[[2]uuid.UUID]bool // {projectID, repoID}
	cleared []uuid.UUID
}

func newSRFakeAssignments(c *srFakeCatalog) *srFakeAssignments {
	return &srFakeAssignments{catalog: c, pairs: map[[2]uuid.UUID]bool{}}
}

func (f *srFakeAssignments) Assign(_ context.Context, projectID, repoID uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{projectID, repoID}
	if f.pairs[key] {
		return false, nil
	}
	f.pairs[key] = true
	return true, nil
}

func (f *srFakeAssignments) Unassign(_ context.Context, projectID, repoID uuid.UUID) error {
	key := [2]uuid.UUID{projectID, repoID}
	if !f.pairs[key] {
		return model.ErrNotFound
	}
	delete(f.pairs, key)
	return nil
}

func (f *srFakeAssignments) IsAssigned(_ context.Context, projectID, repoID uuid.UUID) (bool, error) {
	return f.pairs[[2]uuid.UUID{projectID, repoID}] && !f.catalog.deleted[repoID], nil
}

func (f *srFakeAssignments) ListByProject(_ context.Context, projectID uuid.UUID) ([]model.SourceRepo, error) {
	var out []model.SourceRepo
	for key := range f.pairs {
		if key[0] != projectID || f.catalog.deleted[key[1]] {
			continue
		}
		if r, ok := f.catalog.repos[key[1]]; ok {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (f *srFakeAssignments) UnassignAllForProject(_ context.Context, projectID uuid.UUID) error {
	for key := range f.pairs {
		if key[0] == projectID {
			delete(f.pairs, key)
		}
	}
	f.cleared = append(f.cleared, projectID)
	return nil
}

type srFakeEncryptor struct{ err error }

func (f srFakeEncryptor) Encrypt(s string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return "enc(" + s + ")", nil
}

type srFakePublisher struct {
	subjects []string
	payloads []any
}

func (f *srFakePublisher) Publish(subject string, data any) error {
	f.subjects = append(f.subjects, subject)
	f.payloads = append(f.payloads, data)
	return nil
}

// --- Test environment ---

type srTestEnv struct {
	svc         *SourceRepoService
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	publisher   *srFakePublisher
	nsMembers   *mockNamespaceMemberRepo
	members     *mockProjectMemberRepo
	ns          *model.Namespace
	project     *model.Project
}

func newSRTestEnv(t *testing.T) *srTestEnv {
	t.Helper()
	ctx := context.Background()
	e := &srTestEnv{catalog: newSRFakeCatalog(), publisher: &srFakePublisher{}}
	e.assignments = newSRFakeAssignments(e.catalog)

	nsRepo := newMockNamespaceRepo()
	e.nsMembers = newMockNamespaceMemberRepo()
	projects := newMockProjectRepo()
	e.members = newMockProjectMemberRepo()

	e.ns = &model.Namespace{ID: uuid.New(), Slug: "acme", DisplayName: "Acme"}
	nsRepo.Create(ctx, e.ns)
	e.project = &model.Project{ID: uuid.New(), Key: "TEST", Name: "Test", NamespaceID: &e.ns.ID}
	projects.Create(ctx, e.project)

	e.svc = NewSourceRepoService(SourceRepoDeps{
		Repos:       e.catalog,
		Assignments: e.assignments,
		Namespaces:  nsRepo,
		NSMembers:   e.nsMembers,
		Projects:    projects,
		Members:     e.members,
		Encryptor:   srFakeEncryptor{},
	})
	e.svc.SetPublisher(e.publisher)
	return e
}

// nsUser returns a user holding role in the env namespace ("" = not a member).
func (e *srTestEnv) nsUser(role string) *model.AuthInfo {
	info := userAuthInfo()
	if role != "" {
		e.nsMembers.Add(context.Background(), &model.NamespaceMember{NamespaceID: e.ns.ID, UserID: info.UserID, Role: role})
	}
	return info
}

// projectUser returns a user holding role in the env project.
func (e *srTestEnv) projectUser(role string) *model.AuthInfo {
	info := userAuthInfo()
	e.members.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: e.project.ID, UserID: info.UserID, Role: role})
	return info
}

// seedRepo stores a GitHub repository directly in a namespace's catalog.
func (e *srTestEnv) seedRepo(t *testing.T, nsID uuid.UUID, url string) *model.SourceRepo {
	t.Helper()
	r := &model.SourceRepo{ID: uuid.New(), NamespaceID: nsID, Name: url, URL: url,
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
	if err := e.catalog.Create(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return r
}

func srErrKey(err error) string {
	key, _ := model.ErrorKey(err)
	return key
}

func strPtrSR(s string) *string { return &s }

// --- Catalog ---

func TestCreateNamespaceRepo_NormalizesEncryptsAndPublishes(t *testing.T) {
	e := newSRTestEnv(t)
	info := e.nsUser(model.NamespaceRoleOwner)

	repo, err := e.svc.CreateNamespaceRepo(context.Background(), info, "acme", CreateSourceRepoInput{
		URL: "git@github.com:acme/api.git", Token: strPtrSR("  tok  "),
	})
	if err != nil {
		t.Fatalf("CreateNamespaceRepo: %v", err)
	}
	if repo.URL != "https://github.com/acme/api" || repo.Name != "acme/api" || repo.Provider != model.SourceRepoProviderGitHub {
		t.Fatalf("unexpected repo %+v", repo)
	}
	if repo.SyncStatus != model.SourceRepoSyncPending {
		t.Fatalf("sync status = %q", repo.SyncStatus)
	}
	if repo.TokenEnc == nil || *repo.TokenEnc != "enc(tok)" {
		t.Fatalf("token not encrypted: %v", repo.TokenEnc)
	}
	if len(e.publisher.subjects) != 1 || e.publisher.subjects[0] != model.EventRepositorySync {
		t.Fatalf("published %v", e.publisher.subjects)
	}
	if evt := e.publisher.payloads[0].(model.RepositorySyncEvent); evt.RepositoryID != repo.ID {
		t.Fatalf("payload = %+v", evt)
	}
}

func TestCreateNamespaceRepo_GenericIsUnsupportedAndNotPublished(t *testing.T) {
	e := newSRTestEnv(t)
	repo, err := e.svc.CreateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleAdmin), "acme",
		CreateSourceRepoInput{URL: "https://gitlab.com/acme/api", Name: strPtrSR("API")})
	if err != nil {
		t.Fatal(err)
	}
	if repo.Provider != model.SourceRepoProviderGeneric || repo.SyncStatus != model.SourceRepoSyncUnsupported || repo.Name != "API" {
		t.Fatalf("unexpected repo %+v", repo)
	}
	if len(e.publisher.subjects) != 0 {
		t.Fatalf("generic repo published %v", e.publisher.subjects)
	}
}

func TestCreateNamespaceRepo_ValidationErrors(t *testing.T) {
	cases := []struct {
		name  string
		input CreateSourceRepoInput
		key   string
	}{
		{"invalid url", CreateSourceRepoInput{URL: "not a url"}, "repo_url_invalid"},
		{"token on generic", CreateSourceRepoInput{URL: "https://gitlab.com/a/b", Token: strPtrSR("t")}, "repo_token_unsupported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newSRTestEnv(t)
			_, err := e.svc.CreateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", tc.input)
			if !errors.Is(err, model.ErrValidation) || srErrKey(err) != tc.key {
				t.Fatalf("error = %v (key %q), want key %q", err, srErrKey(err), tc.key)
			}
		})
	}
}

func TestCreateNamespaceRepo_DuplicateURL(t *testing.T) {
	e := newSRTestEnv(t)
	info := e.nsUser(model.NamespaceRoleOwner)
	if _, err := e.svc.CreateNamespaceRepo(context.Background(), info, "acme", CreateSourceRepoInput{URL: "https://github.com/acme/api"}); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.CreateNamespaceRepo(context.Background(), info, "acme", CreateSourceRepoInput{URL: "https://github.com/acme/api.git"})
	if !errors.Is(err, model.ErrAlreadyExists) || srErrKey(err) != "repo_url_in_use" {
		t.Fatalf("error = %v", err)
	}
}

func TestCreateNamespaceRepo_Authorization(t *testing.T) {
	cases := []struct {
		name string
		info func(e *srTestEnv) *model.AuthInfo
		want error
	}{
		{"member forbidden", func(e *srTestEnv) *model.AuthInfo { return e.nsUser(model.NamespaceRoleMember) }, model.ErrForbidden},
		{"non-member not found", func(e *srTestEnv) *model.AuthInfo { return e.nsUser("") }, model.ErrNotFound},
		{"system admin allowed", func(e *srTestEnv) *model.AuthInfo {
			info := e.nsUser("")
			info.GlobalRole = model.RoleAdmin
			return info
		}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newSRTestEnv(t)
			_, err := e.svc.CreateNamespaceRepo(context.Background(), tc.info(e), "acme", CreateSourceRepoInput{URL: "https://github.com/a/b"})
			if (tc.want == nil && err != nil) || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCreateNamespaceRepo_EncryptFailure(t *testing.T) {
	e := newSRTestEnv(t)
	e.svc.encryptor = srFakeEncryptor{err: errors.New("boom")}
	_, err := e.svc.CreateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme",
		CreateSourceRepoInput{URL: "https://github.com/a/b", Token: strPtrSR("t")})
	if err == nil || !strings.Contains(err.Error(), "encrypting repository token") {
		t.Fatalf("error = %v", err)
	}
}

func TestListNamespaceRepos_MemberReadsAndArchivedHidden(t *testing.T) {
	e := newSRTestEnv(t)
	e.seedRepo(t, e.ns.ID, "https://github.com/a/live")
	archived := e.seedRepo(t, e.ns.ID, "https://github.com/a/old")
	yes := true
	e.catalog.repos[archived.ID].Archived = &yes
	info := e.nsUser(model.NamespaceRoleMember)

	got, err := e.svc.ListNamespaceRepos(context.Background(), info, "acme", false)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %d repos, err %v", len(got), err)
	}
	all, _ := e.svc.ListNamespaceRepos(context.Background(), info, "acme", true)
	if len(all) != 2 {
		t.Fatalf("include archived: got %d", len(all))
	}
}

func TestGetNamespaceRepo_OtherNamespaceIsNotFound(t *testing.T) {
	e := newSRTestEnv(t)
	foreign := e.seedRepo(t, uuid.New(), "https://github.com/x/y")
	_, err := e.svc.GetNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", foreign.ID)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("error = %v", err)
	}
}

func TestUpdateNamespaceRepo_TokenChangeResetsStatusAndPublishes(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.catalog.repos[repo.ID].SyncStatus = model.SourceRepoSyncError
	e.catalog.repos[repo.ID].SyncError = strPtrSR(model.SourceRepoErrAuthFailed)

	got, err := e.svc.UpdateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", repo.ID,
		UpdateSourceRepoInput{Token: strPtrSR("new")})
	if err != nil {
		t.Fatal(err)
	}
	if got.TokenEnc == nil || *got.TokenEnc != "enc(new)" || got.SyncStatus != model.SourceRepoSyncPending || got.SyncError != nil {
		t.Fatalf("unexpected repo %+v", got)
	}
	if len(e.publisher.subjects) != 1 {
		t.Fatalf("published %d events", len(e.publisher.subjects))
	}
}

func TestUpdateNamespaceRepo_ClearTokenAndRename(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.catalog.repos[repo.ID].TokenEnc = strPtrSR("enc(old)")
	info := e.nsUser(model.NamespaceRoleAdmin)

	got, err := e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID, UpdateSourceRepoInput{Token: strPtrSR("")})
	if err != nil || got.TokenEnc != nil {
		t.Fatalf("clear token: %+v, %v", got, err)
	}
	published := len(e.publisher.subjects)

	got, err = e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID, UpdateSourceRepoInput{Name: strPtrSR("   ")})
	if err != nil || got.Name != "a/b" {
		t.Fatalf("blank rename should restore the default name: %+v, %v", got, err)
	}
	if len(e.publisher.subjects) != published {
		t.Fatal("a rename must not publish a sync")
	}
}

func TestUpdateNamespaceRepo_TokenOnGenericRejected(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://gitlab.com/a/b")
	e.catalog.repos[repo.ID].Provider = model.SourceRepoProviderGeneric
	_, err := e.svc.UpdateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", repo.ID,
		UpdateSourceRepoInput{Token: strPtrSR("t")})
	if srErrKey(err) != "repo_token_unsupported" {
		t.Fatalf("error = %v", err)
	}
}

func TestDeleteNamespaceRepo_SoftDeletes(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	info := e.nsUser(model.NamespaceRoleOwner)
	if err := e.svc.DeleteNamespaceRepo(context.Background(), info, "acme", repo.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.GetNamespaceRepo(context.Background(), info, "acme", repo.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("deleted repo still readable: %v", err)
	}
}

func TestSyncNamespaceRepo(t *testing.T) {
	e := newSRTestEnv(t)
	info := e.nsUser(model.NamespaceRoleOwner)
	gh := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.catalog.repos[gh.ID].SyncError = strPtrSR(model.SourceRepoErrFetchFailed)
	if err := e.svc.SyncNamespaceRepo(context.Background(), info, "acme", gh.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.publisher.subjects) != 1 {
		t.Fatalf("published %v", e.publisher.subjects)
	}
	if got := e.catalog.repos[gh.ID]; got.SyncStatus != model.SourceRepoSyncPending || got.SyncError != nil {
		t.Fatalf("a manual sync must mark the repo pending: %+v", got)
	}

	generic := e.seedRepo(t, e.ns.ID, "https://gitlab.com/a/b")
	e.catalog.repos[generic.ID].Provider = model.SourceRepoProviderGeneric
	if err := e.svc.SyncNamespaceRepo(context.Background(), info, "acme", generic.ID); srErrKey(err) != "repo_sync_unsupported" {
		t.Fatalf("error = %v", err)
	}
}

// --- Project assignment ---

func TestAssignProjectRepo_IdempotentAndListed(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	info := e.projectUser(model.ProjectRoleAdmin)

	_, created, err := e.svc.AssignProjectRepo(context.Background(), info, "TEST", repo.ID)
	if err != nil || !created {
		t.Fatalf("first assign: created=%v err=%v", created, err)
	}
	_, created, err = e.svc.AssignProjectRepo(context.Background(), info, "TEST", repo.ID)
	if err != nil || created {
		t.Fatalf("second assign: created=%v err=%v", created, err)
	}
	listed, err := e.svc.ListProjectRepos(context.Background(), e.projectUser(model.ProjectRoleViewer), "TEST")
	if err != nil || len(listed) != 1 {
		t.Fatalf("viewer list: %d repos, err %v", len(listed), err)
	}
}

func TestAssignProjectRepo_Rejections(t *testing.T) {
	e := newSRTestEnv(t)
	foreign := e.seedRepo(t, uuid.New(), "https://github.com/x/y")
	own := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")

	_, _, err := e.svc.AssignProjectRepo(context.Background(), e.projectUser(model.ProjectRoleOwner), "TEST", foreign.ID)
	if srErrKey(err) != "repo_not_in_namespace" {
		t.Fatalf("foreign repo: %v", err)
	}
	_, _, err = e.svc.AssignProjectRepo(context.Background(), e.projectUser(model.ProjectRoleMember), "TEST", own.ID)
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	_, _, err = e.svc.AssignProjectRepo(context.Background(), e.projectUser(model.ProjectRoleOwner), "TEST", uuid.New())
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown repo: %v", err)
	}
}

func TestListAvailableProjectRepos_ExcludesAssigned(t *testing.T) {
	e := newSRTestEnv(t)
	assigned := e.seedRepo(t, e.ns.ID, "https://github.com/a/one")
	free := e.seedRepo(t, e.ns.ID, "https://github.com/a/two")
	info := e.projectUser(model.ProjectRoleOwner)
	if _, _, err := e.svc.AssignProjectRepo(context.Background(), info, "TEST", assigned.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.ListAvailableProjectRepos(context.Background(), info, "TEST")
	if err != nil || len(got) != 1 || got[0].ID != free.ID {
		t.Fatalf("available = %+v, err %v", got, err)
	}
	if _, err := e.svc.ListAvailableProjectRepos(context.Background(), e.projectUser(model.ProjectRoleMember), "TEST"); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("member must not browse the catalog: %v", err)
	}
}

func TestUnassignProjectRepo(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	info := e.projectUser(model.ProjectRoleOwner)
	if _, _, err := e.svc.AssignProjectRepo(context.Background(), info, "TEST", repo.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.UnassignProjectRepo(context.Background(), info, "TEST", repo.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.UnassignProjectRepo(context.Background(), info, "TEST", repo.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("second unassign: %v", err)
	}
}
```

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/service/ -run 'NamespaceRepo|ProjectRepo' -v`
Expected: FAIL (build error: `undefined: SourceRepoService`).

- [ ] **Step 3: Implement `api/internal/service/source_repo.go`**

```go
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

// SourceRepoRepository defines persistence for the namespace repository catalog.
type SourceRepoRepository interface {
	Create(ctx context.Context, repo *model.SourceRepo) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error)
	GetByNamespaceAndURL(ctx context.Context, namespaceID uuid.UUID, url string) (*model.SourceRepo, error)
	ListByNamespace(ctx context.Context, namespaceID uuid.UUID, includeArchived bool) ([]model.SourceRepo, error)
	Update(ctx context.Context, repo *model.SourceRepo) error
	SoftDelete(ctx context.Context, id uuid.UUID) error
}

// ProjectSourceRepoRepository defines persistence for project repository assignments.
type ProjectSourceRepoRepository interface {
	Assign(ctx context.Context, projectID, repoID uuid.UUID) (bool, error)
	Unassign(ctx context.Context, projectID, repoID uuid.UUID) error
	IsAssigned(ctx context.Context, projectID, repoID uuid.UUID) (bool, error)
	ListByProject(ctx context.Context, projectID uuid.UUID) ([]model.SourceRepo, error)
	UnassignAllForProject(ctx context.Context, projectID uuid.UUID) error
}

// SourceRepoNamespaceLookup resolves a namespace slug.
type SourceRepoNamespaceLookup interface {
	GetBySlug(ctx context.Context, slug string) (*model.Namespace, error)
}

// SourceRepoNamespaceMembers looks up a user's namespace membership.
type SourceRepoNamespaceMembers interface {
	GetByNamespaceAndUser(ctx context.Context, namespaceID, userID uuid.UUID) (*model.NamespaceMember, error)
}

// SourceRepoProjectLookup resolves a project key in the request's namespace.
type SourceRepoProjectLookup interface {
	GetByKey(ctx context.Context, key string) (*model.Project, error)
}

// SourceRepoProjectMembers looks up a user's project membership.
type SourceRepoProjectMembers interface {
	GetByProjectAndUser(ctx context.Context, projectID, userID uuid.UUID) (*model.ProjectMember, error)
}

// SourceRepoEncryptor encrypts repository access tokens (crypto.Encryptor).
type SourceRepoEncryptor interface {
	Encrypt(plaintext string) (string, error)
}

// SourceRepoDeps groups SourceRepoService's dependencies.
type SourceRepoDeps struct {
	Repos       SourceRepoRepository
	Assignments ProjectSourceRepoRepository
	Namespaces  SourceRepoNamespaceLookup
	NSMembers   SourceRepoNamespaceMembers
	Projects    SourceRepoProjectLookup
	Members     SourceRepoProjectMembers
	Encryptor   SourceRepoEncryptor
}

// SourceRepoService manages namespace repository catalogs and project
// assignments. Namespace owners/admins manage the catalog; project
// owners/admins choose which catalog repositories their project uses.
type SourceRepoService struct {
	repos       SourceRepoRepository
	assignments ProjectSourceRepoRepository
	namespaces  SourceRepoNamespaceLookup
	nsMembers   SourceRepoNamespaceMembers
	projects    SourceRepoProjectLookup
	members     SourceRepoProjectMembers
	encryptor   SourceRepoEncryptor
	publisher   EventPublisher
}

// NewSourceRepoService creates a SourceRepoService.
func NewSourceRepoService(d SourceRepoDeps) *SourceRepoService {
	return &SourceRepoService{
		repos:       d.Repos,
		assignments: d.Assignments,
		namespaces:  d.Namespaces,
		nsMembers:   d.NSMembers,
		projects:    d.Projects,
		members:     d.Members,
		encryptor:   d.Encryptor,
	}
}

// SetPublisher configures the publisher for repository.sync events.
func (s *SourceRepoService) SetPublisher(p EventPublisher) {
	s.publisher = p
}

// CreateSourceRepoInput is the input for registering a repository.
type CreateSourceRepoInput struct {
	URL   string
	Name  *string // nil or blank = the URL path ("owner/repo")
	Token *string // nil or blank = no token
}

// UpdateSourceRepoInput is the input for editing a repository. A nil field
// is left unchanged; Token "" clears the stored token.
type UpdateSourceRepoInput struct {
	Name  *string
	Token *string
}

func errRepoURLInvalid() error {
	return model.NewKeyedError(model.ErrValidation, "repo_url_invalid",
		"repository URL must be an https, http or ssh URL with a repository path", nil)
}

func errRepoURLInUse(url string) error {
	return model.NewKeyedError(model.ErrAlreadyExists, "repo_url_in_use",
		fmt.Sprintf("repository %q is already registered in this namespace", url), map[string]string{"url": url})
}

func errRepoTokenUnsupported() error {
	return model.NewKeyedError(model.ErrValidation, "repo_token_unsupported",
		"access tokens are only supported for GitHub repositories", nil)
}

func errRepoNotInNamespace() error {
	return model.NewKeyedError(model.ErrValidation, "repo_not_in_namespace",
		"repository does not belong to this project's namespace", nil)
}

// --- Catalog ---

// ListNamespaceRepos returns a namespace's catalog. Requires namespace membership.
func (s *SourceRepoService) ListNamespaceRepos(ctx context.Context, info *model.AuthInfo, slug string, includeArchived bool) ([]model.SourceRepo, error) {
	ns, err := s.namespaceFor(ctx, info, slug)
	if err != nil {
		return nil, err
	}
	repos, err := s.repos.ListByNamespace(ctx, ns.ID, includeArchived)
	if err != nil {
		return nil, fmt.Errorf("listing source repositories: %w", err)
	}
	return repos, nil
}

// GetNamespaceRepo returns one catalog repository. Requires namespace membership.
func (s *SourceRepoService) GetNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*model.SourceRepo, error) {
	ns, err := s.namespaceFor(ctx, info, slug)
	if err != nil {
		return nil, err
	}
	return s.repoInNamespace(ctx, ns.ID, repoID)
}

// CreateNamespaceRepo registers a repository. Requires namespace owner/admin.
func (s *SourceRepoService) CreateNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, input CreateSourceRepoInput) (*model.SourceRepo, error) {
	ns, err := s.namespaceFor(ctx, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return nil, err
	}

	normalized, provider, err := vcs.Normalize(input.URL)
	if err != nil {
		return nil, errRepoURLInvalid()
	}
	existing, err := s.repos.GetByNamespaceAndURL(ctx, ns.ID, normalized)
	if err == nil && existing != nil {
		return nil, errRepoURLInUse(normalized)
	}
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return nil, fmt.Errorf("checking repository URL: %w", err)
	}

	repo := &model.SourceRepo{
		ID:          uuid.New(),
		NamespaceID: ns.ID,
		Name:        vcs.DefaultName(normalized),
		URL:         normalized,
		Provider:    provider,
		SyncStatus:  model.SourceRepoSyncPending,
		CreatedBy:   info.UserID,
	}
	if provider != model.SourceRepoProviderGitHub {
		repo.SyncStatus = model.SourceRepoSyncUnsupported
	}
	if input.Name != nil && strings.TrimSpace(*input.Name) != "" {
		repo.Name = strings.TrimSpace(*input.Name)
	}
	if token := trimmedToken(input.Token); token != "" {
		if provider != model.SourceRepoProviderGitHub {
			return nil, errRepoTokenUnsupported()
		}
		enc, err := s.encryptor.Encrypt(token)
		if err != nil {
			return nil, fmt.Errorf("encrypting repository token: %w", err)
		}
		repo.TokenEnc = &enc
	}

	if err := s.repos.Create(ctx, repo); err != nil {
		if errors.Is(err, model.ErrAlreadyExists) {
			return nil, errRepoURLInUse(normalized)
		}
		return nil, fmt.Errorf("creating source repository: %w", err)
	}

	log.Ctx(ctx).Info().
		Str("repository_id", repo.ID.String()).
		Str("namespace_id", ns.ID.String()).
		Str("provider", provider).
		Msg("source repository registered")

	s.publishSync(ctx, repo)
	return repo, nil
}

// UpdateNamespaceRepo renames a repository or changes its token. A token
// change resets the sync status and queues a sync. Requires namespace owner/admin.
func (s *SourceRepoService) UpdateNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID, input UpdateSourceRepoInput) (*model.SourceRepo, error) {
	ns, err := s.namespaceFor(ctx, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return nil, err
	}
	repo, err := s.repoInNamespace(ctx, ns.ID, repoID)
	if err != nil {
		return nil, err
	}

	if input.Name != nil {
		repo.Name = strings.TrimSpace(*input.Name)
		if repo.Name == "" {
			repo.Name = vcs.DefaultName(repo.URL)
		}
	}

	tokenChanged := false
	if input.Token != nil {
		token := strings.TrimSpace(*input.Token)
		switch {
		case token == "":
			tokenChanged = repo.TokenEnc != nil
			repo.TokenEnc = nil
		case repo.Provider != model.SourceRepoProviderGitHub:
			return nil, errRepoTokenUnsupported()
		default:
			enc, err := s.encryptor.Encrypt(token)
			if err != nil {
				return nil, fmt.Errorf("encrypting repository token: %w", err)
			}
			repo.TokenEnc = &enc
			tokenChanged = true
		}
	}
	if tokenChanged && repo.Provider == model.SourceRepoProviderGitHub {
		repo.SyncStatus = model.SourceRepoSyncPending
		repo.SyncError = nil
	}

	if err := s.repos.Update(ctx, repo); err != nil {
		return nil, fmt.Errorf("updating source repository: %w", err)
	}
	if tokenChanged {
		s.publishSync(ctx, repo)
	}
	return repo, nil
}

// DeleteNamespaceRepo soft-deletes a repository, hiding its links
// everywhere. Requires namespace owner/admin.
func (s *SourceRepoService) DeleteNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) error {
	ns, err := s.namespaceFor(ctx, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return err
	}
	if _, err := s.repoInNamespace(ctx, ns.ID, repoID); err != nil {
		return err
	}
	if err := s.repos.SoftDelete(ctx, repoID); err != nil {
		return fmt.Errorf("deleting source repository: %w", err)
	}
	log.Ctx(ctx).Info().Str("repository_id", repoID.String()).Msg("source repository deleted")
	return nil
}

// SyncNamespaceRepo marks a repository pending and queues a metadata sync,
// so clients polling while a repository is pending see the refresh land.
// Requires namespace owner/admin.
func (s *SourceRepoService) SyncNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) error {
	ns, err := s.namespaceFor(ctx, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return err
	}
	repo, err := s.repoInNamespace(ctx, ns.ID, repoID)
	if err != nil {
		return err
	}
	if repo.Provider != model.SourceRepoProviderGitHub {
		return model.NewKeyedError(model.ErrValidation, "repo_sync_unsupported",
			"metadata can only be fetched for GitHub repositories", nil)
	}
	repo.SyncStatus = model.SourceRepoSyncPending
	repo.SyncError = nil
	if err := s.repos.Update(ctx, repo); err != nil {
		return fmt.Errorf("marking source repository pending: %w", err)
	}
	s.publishSync(ctx, repo)
	return nil
}

// --- Project assignment ---

// ListProjectRepos returns the repositories assigned to a project. Requires
// project membership.
func (s *SourceRepoService) ListProjectRepos(ctx context.Context, info *model.AuthInfo, projectKey string) ([]model.SourceRepo, error) {
	project, err := s.projectFor(ctx, info, projectKey)
	if err != nil {
		return nil, err
	}
	repos, err := s.assignments.ListByProject(ctx, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing project repositories: %w", err)
	}
	return repos, nil
}

// ListAvailableProjectRepos returns the project namespace's catalog minus the
// repositories already assigned. Requires project owner/admin, so project
// admins can choose repositories without being namespace members.
func (s *SourceRepoService) ListAvailableProjectRepos(ctx context.Context, info *model.AuthInfo, projectKey string) ([]model.SourceRepo, error) {
	project, err := s.projectFor(ctx, info, projectKey, model.ProjectRoleOwner, model.ProjectRoleAdmin)
	if err != nil {
		return nil, err
	}
	if project.NamespaceID == nil {
		return []model.SourceRepo{}, nil
	}
	all, err := s.repos.ListByNamespace(ctx, *project.NamespaceID, false)
	if err != nil {
		return nil, fmt.Errorf("listing namespace repositories: %w", err)
	}
	assigned, err := s.assignments.ListByProject(ctx, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing project repositories: %w", err)
	}
	taken := make(map[uuid.UUID]bool, len(assigned))
	for _, r := range assigned {
		taken[r.ID] = true
	}
	available := make([]model.SourceRepo, 0, len(all))
	for _, r := range all {
		if !taken[r.ID] {
			available = append(available, r)
		}
	}
	return available, nil
}

// AssignProjectRepo makes a catalog repository available to a project. It
// reports false when it already was. Requires project owner/admin.
func (s *SourceRepoService) AssignProjectRepo(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID) (*model.SourceRepo, bool, error) {
	project, err := s.projectFor(ctx, info, projectKey, model.ProjectRoleOwner, model.ProjectRoleAdmin)
	if err != nil {
		return nil, false, err
	}
	repo, err := s.repos.GetByID(ctx, repoID)
	if err != nil {
		return nil, false, fmt.Errorf("loading source repository: %w", err)
	}
	if project.NamespaceID == nil || *project.NamespaceID != repo.NamespaceID {
		return nil, false, errRepoNotInNamespace()
	}
	created, err := s.assignments.Assign(ctx, project.ID, repo.ID)
	if err != nil {
		return nil, false, fmt.Errorf("assigning source repository: %w", err)
	}
	return repo, created, nil
}

// UnassignProjectRepo stops a repository being linkable from a project.
// Existing links stay. Requires project owner/admin.
func (s *SourceRepoService) UnassignProjectRepo(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID) error {
	project, err := s.projectFor(ctx, info, projectKey, model.ProjectRoleOwner, model.ProjectRoleAdmin)
	if err != nil {
		return err
	}
	if err := s.assignments.Unassign(ctx, project.ID, repoID); err != nil {
		return fmt.Errorf("unassigning source repository: %w", err)
	}
	return nil
}

// --- helpers ---

// namespaceFor resolves slug and checks the caller is a namespace member
// holding one of roles (any role when none are given). System admins pass.
func (s *SourceRepoService) namespaceFor(ctx context.Context, info *model.AuthInfo, slug string, roles ...string) (*model.Namespace, error) {
	ns, err := s.namespaces.GetBySlug(ctx, slug)
	if err != nil {
		return nil, fmt.Errorf("resolving namespace: %w", err)
	}
	if info.GlobalRole == model.RoleAdmin {
		return ns, nil
	}
	member, err := s.nsMembers.GetByNamespaceAndUser(ctx, ns.ID, info.UserID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("checking namespace membership: %w", err)
	}
	if !hasRole(member.Role, roles) {
		return nil, model.ErrForbidden
	}
	return ns, nil
}

// projectFor resolves projectKey and checks the caller is a project member
// holding one of roles (any role when none are given). System admins pass.
func (s *SourceRepoService) projectFor(ctx context.Context, info *model.AuthInfo, projectKey string, roles ...string) (*model.Project, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, fmt.Errorf("resolving project: %w", err)
	}
	if info.GlobalRole == model.RoleAdmin {
		return project, nil
	}
	member, err := s.members.GetByProjectAndUser(ctx, project.ID, info.UserID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("checking project membership: %w", err)
	}
	if !hasRole(member.Role, roles) {
		return nil, model.ErrForbidden
	}
	return project, nil
}

func hasRole(role string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, r := range allowed {
		if role == r {
			return true
		}
	}
	return false
}

// repoInNamespace loads a repository, reporting ErrNotFound when it belongs
// to another namespace so IDs from elsewhere reveal nothing.
func (s *SourceRepoService) repoInNamespace(ctx context.Context, namespaceID, repoID uuid.UUID) (*model.SourceRepo, error) {
	repo, err := s.repos.GetByID(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("loading source repository: %w", err)
	}
	if repo.NamespaceID != namespaceID {
		return nil, model.ErrNotFound
	}
	return repo, nil
}

func trimmedToken(token *string) string {
	if token == nil {
		return ""
	}
	return strings.TrimSpace(*token)
}

// publishSync queues a metadata fetch. The payload holds only the ID.
func (s *SourceRepoService) publishSync(ctx context.Context, repo *model.SourceRepo) {
	if s.publisher == nil || repo.Provider != model.SourceRepoProviderGitHub {
		return
	}
	if err := s.publisher.Publish(model.EventRepositorySync, model.RepositorySyncEvent{RepositoryID: repo.ID}); err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("repository_id", repo.ID.String()).Msg("failed to publish repository sync")
	}
}
```

- [ ] **Step 4: Run the tests**

Run: `cd api && mise exec -- go test ./internal/service/ -run 'NamespaceRepo|ProjectRepo' -v -race`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/source_repo.go api/internal/service/source_repo_test.go
git commit -m "Add source repository catalog and project assignment service"
```

---

### Task 7: Work item links in `WorkItemService`

**Files:**
- Create: `api/internal/service/workitem_source_repo.go`
- Create: `api/internal/service/workitem_source_repo_test.go`
- Modify: `api/internal/service/workitem.go`:
  - the `WorkItemService` struct (lines ~204-226)
  - the options block (after `WithEmbedCache`)
  - `CreateWorkItemInput` (lines ~106-123)
  - `Create`: after the milestone validation (`// Validate milestone belongs to this project`) and after the `// Bulk-insert watchers specified at creation time` loop

Existing test helpers reused: `newTestWorkItemSetup()` (fields `svc`, `eventRepo`, `projectRepo`, `memberRepo`), `setupProjectWithMember(...)` (returns the stored `*model.Project`, key `TEST`), `validCreateInput()` and `userAuthInfo()`. `eventRepo.events` is `map[uuid.UUID][]model.WorkItemEvent`. The fakes `srFakeCatalog` and `srFakeAssignments` come from Task 6's test file, which is in the same package.

- [ ] **Step 1: Write the failing tests**

`api/internal/service/workitem_source_repo_test.go`:

```go
package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type srFakeLinks struct {
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	links       map[[2]uuid.UUID]model.WorkItemSourceRepo // {workItemID, repoID}
	linkManyErr error
}

func newSRFakeLinks(c *srFakeCatalog, a *srFakeAssignments) *srFakeLinks {
	return &srFakeLinks{catalog: c, assignments: a, links: map[[2]uuid.UUID]model.WorkItemSourceRepo{}}
}

func (f *srFakeLinks) Link(_ context.Context, itemID, repoID, userID uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{itemID, repoID}
	if _, ok := f.links[key]; ok {
		return false, nil
	}
	f.links[key] = model.WorkItemSourceRepo{LinkedBy: userID, LinkedAt: time.Now().UTC()}
	return true, nil
}

func (f *srFakeLinks) LinkMany(ctx context.Context, itemID uuid.UUID, repoIDs []uuid.UUID, userID uuid.UUID) error {
	if f.linkManyErr != nil {
		return f.linkManyErr
	}
	for _, id := range repoIDs {
		f.Link(ctx, itemID, id, userID)
	}
	return nil
}

func (f *srFakeLinks) Unlink(_ context.Context, itemID, repoID uuid.UUID) error {
	key := [2]uuid.UUID{itemID, repoID}
	if _, ok := f.links[key]; !ok {
		return model.ErrNotFound
	}
	delete(f.links, key)
	return nil
}

func (f *srFakeLinks) ListByWorkItem(_ context.Context, itemID, projectID uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	var out []model.WorkItemSourceRepo
	for key, l := range f.links {
		repo, ok := f.catalog.repos[key[1]]
		if key[0] != itemID || !ok || f.catalog.deleted[key[1]] {
			continue
		}
		l.SourceRepo = *repo
		l.Assigned = f.assignments.pairs[[2]uuid.UUID{projectID, key[1]}]
		out = append(out, l)
	}
	return out, nil
}

type srItemEnv struct {
	s           *testWorkItemSetup
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	links       *srFakeLinks
	project     *model.Project
	owner       *model.AuthInfo
	repo        *model.SourceRepo
}

// newSRItemEnv wires source repositories into a work item service, with a
// project in a namespace and one repository assigned to it.
func newSRItemEnv(t *testing.T) *srItemEnv {
	t.Helper()
	e := &srItemEnv{s: newTestWorkItemSetup(), catalog: newSRFakeCatalog()}
	e.assignments = newSRFakeAssignments(e.catalog)
	e.links = newSRFakeLinks(e.catalog, e.assignments)
	WithSourceRepos(e.links, e.catalog, e.assignments)(e.s.svc)

	e.owner = userAuthInfo()
	e.project = setupProjectWithMember(t, e.s.projectRepo, e.s.memberRepo, e.owner, model.ProjectRoleOwner)
	nsID := uuid.New()
	e.project.NamespaceID = &nsID

	e.repo = &model.SourceRepo{ID: uuid.New(), NamespaceID: nsID, Name: "acme/api", URL: "https://github.com/acme/api",
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
	e.catalog.Create(context.Background(), e.repo)
	e.assignments.Assign(context.Background(), e.project.ID, e.repo.ID)
	return e
}

func (e *srItemEnv) user(role string) *model.AuthInfo {
	info := userAuthInfo()
	e.s.memberRepo.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: e.project.ID, UserID: info.UserID, Role: role})
	return info
}

func countEvents(events []model.WorkItemEvent, eventType string) int {
	n := 0
	for _, ev := range events {
		if ev.EventType == eventType {
			n++
		}
	}
	return n
}

func TestLinkItemRepo_IdempotentAndRecordsOneEvent(t *testing.T) {
	e := newSRItemEnv(t)
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())
	if err != nil {
		t.Fatal(err)
	}

	link, created, err := e.s.svc.LinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID)
	if err != nil || !created || !link.Assigned || link.ID != e.repo.ID {
		t.Fatalf("first link: %+v created=%v err=%v", link, created, err)
	}
	if _, created, err = e.s.svc.LinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID); err != nil || created {
		t.Fatalf("second link: created=%v err=%v", created, err)
	}

	events := e.s.eventRepo.events[item.ID]
	if n := countEvents(events, model.WorkItemEventRepositoryLinked); n != 1 {
		t.Fatalf("repository_linked events = %d, want 1", n)
	}
	for _, ev := range events {
		if ev.EventType == model.WorkItemEventRepositoryLinked && ev.Metadata["repository_name"] != "acme/api" {
			t.Fatalf("metadata = %v", ev.Metadata)
		}
	}
}

func TestLinkItemRepo_Rejections(t *testing.T) {
	e := newSRItemEnv(t)
	item, _ := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())

	unassigned := &model.SourceRepo{ID: uuid.New(), NamespaceID: *e.project.NamespaceID, Name: "b", URL: "https://github.com/a/b", Provider: model.SourceRepoProviderGitHub}
	e.catalog.Create(context.Background(), unassigned)
	_, _, err := e.s.svc.LinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, unassigned.ID)
	if srErrKey(err) != "repo_not_assigned_to_project" {
		t.Fatalf("unassigned: %v", err)
	}

	// A stale assignment to a repository of another namespace is rejected too.
	foreign := &model.SourceRepo{ID: uuid.New(), NamespaceID: uuid.New(), Name: "x", URL: "https://github.com/x/y", Provider: model.SourceRepoProviderGitHub}
	e.catalog.Create(context.Background(), foreign)
	e.assignments.Assign(context.Background(), e.project.ID, foreign.ID)
	if _, _, err := e.s.svc.LinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, foreign.ID); srErrKey(err) != "repo_not_assigned_to_project" {
		t.Fatalf("foreign: %v", err)
	}

	if _, _, err := e.s.svc.LinkItemRepo(context.Background(), e.user(model.ProjectRoleViewer), "TEST", item.ItemNumber, e.repo.ID); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("viewer: %v", err)
	}
}

func TestUnlinkItemRepo_AllowedAfterUnassign(t *testing.T) {
	e := newSRItemEnv(t)
	item, _ := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())
	if _, _, err := e.s.svc.LinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID); err != nil {
		t.Fatal(err)
	}
	e.assignments.Unassign(context.Background(), e.project.ID, e.repo.ID)

	links, err := e.s.svc.ListItemRepos(context.Background(), e.user(model.ProjectRoleViewer), "TEST", item.ItemNumber)
	if err != nil || len(links) != 1 || links[0].Assigned {
		t.Fatalf("viewer list after unassign: %+v, err %v", links, err)
	}
	if err := e.s.svc.UnlinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if n := countEvents(e.s.eventRepo.events[item.ID], model.WorkItemEventRepositoryUnlinked); n != 1 {
		t.Fatalf("repository_unlinked events = %d", n)
	}
	if err := e.s.svc.UnlinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("second unlink: %v", err)
	}
}

func TestCreate_WithRepositoryIDsLinksThem(t *testing.T) {
	e := newSRItemEnv(t)
	input := validCreateInput()
	input.RepositoryIDs = []uuid.UUID{e.repo.ID, e.repo.ID} // duplicates collapse
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", input)
	if err != nil {
		t.Fatal(err)
	}
	links, _ := e.s.svc.ListItemRepos(context.Background(), e.owner, "TEST", item.ItemNumber)
	if len(links) != 1 {
		t.Fatalf("links = %d", len(links))
	}
	if n := countEvents(e.s.eventRepo.events[item.ID], model.WorkItemEventRepositoryLinked); n != 1 {
		t.Fatalf("repository_linked events = %d", n)
	}
}

func TestCreate_WithUnassignedRepositoryRejectedBeforeInsert(t *testing.T) {
	e := newSRItemEnv(t)
	input := validCreateInput()
	input.RepositoryIDs = []uuid.UUID{uuid.New()}
	if _, err := e.s.svc.Create(context.Background(), e.owner, "TEST", input); srErrKey(err) != "repo_not_assigned_to_project" {
		t.Fatalf("error = %v", err)
	}
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())
	if err != nil || item.ItemNumber != 1 {
		t.Fatalf("rejected create must not consume an item number: number=%d err=%v", item.ItemNumber, err)
	}
}

func TestCreate_LinkFailureKeepsItem(t *testing.T) {
	e := newSRItemEnv(t)
	e.links.linkManyErr = errors.New("db down")
	input := validCreateInput()
	input.RepositoryIDs = []uuid.UUID{e.repo.ID}
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", input)
	if err != nil || item == nil {
		t.Fatalf("create must succeed when only linking fails: %v", err)
	}
	if n := countEvents(e.s.eventRepo.events[item.ID], model.WorkItemEventRepositoryLinked); n != 0 {
		t.Fatalf("no link event may be recorded for a failed link, got %d", n)
	}
}
```

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/service/ -run 'ItemRepo|RepositoryIDs|UnassignedRepository|LinkFailure' -v`
Expected: FAIL (build error: `undefined: WithSourceRepos`).

- [ ] **Step 3: Add the fields, option and input field to `api/internal/service/workitem.go`**

In the `WorkItemService` struct, after `embedCache    *FeatureFlagCache`:

```go
	repoLinks       WorkItemSourceRepoRepository
	repoCatalog     WorkItemSourceRepoCatalog
	repoAssignments WorkItemSourceRepoAssignments
```

After the `WithEmbedCache` option function:

```go
// WithSourceRepos wires work item <-> source repository links.
func WithSourceRepos(links WorkItemSourceRepoRepository, catalog WorkItemSourceRepoCatalog, assignments WorkItemSourceRepoAssignments) WorkItemServiceOption {
	return func(s *WorkItemService) {
		s.repoLinks = links
		s.repoCatalog = catalog
		s.repoAssignments = assignments
	}
}
```

In `CreateWorkItemInput`, after `WatcherIDs   []uuid.UUID`:

```go
	RepositoryIDs []uuid.UUID // source repositories to link; each must be assigned to the project
```

In `Create`, directly after the `if input.MilestoneID != nil { ... }` validation block:

```go
	createRepos, err := s.reposForCreate(ctx, project, input.RepositoryIDs)
	if err != nil {
		return nil, err
	}
```

If `err` is not yet declared at that point in `Create`, use `createRepos, repoErr := …` / `if repoErr != nil { return nil, repoErr }`. Then, directly after the closing `}` of the `for _, watcherUserID := range input.WatcherIDs` loop:

```go
	s.linkReposOnCreate(ctx, info, item.ID, createRepos)
```

- [ ] **Step 4: Create `api/internal/service/workitem_source_repo.go`**

```go
package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// WorkItemSourceRepoRepository defines persistence for work item <-> repository links.
type WorkItemSourceRepoRepository interface {
	Link(ctx context.Context, workItemID, repoID, userID uuid.UUID) (bool, error)
	LinkMany(ctx context.Context, workItemID uuid.UUID, repoIDs []uuid.UUID, userID uuid.UUID) error
	Unlink(ctx context.Context, workItemID, repoID uuid.UUID) error
	ListByWorkItem(ctx context.Context, workItemID, projectID uuid.UUID) ([]model.WorkItemSourceRepo, error)
}

// WorkItemSourceRepoCatalog loads catalog repositories for link validation.
type WorkItemSourceRepoCatalog interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error)
}

// WorkItemSourceRepoAssignments reports whether a repository is assigned to a project.
type WorkItemSourceRepoAssignments interface {
	IsAssigned(ctx context.Context, projectID, repoID uuid.UUID) (bool, error)
}

var errSourceReposNotConfigured = errors.New("source repositories are not configured")

func errRepoNotAssigned() error {
	return model.NewKeyedError(model.ErrValidation, "repo_not_assigned_to_project",
		"repository is not assigned to this project", nil)
}

// ListItemRepos returns the repositories linked to a work item. Requires
// project membership.
func (s *WorkItemService) ListItemRepos(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]model.WorkItemSourceRepo, error) {
	project, item, err := s.itemForRepoLinks(ctx, info, projectKey, itemNumber, false)
	if err != nil {
		return nil, err
	}
	links, err := s.repoLinks.ListByWorkItem(ctx, item.ID, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing work item repositories: %w", err)
	}
	return links, nil
}

// LinkItemRepo links an assigned repository to a work item. It reports false
// when the link already existed (and records no event). Requires project
// owner/admin/member.
func (s *WorkItemService) LinkItemRepo(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, repoID uuid.UUID) (*model.WorkItemSourceRepo, bool, error) {
	project, item, err := s.itemForRepoLinks(ctx, info, projectKey, itemNumber, true)
	if err != nil {
		return nil, false, err
	}
	repo, err := s.assignedRepo(ctx, project, repoID)
	if err != nil {
		return nil, false, err
	}
	created, err := s.repoLinks.Link(ctx, item.ID, repo.ID, info.UserID)
	if err != nil {
		return nil, false, fmt.Errorf("linking repository: %w", err)
	}
	if created {
		s.recordRepoLinkEvent(ctx, item.ID, info, model.WorkItemEventRepositoryLinked, repo)
	}
	link, err := s.findItemRepo(ctx, item.ID, project.ID, repo.ID)
	if err != nil {
		return nil, false, err
	}
	return link, created, nil
}

// UnlinkItemRepo removes a link, also when the repository is no longer
// assigned to the project. Requires project owner/admin/member.
func (s *WorkItemService) UnlinkItemRepo(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, repoID uuid.UUID) error {
	project, item, err := s.itemForRepoLinks(ctx, info, projectKey, itemNumber, true)
	if err != nil {
		return err
	}
	link, err := s.findItemRepo(ctx, item.ID, project.ID, repoID)
	if err != nil {
		return err
	}
	if err := s.repoLinks.Unlink(ctx, item.ID, repoID); err != nil {
		return fmt.Errorf("unlinking repository: %w", err)
	}
	s.recordRepoLinkEvent(ctx, item.ID, info, model.WorkItemEventRepositoryUnlinked, &link.SourceRepo)
	return nil
}

func (s *WorkItemService) itemForRepoLinks(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, write bool) (*model.Project, *model.WorkItem, error) {
	if s.repoLinks == nil || s.repoCatalog == nil || s.repoAssignments == nil {
		return nil, nil, errSourceReposNotConfigured
	}
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving project: %w", err)
	}
	if write {
		err = s.requireRole(ctx, info, project.ID, model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember)
	} else {
		err = s.requireMembership(ctx, info, project.ID)
	}
	if err != nil {
		return nil, nil, err
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving work item: %w", err)
	}
	return project, item, nil
}

// assignedRepo returns a repository the project may link to: assigned to
// it, not deleted, and in the project's current namespace.
func (s *WorkItemService) assignedRepo(ctx context.Context, project *model.Project, repoID uuid.UUID) (*model.SourceRepo, error) {
	assigned, err := s.repoAssignments.IsAssigned(ctx, project.ID, repoID)
	if err != nil {
		return nil, fmt.Errorf("checking repository assignment: %w", err)
	}
	if !assigned {
		return nil, errRepoNotAssigned()
	}
	repo, err := s.repoCatalog.GetByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errRepoNotAssigned()
		}
		return nil, fmt.Errorf("loading repository: %w", err)
	}
	if project.NamespaceID == nil || *project.NamespaceID != repo.NamespaceID {
		return nil, errRepoNotAssigned()
	}
	return repo, nil
}

func (s *WorkItemService) findItemRepo(ctx context.Context, itemID, projectID, repoID uuid.UUID) (*model.WorkItemSourceRepo, error) {
	links, err := s.repoLinks.ListByWorkItem(ctx, itemID, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing work item repositories: %w", err)
	}
	for i := range links {
		if links[i].ID == repoID {
			return &links[i], nil
		}
	}
	return nil, model.ErrNotFound
}

// reposForCreate validates Create's RepositoryIDs before the item is
// inserted, so a bad ID never leaves a half-created item.
func (s *WorkItemService) reposForCreate(ctx context.Context, project *model.Project, ids []uuid.UUID) ([]*model.SourceRepo, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if s.repoLinks == nil || s.repoCatalog == nil || s.repoAssignments == nil {
		return nil, errSourceReposNotConfigured
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	repos := make([]*model.SourceRepo, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		repo, err := s.assignedRepo(ctx, project, id)
		if err != nil {
			return nil, err
		}
		repos = append(repos, repo)
	}
	return repos, nil
}

// linkReposOnCreate links validated repositories to a new item. The item
// already exists, so a failure is logged, not returned (as with watchers).
func (s *WorkItemService) linkReposOnCreate(ctx context.Context, info *model.AuthInfo, itemID uuid.UUID, repos []*model.SourceRepo) {
	if len(repos) == 0 {
		return
	}
	ids := make([]uuid.UUID, len(repos))
	for i, r := range repos {
		ids[i] = r.ID
	}
	if err := s.repoLinks.LinkMany(ctx, itemID, ids, info.UserID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("work_item_id", itemID.String()).Msg("failed to link repositories on create")
		return
	}
	for _, r := range repos {
		s.recordRepoLinkEvent(ctx, itemID, info, model.WorkItemEventRepositoryLinked, r)
	}
}

func (s *WorkItemService) recordRepoLinkEvent(ctx context.Context, itemID uuid.UUID, info *model.AuthInfo, eventType string, repo *model.SourceRepo) {
	s.recordEventWithMetadata(ctx, itemID, info, eventType, model.VisibilityInternal, map[string]interface{}{
		"repository_id":   repo.ID.String(),
		"repository_name": repo.Name,
		"repository_url":  repo.URL,
	})
}
```

- [ ] **Step 5: Run the whole service package**

Run: `cd api && mise exec -- go test ./internal/service/ -race -cover`
Expected: PASS, and the package stays ≥ 80% coverage. The existing `Create` tests still pass, because `RepositoryIDs` is empty in them.

- [ ] **Step 6: Commit**

```bash
git add api/internal/service/workitem.go api/internal/service/workitem_source_repo.go api/internal/service/workitem_source_repo_test.go
git commit -m "Link work items to source repositories"
```

---

### Task 8: Clear repository assignments when a project changes namespace

**Files:**
- Modify: `api/internal/service/namespace.go`:
  - `NamespaceService` struct (lines ~84-95)
  - `SetPublisher` neighborhood
  - `MigrateProject`, right after the `SetNamespaceID` call (line ~850)
- Modify: `api/internal/service/namespace_test.go` (append a test)

- [ ] **Step 1: Write the failing test.** Append it to `api/internal/service/namespace_test.go`. It copies `TestMigrateProject_Success`'s setup (line ~940):

```go
func TestMigrateProject_ClearsSourceRepoAssignments(t *testing.T) {
	svc, nsRepo, memberRepo, projectRepo, userRepo, _ := newTestNamespaceServiceWithSettings()
	info := nsAdminAuthInfo()
	userRepo.addUser(model.RoleAdmin)

	fromNs := &model.Namespace{ID: uuid.New(), Slug: "source", DisplayName: "Source"}
	toNs := &model.Namespace{ID: uuid.New(), Slug: "target", DisplayName: "Target"}
	nsRepo.Create(context.Background(), fromNs)
	nsRepo.Create(context.Background(), toNs)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: fromNs.ID, UserID: info.UserID, Role: model.NamespaceRoleOwner})
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: toNs.ID, UserID: info.UserID, Role: model.NamespaceRoleOwner})
	projectID := uuid.New()
	projectRepo.projects = []model.Project{{ID: projectID, Key: "PROJ", Name: "Test Project", NamespaceID: &fromNs.ID}}

	assignments := newSRFakeAssignments(newSRFakeCatalog())
	svc.SetSourceRepoAssignments(assignments)

	if err := svc.MigrateProject(context.Background(), info, "PROJ", "source", "target"); err != nil {
		t.Fatalf("MigrateProject: %v", err)
	}
	if len(assignments.cleared) != 1 || assignments.cleared[0] != projectID {
		t.Fatalf("cleared = %v, want [%s]", assignments.cleared, projectID)
	}
}
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `cd api && mise exec -- go test ./internal/service/ -run TestMigrateProject_ClearsSourceRepoAssignments -v`
Expected: FAIL (`svc.SetSourceRepoAssignments undefined`).

- [ ] **Step 3: Implement**

In `api/internal/service/namespace.go`, add this interface next to the other `Namespace*Repository` interfaces:

```go
// NamespaceRepoAssignmentCleaner clears a project's source repository
// assignments when the project moves to another namespace.
type NamespaceRepoAssignmentCleaner interface {
	UnassignAllForProject(ctx context.Context, projectID uuid.UUID) error
}
```

Add a field to `NamespaceService`, after `publisher      EventPublisher`:

```go
	repoAssignments NamespaceRepoAssignmentCleaner
```

Add a setter after `SetPublisher`:

```go
// SetSourceRepoAssignments configures clearing of repository assignments on project migration.
func (s *NamespaceService) SetSourceRepoAssignments(a NamespaceRepoAssignmentCleaner) {
	s.repoAssignments = a
}
```

In `MigrateProject`, directly after the `if err := s.projects.SetNamespaceID(ctx, project.ID, toNs.ID); err != nil { … }` block:

```go
	// Catalog repositories belong to the old namespace. Existing item links
	// stay (shown as unassigned); the project re-assigns from its new catalog.
	if s.repoAssignments != nil {
		if err := s.repoAssignments.UnassignAllForProject(ctx, project.ID); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("project_key", projectKey).
				Msg("failed to clear source repository assignments after namespace migration")
		}
	}
```

- [ ] **Step 4: Run the tests**

Run: `cd api && mise exec -- go test ./internal/service/ -race`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/namespace.go api/internal/service/namespace_test.go
git commit -m "Clear repository assignments when a project changes namespace"
```

---

### Task 9: `SourceRepoHandler` (catalog and project assignment endpoints)

**Files:**
- Create: `api/internal/handler/source_repo.go`
- Create: `api/internal/handler/source_repo_fakes_test.go`
- Create: `api/internal/handler/source_repo_test.go`
- Modify: `api/internal/handler/paths.go` (add `PathRepositories`)

Handler tests call the handler method directly, after injecting `chi.RouteCtxKey` URL params and `model.ContextWithAuthInfo`. That is the existing pattern (`handler/queue_test.go`). Existing helpers reused from the handler package are `newMockProjectRepo()` (`.Create` stores the pointer) and `newMockProjectMemberRepo()` (`.Add`).

- [ ] **Step 1: Add the path constant** to `api/internal/handler/paths.go`, inside the `const (` block:

```go
	PathRepositories     = "repositories"
```

- [ ] **Step 2: Write the shared fakes** in `api/internal/handler/source_repo_fakes_test.go`:

```go
package handler

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type srFakeCatalog struct {
	repos   map[uuid.UUID]*model.SourceRepo
	deleted map[uuid.UUID]bool
}

func newSRFakeCatalog() *srFakeCatalog {
	return &srFakeCatalog{repos: map[uuid.UUID]*model.SourceRepo{}, deleted: map[uuid.UUID]bool{}}
}

func (f *srFakeCatalog) Create(_ context.Context, r *model.SourceRepo) error {
	for id, e := range f.repos {
		if !f.deleted[id] && e.NamespaceID == r.NamespaceID && strings.EqualFold(e.URL, r.URL) {
			return model.ErrAlreadyExists
		}
	}
	r.CreatedAt, r.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	cp := *r
	f.repos[r.ID] = &cp
	return nil
}

func (f *srFakeCatalog) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	r, ok := f.repos[id]
	if !ok || f.deleted[id] {
		return nil, model.ErrNotFound
	}
	cp := *r
	return &cp, nil
}

func (f *srFakeCatalog) GetByNamespaceAndURL(_ context.Context, nsID uuid.UUID, url string) (*model.SourceRepo, error) {
	for id, r := range f.repos {
		if !f.deleted[id] && r.NamespaceID == nsID && strings.EqualFold(r.URL, url) {
			cp := *r
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *srFakeCatalog) ListByNamespace(_ context.Context, nsID uuid.UUID, includeArchived bool) ([]model.SourceRepo, error) {
	var out []model.SourceRepo
	for id, r := range f.repos {
		if f.deleted[id] || r.NamespaceID != nsID || (!includeArchived && r.Archived != nil && *r.Archived) {
			continue
		}
		out = append(out, *r)
	}
	return out, nil
}

func (f *srFakeCatalog) Update(_ context.Context, r *model.SourceRepo) error {
	if _, ok := f.repos[r.ID]; !ok || f.deleted[r.ID] {
		return model.ErrNotFound
	}
	cp := *r
	f.repos[r.ID] = &cp
	return nil
}

func (f *srFakeCatalog) SoftDelete(_ context.Context, id uuid.UUID) error {
	if _, ok := f.repos[id]; !ok || f.deleted[id] {
		return model.ErrNotFound
	}
	f.deleted[id] = true
	return nil
}

type srFakeAssignments struct {
	catalog *srFakeCatalog
	pairs   map[[2]uuid.UUID]bool
}

func newSRFakeAssignments(c *srFakeCatalog) *srFakeAssignments {
	return &srFakeAssignments{catalog: c, pairs: map[[2]uuid.UUID]bool{}}
}

func (f *srFakeAssignments) Assign(_ context.Context, projectID, repoID uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{projectID, repoID}
	created := !f.pairs[key]
	f.pairs[key] = true
	return created, nil
}

func (f *srFakeAssignments) Unassign(_ context.Context, projectID, repoID uuid.UUID) error {
	key := [2]uuid.UUID{projectID, repoID}
	if !f.pairs[key] {
		return model.ErrNotFound
	}
	delete(f.pairs, key)
	return nil
}

func (f *srFakeAssignments) IsAssigned(_ context.Context, projectID, repoID uuid.UUID) (bool, error) {
	return f.pairs[[2]uuid.UUID{projectID, repoID}] && !f.catalog.deleted[repoID], nil
}

func (f *srFakeAssignments) ListByProject(_ context.Context, projectID uuid.UUID) ([]model.SourceRepo, error) {
	var out []model.SourceRepo
	for key := range f.pairs {
		if r, ok := f.catalog.repos[key[1]]; ok && key[0] == projectID && !f.catalog.deleted[key[1]] {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (f *srFakeAssignments) UnassignAllForProject(_ context.Context, projectID uuid.UUID) error {
	for key := range f.pairs {
		if key[0] == projectID {
			delete(f.pairs, key)
		}
	}
	return nil
}

type srFakeLinks struct {
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	links       map[[2]uuid.UUID]model.WorkItemSourceRepo
}

func newSRFakeLinks(c *srFakeCatalog, a *srFakeAssignments) *srFakeLinks {
	return &srFakeLinks{catalog: c, assignments: a, links: map[[2]uuid.UUID]model.WorkItemSourceRepo{}}
}

func (f *srFakeLinks) Link(_ context.Context, itemID, repoID, userID uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{itemID, repoID}
	if _, ok := f.links[key]; ok {
		return false, nil
	}
	f.links[key] = model.WorkItemSourceRepo{LinkedBy: userID, LinkedAt: time.Now().UTC()}
	return true, nil
}

func (f *srFakeLinks) LinkMany(ctx context.Context, itemID uuid.UUID, repoIDs []uuid.UUID, userID uuid.UUID) error {
	for _, id := range repoIDs {
		f.Link(ctx, itemID, id, userID)
	}
	return nil
}

func (f *srFakeLinks) Unlink(_ context.Context, itemID, repoID uuid.UUID) error {
	key := [2]uuid.UUID{itemID, repoID}
	if _, ok := f.links[key]; !ok {
		return model.ErrNotFound
	}
	delete(f.links, key)
	return nil
}

func (f *srFakeLinks) ListByWorkItem(_ context.Context, itemID, projectID uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	var out []model.WorkItemSourceRepo
	for key, l := range f.links {
		repo, ok := f.catalog.repos[key[1]]
		if key[0] != itemID || !ok || f.catalog.deleted[key[1]] {
			continue
		}
		l.SourceRepo = *repo
		l.Assigned = f.assignments.pairs[[2]uuid.UUID{projectID, key[1]}]
		out = append(out, l)
	}
	return out, nil
}

type srFakeNamespaces struct{ bySlug map[string]*model.Namespace }

func (f *srFakeNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	ns, ok := f.bySlug[slug]
	if !ok {
		return nil, model.ErrNotFound
	}
	return ns, nil
}

type srFakeNSMembers struct{ roles map[[2]uuid.UUID]string } // {nsID, userID} -> role

func (f *srFakeNSMembers) GetByNamespaceAndUser(_ context.Context, nsID, userID uuid.UUID) (*model.NamespaceMember, error) {
	role, ok := f.roles[[2]uuid.UUID{nsID, userID}]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.NamespaceMember{NamespaceID: nsID, UserID: userID, Role: role}, nil
}

type srFakeEncryptor struct{}

func (srFakeEncryptor) Encrypt(s string) (string, error) { return "enc(" + s + ")", nil }

type srFakePublisher struct{ subjects []string }

func (f *srFakePublisher) Publish(subject string, _ any) error {
	f.subjects = append(f.subjects, subject)
	return nil
}
```

- [ ] **Step 3: Write the failing handler tests** in `api/internal/handler/source_repo_test.go`:

```go
package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

type srHandlerEnv struct {
	h         *SourceRepoHandler
	catalog   *srFakeCatalog
	publisher *srFakePublisher
	nsMembers *srFakeNSMembers
	members   *mockProjectMemberRepo
	ns        *model.Namespace
	project   *model.Project
}

func newSRHandlerEnv(t *testing.T) *srHandlerEnv {
	t.Helper()
	e := &srHandlerEnv{catalog: newSRFakeCatalog(), publisher: &srFakePublisher{},
		nsMembers: &srFakeNSMembers{roles: map[[2]uuid.UUID]string{}}, members: newMockProjectMemberRepo()}
	e.ns = &model.Namespace{ID: uuid.New(), Slug: "acme", DisplayName: "Acme"}
	projects := newMockProjectRepo()
	e.project = &model.Project{ID: uuid.New(), Key: "TEST", Name: "Test", NamespaceID: &e.ns.ID}
	projects.Create(context.Background(), e.project)

	svc := service.NewSourceRepoService(service.SourceRepoDeps{
		Repos:       e.catalog,
		Assignments: newSRFakeAssignments(e.catalog),
		Namespaces:  &srFakeNamespaces{bySlug: map[string]*model.Namespace{"acme": e.ns}},
		NSMembers:   e.nsMembers,
		Projects:    projects,
		Members:     e.members,
		Encryptor:   srFakeEncryptor{},
	})
	svc.SetPublisher(e.publisher)
	e.h = NewSourceRepoHandler(svc)
	return e
}

func (e *srHandlerEnv) nsUser(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	e.nsMembers.roles[[2]uuid.UUID{e.ns.ID, info.UserID}] = role
	return info
}

func (e *srHandlerEnv) projectUser(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	e.members.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: e.project.ID, UserID: info.UserID, Role: role})
	return info
}

func (e *srHandlerEnv) seed(url string) *model.SourceRepo {
	r := &model.SourceRepo{ID: uuid.New(), NamespaceID: e.ns.ID, Name: url, URL: url,
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
	e.catalog.Create(context.Background(), r)
	return r
}

// srRequest builds a request with chi URL params and optional auth.
func srRequest(method, target, body string, info *model.AuthInfo, params map[string]string) *http.Request {
	req := httptest.NewRequest(method, target, bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	for k, v := range params {
		rctx.URLParams.Add(k, v)
	}
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	if info != nil {
		ctx = model.ContextWithAuthInfo(ctx, info)
	}
	return req.WithContext(ctx)
}

func srData(t *testing.T, w *httptest.ResponseRecorder, v any) {
	t.Helper()
	var resp struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body.String())
	}
	if err := json.Unmarshal(resp.Data, v); err != nil {
		t.Fatalf("decode data: %v", err)
	}
}

func TestSourceRepoHandler_CreateNamespace_HidesToken(t *testing.T) {
	e := newSRHandlerEnv(t)
	w := httptest.NewRecorder()
	e.h.CreateNamespace(w, srRequest(http.MethodPost, "/api/v1/namespaces/acme/repositories",
		`{"url":"https://github.com/acme/api.git","token":"secret"}`, e.nsUser(model.NamespaceRoleOwner), map[string]string{"slug": "acme"}))

	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "enc(") || strings.Contains(w.Body.String(), "token_enc") {
		t.Fatalf("response leaks the token: %s", w.Body.String())
	}
	var got map[string]any
	srData(t, w, &got)
	if got["has_token"] != true || got["url"] != "https://github.com/acme/api" || got["sync_status"] != "pending" {
		t.Fatalf("unexpected body %v", got)
	}
	if got["full_name"] != nil {
		t.Fatalf("unsynced metadata must be null, got %v", got["full_name"])
	}
}

func TestSourceRepoHandler_CreateNamespace_Errors(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		info   func(e *srHandlerEnv) *model.AuthInfo
		status int
		key    string
	}{
		{"invalid url", `{"url":"nope nope"}`, func(e *srHandlerEnv) *model.AuthInfo { return e.nsUser(model.NamespaceRoleOwner) }, http.StatusBadRequest, "repo_url_invalid"},
		{"bad json", `{`, func(e *srHandlerEnv) *model.AuthInfo { return e.nsUser(model.NamespaceRoleOwner) }, http.StatusBadRequest, ""},
		{"member forbidden", `{"url":"https://github.com/a/b"}`, func(e *srHandlerEnv) *model.AuthInfo { return e.nsUser(model.NamespaceRoleMember) }, http.StatusForbidden, ""},
		{"unauthenticated", `{"url":"https://github.com/a/b"}`, func(*srHandlerEnv) *model.AuthInfo { return nil }, http.StatusUnauthorized, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newSRHandlerEnv(t)
			w := httptest.NewRecorder()
			e.h.CreateNamespace(w, srRequest(http.MethodPost, "/api/v1/namespaces/acme/repositories", tc.body, tc.info(e), map[string]string{"slug": "acme"}))
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			if tc.key != "" && !strings.Contains(w.Body.String(), `"error_key":"`+tc.key+`"`) {
				t.Fatalf("missing error_key %s: %s", tc.key, w.Body.String())
			}
		})
	}
}

func TestSourceRepoHandler_CreateNamespace_DuplicateIs409(t *testing.T) {
	e := newSRHandlerEnv(t)
	e.seed("https://github.com/acme/api")
	w := httptest.NewRecorder()
	e.h.CreateNamespace(w, srRequest(http.MethodPost, "/", `{"url":"https://github.com/acme/api"}`,
		e.nsUser(model.NamespaceRoleOwner), map[string]string{"slug": "acme"}))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "repo_url_in_use") {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
}

func TestSourceRepoHandler_ListNamespace_IncludeArchived(t *testing.T) {
	e := newSRHandlerEnv(t)
	e.seed("https://github.com/a/live")
	old := e.seed("https://github.com/a/old")
	yes := true
	e.catalog.repos[old.ID].Archived = &yes
	info := e.nsUser(model.NamespaceRoleMember)

	for target, want := range map[string]int{"/?": 1, "/?include_archived=true": 2} {
		w := httptest.NewRecorder()
		e.h.ListNamespace(w, srRequest(http.MethodGet, target, "", info, map[string]string{"slug": "acme"}))
		var got []map[string]any
		srData(t, w, &got)
		if w.Code != http.StatusOK || len(got) != want {
			t.Fatalf("%s: status %d, %d repos, want %d", target, w.Code, len(got), want)
		}
	}
}

func TestSourceRepoHandler_UpdateGetDelete(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	info := e.nsUser(model.NamespaceRoleAdmin)
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	w := httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"name":"Renamed","token":"t"}`, info, params))
	var got map[string]any
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["name"] != "Renamed" || got["has_token"] != true || len(e.publisher.subjects) != 1 {
		t.Fatalf("update: status %d body %v published %v", w.Code, got, e.publisher.subjects)
	}

	w = httptest.NewRecorder()
	e.h.DeleteNamespace(w, srRequest(http.MethodDelete, "/", "", info, params))
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
	w = httptest.NewRecorder()
	e.h.GetNamespace(w, srRequest(http.MethodGet, "/", "", info, params))
	if w.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", w.Code)
	}

	w = httptest.NewRecorder()
	e.h.GetNamespace(w, srRequest(http.MethodGet, "/", "", info, map[string]string{"slug": "acme", "repoId": "not-a-uuid"}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", w.Code)
	}
}

func TestSourceRepoHandler_SyncNamespace(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	info := e.nsUser(model.NamespaceRoleOwner)
	w := httptest.NewRecorder()
	e.h.SyncNamespace(w, srRequest(http.MethodPost, "/", "", info, map[string]string{"slug": "acme", "repoId": repo.ID.String()}))
	if w.Code != http.StatusAccepted || len(e.publisher.subjects) != 1 {
		t.Fatalf("status %d, published %v", w.Code, e.publisher.subjects)
	}

	e.catalog.repos[repo.ID].Provider = model.SourceRepoProviderGeneric
	w = httptest.NewRecorder()
	e.h.SyncNamespace(w, srRequest(http.MethodPost, "/", "", info, map[string]string{"slug": "acme", "repoId": repo.ID.String()}))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "repo_sync_unsupported") {
		t.Fatalf("generic: %d %s", w.Code, w.Body.String())
	}
}

func TestSourceRepoHandler_ProjectAssignment(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	admin := e.projectUser(model.ProjectRoleAdmin)
	params := map[string]string{"projectKey": "TEST"}
	body := `{"repository_id":"` + repo.ID.String() + `"}`

	w := httptest.NewRecorder()
	e.h.ListAvailableProject(w, srRequest(http.MethodGet, "/", "", admin, params))
	var available []map[string]any
	srData(t, w, &available)
	if w.Code != http.StatusOK || len(available) != 1 {
		t.Fatalf("available: %d %v", w.Code, available)
	}

	for i, want := range []int{http.StatusCreated, http.StatusOK} {
		w = httptest.NewRecorder()
		e.h.AssignProject(w, srRequest(http.MethodPost, "/", body, admin, params))
		if w.Code != want {
			t.Fatalf("assign #%d: %d, want %d: %s", i+1, w.Code, want, w.Body.String())
		}
	}

	w = httptest.NewRecorder()
	e.h.ListProject(w, srRequest(http.MethodGet, "/", "", e.projectUser(model.ProjectRoleViewer), params))
	var assigned []map[string]any
	srData(t, w, &assigned)
	if len(assigned) != 1 {
		t.Fatalf("assigned = %v", assigned)
	}

	unassign := map[string]string{"projectKey": "TEST", "repoId": repo.ID.String()}
	w = httptest.NewRecorder()
	e.h.UnassignProject(w, srRequest(http.MethodDelete, "/", "", admin, unassign))
	if w.Code != http.StatusNoContent {
		t.Fatalf("unassign: %d", w.Code)
	}
	w = httptest.NewRecorder()
	e.h.UnassignProject(w, srRequest(http.MethodDelete, "/", "", admin, unassign))
	if w.Code != http.StatusNotFound {
		t.Fatalf("second unassign: %d", w.Code)
	}

	w = httptest.NewRecorder()
	e.h.AssignProject(w, srRequest(http.MethodPost, "/", `{"repository_id":"nope"}`, admin, params))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid id: %d", w.Code)
	}
}
```

- [ ] **Step 4: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/handler/ -run SourceRepoHandler -v`
Expected: FAIL (build error: `undefined: SourceRepoHandler`).

- [ ] **Step 5: Implement `api/internal/handler/source_repo.go`**

```go
package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// SourceRepoHandler handles namespace repository catalog and project
// assignment endpoints.
type SourceRepoHandler struct {
	repos *service.SourceRepoService
}

// NewSourceRepoHandler creates a new SourceRepoHandler.
func NewSourceRepoHandler(repos *service.SourceRepoService) *SourceRepoHandler {
	return &SourceRepoHandler{repos: repos}
}

type createSourceRepoRequest struct {
	URL   string  `json:"url"`
	Name  *string `json:"name,omitempty"`
	Token *string `json:"token,omitempty"`
}

type updateSourceRepoRequest struct {
	Name  *string `json:"name,omitempty"`
	Token *string `json:"token,omitempty"`
}

type sourceRepoIDRequest struct {
	RepositoryID string `json:"repository_id"`
}

// sourceRepoResponse is the API shape of a repository. The token is never
// included, only has_token.
type sourceRepoResponse struct {
	ID            uuid.UUID  `json:"id"`
	NamespaceID   uuid.UUID  `json:"namespace_id"`
	Name          string     `json:"name"`
	URL           string     `json:"url"`
	Provider      string     `json:"provider"`
	HasToken      bool       `json:"has_token"`
	FullName      *string    `json:"full_name"`
	Description   *string    `json:"description"`
	DefaultBranch *string    `json:"default_branch"`
	Visibility    *string    `json:"visibility"`
	Archived      *bool      `json:"archived"`
	Stars         *int       `json:"stars"`
	SyncStatus    string     `json:"sync_status"`
	SyncError     *string    `json:"sync_error"`
	LastSyncedAt  *time.Time `json:"last_synced_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func toSourceRepoResponse(r *model.SourceRepo) sourceRepoResponse {
	resp := sourceRepoResponse{
		ID:            r.ID,
		NamespaceID:   r.NamespaceID,
		Name:          r.Name,
		URL:           r.URL,
		Provider:      r.Provider,
		HasToken:      r.HasToken(),
		FullName:      r.FullName,
		Description:   r.Description,
		DefaultBranch: r.DefaultBranch,
		Visibility:    r.Visibility,
		Archived:      r.Archived,
		Stars:         r.Stars,
		SyncStatus:    r.SyncStatus,
		SyncError:     r.SyncError,
		CreatedAt:     r.CreatedAt.UTC(),
		UpdatedAt:     r.UpdatedAt.UTC(),
	}
	if r.LastSyncedAt != nil {
		t := r.LastSyncedAt.UTC()
		resp.LastSyncedAt = &t
	}
	return resp
}

func toSourceRepoResponses(repos []model.SourceRepo) []sourceRepoResponse {
	resp := make([]sourceRepoResponse, len(repos))
	for i := range repos {
		resp[i] = toSourceRepoResponse(&repos[i])
	}
	return resp
}

// ListNamespace handles GET /api/v1/namespaces/{slug}/repositories
func (h *SourceRepoHandler) ListNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	includeArchived := r.URL.Query().Get("include_archived") == "true"
	repos, err := h.repos.ListNamespaceRepos(r.Context(), info, chi.URLParam(r, "slug"), includeArchived)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to list source repositories")
		return
	}
	writeData(w, http.StatusOK, toSourceRepoResponses(repos))
}

// CreateNamespace handles POST /api/v1/namespaces/{slug}/repositories
func (h *SourceRepoHandler) CreateNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	var req createSourceRepoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	repo, err := h.repos.CreateNamespaceRepo(r.Context(), info, chi.URLParam(r, "slug"), service.CreateSourceRepoInput{
		URL: req.URL, Name: req.Name, Token: req.Token,
	})
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to create source repository")
		return
	}
	writeData(w, http.StatusCreated, toSourceRepoResponse(repo))
}

// GetNamespace handles GET /api/v1/namespaces/{slug}/repositories/{repoId}
func (h *SourceRepoHandler) GetNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	repo, err := h.repos.GetNamespaceRepo(r.Context(), info, chi.URLParam(r, "slug"), repoID)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to get source repository")
		return
	}
	writeData(w, http.StatusOK, toSourceRepoResponse(repo))
}

// UpdateNamespace handles PATCH /api/v1/namespaces/{slug}/repositories/{repoId}
func (h *SourceRepoHandler) UpdateNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	var req updateSourceRepoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	repo, err := h.repos.UpdateNamespaceRepo(r.Context(), info, chi.URLParam(r, "slug"), repoID, service.UpdateSourceRepoInput{
		Name: req.Name, Token: req.Token,
	})
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to update source repository")
		return
	}
	writeData(w, http.StatusOK, toSourceRepoResponse(repo))
}

// DeleteNamespace handles DELETE /api/v1/namespaces/{slug}/repositories/{repoId}
func (h *SourceRepoHandler) DeleteNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	if err := h.repos.DeleteNamespaceRepo(r.Context(), info, chi.URLParam(r, "slug"), repoID); err != nil {
		handleSourceRepoError(w, r, err, "failed to delete source repository")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SyncNamespace handles POST /api/v1/namespaces/{slug}/repositories/{repoId}/sync
func (h *SourceRepoHandler) SyncNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	if err := h.repos.SyncNamespaceRepo(r.Context(), info, chi.URLParam(r, "slug"), repoID); err != nil {
		handleSourceRepoError(w, r, err, "failed to queue source repository sync")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// ListProject handles GET /api/v1/{namespace}/projects/{projectKey}/repositories
func (h *SourceRepoHandler) ListProject(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repos, err := h.repos.ListProjectRepos(r.Context(), info, chi.URLParam(r, "projectKey"))
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to list project repositories")
		return
	}
	writeData(w, http.StatusOK, toSourceRepoResponses(repos))
}

// ListAvailableProject handles GET /api/v1/{namespace}/projects/{projectKey}/repositories/available
func (h *SourceRepoHandler) ListAvailableProject(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repos, err := h.repos.ListAvailableProjectRepos(r.Context(), info, chi.URLParam(r, "projectKey"))
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to list available repositories")
		return
	}
	writeData(w, http.StatusOK, toSourceRepoResponses(repos))
}

// AssignProject handles POST /api/v1/{namespace}/projects/{projectKey}/repositories
func (h *SourceRepoHandler) AssignProject(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := decodeRepositoryID(w, r)
	if !ok {
		return
	}
	repo, created, err := h.repos.AssignProjectRepo(r.Context(), info, chi.URLParam(r, "projectKey"), repoID)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to assign repository to project")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeData(w, status, toSourceRepoResponse(repo))
}

// UnassignProject handles DELETE /api/v1/{namespace}/projects/{projectKey}/repositories/{repoId}
func (h *SourceRepoHandler) UnassignProject(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	if err := h.repos.UnassignProjectRepo(r.Context(), info, chi.URLParam(r, "projectKey"), repoID); err != nil {
		handleSourceRepoError(w, r, err, "failed to unassign repository from project")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decodeRepositoryID reads {"repository_id": "<uuid>"} from the body.
func decodeRepositoryID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	var req sourceRepoIDRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return uuid.Nil, false
	}
	id, err := uuid.Parse(req.RepositoryID)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid repository_id")
		return uuid.Nil, false
	}
	return id, true
}

func handleSourceRepoError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "repository not found")
	case errors.Is(err, model.ErrForbidden):
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	case errors.Is(err, model.ErrAlreadyExists), errors.Is(err, model.ErrConflict):
		writeErrorFromService(w, http.StatusConflict, CodeConflict, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
```

- [ ] **Step 6: Run the tests**

Run: `cd api && mise exec -- go test ./internal/handler/ -run SourceRepoHandler -v -race`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add api/internal/handler/source_repo.go api/internal/handler/source_repo_fakes_test.go api/internal/handler/source_repo_test.go api/internal/handler/paths.go
git commit -m "Add repository catalog and project assignment endpoints"
```

---

### Task 10: Item link endpoints, `repository_ids` on create, `repositories=` filter

**Files:**
- Create: `api/internal/handler/workitem_source_repo.go`
- Create: `api/internal/handler/workitem_source_repo_test.go`
- Modify: `api/internal/handler/workitem.go`:
  - `createWorkItemRequest` (lines ~40-56)
  - the `Create` handler (after the `MilestoneID` parse, near line ~200)
  - the `List` handler (after the milestone parse block, lines ~306-330)
- Modify: `api/internal/handler/workitem_test.go`: add a `lastFilter` field to `mockWorkItemRepo` (line ~232), set in `List` (line ~275)

- [ ] **Step 1: Make the mock record the filter.** In `api/internal/handler/workitem_test.go`, add `lastFilter *model.WorkItemFilter` as the last field of `type mockWorkItemRepo struct`. Add `m.lastFilter = filter` as the first line of `func (m *mockWorkItemRepo) List(...)`.

- [ ] **Step 2: Let tests inject the item repo.** In `api/internal/handler/workitem_test.go`, rename `workItemTestSetupParts` to `workItemTestSetupWithItemRepoParts(t *testing.T, itemRepo *mockWorkItemRepo)`, delete its `itemRepo := newMockWorkItemRepo()` line so it uses the parameter, and add these two wrappers below it. Existing callers keep working unchanged.

```go
func workItemTestSetupParts(t *testing.T) (*WorkItemHandler, *model.AuthInfo, string, *mockWorkflowRepo, *mockProjectRepo) {
	t.Helper()
	return workItemTestSetupWithItemRepoParts(t, newMockWorkItemRepo())
}

// workItemTestSetupWithItemRepo is workItemTestSetup over a caller-owned item
// repo, for tests that inspect what the handler passed down.
func workItemTestSetupWithItemRepo(t *testing.T, itemRepo *mockWorkItemRepo) (*WorkItemHandler, *model.AuthInfo, string) {
	t.Helper()
	h, info, key, _, _ := workItemTestSetupWithItemRepoParts(t, itemRepo)
	return h, info, key
}
```

- [ ] **Step 3: Write the failing tests** in `api/internal/handler/workitem_source_repo_test.go`. The `srFake*` fakes, `srRequest` and `srData` come from Task 9.

```go
package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

type srItemHandlerEnv struct {
	h          *WorkItemHandler
	info       *model.AuthInfo
	repo       *model.SourceRepo
	itemNumber int
}

// newSRItemHandlerEnv wires source repositories into the work item handler's
// service, puts project TEST in a namespace, assigns one repository to it and
// creates one item.
func newSRItemHandlerEnv(t *testing.T) *srItemHandlerEnv {
	t.Helper()
	h, info, _, _, projectRepo := workItemTestSetupParts(t)
	catalog := newSRFakeCatalog()
	assignments := newSRFakeAssignments(catalog)
	service.WithSourceRepos(newSRFakeLinks(catalog, assignments), catalog, assignments)(h.items)

	project, err := projectRepo.GetByKey(context.Background(), "TEST")
	if err != nil {
		t.Fatal(err)
	}
	nsID := uuid.New()
	project.NamespaceID = &nsID

	e := &srItemHandlerEnv{h: h, info: info}
	e.repo = &model.SourceRepo{ID: uuid.New(), NamespaceID: nsID, Name: "acme/api", URL: "https://github.com/acme/api",
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
	catalog.Create(context.Background(), e.repo)
	assignments.Assign(context.Background(), project.ID, e.repo.ID)

	item, err := h.items.Create(context.Background(), info, "TEST", service.CreateWorkItemInput{Type: "task", Title: "Item"})
	if err != nil {
		t.Fatal(err)
	}
	e.itemNumber = item.ItemNumber
	return e
}

func (e *srItemHandlerEnv) params(repoID string) map[string]string {
	p := map[string]string{"projectKey": "TEST", "itemNumber": strconv.Itoa(e.itemNumber)}
	if repoID != "" {
		p["repoId"] = repoID
	}
	return p
}

func TestWorkItemRepositories_LinkListUnlink(t *testing.T) {
	e := newSRItemHandlerEnv(t)
	body := `{"repository_id":"` + e.repo.ID.String() + `"}`

	for i, want := range []int{http.StatusCreated, http.StatusOK} {
		w := httptest.NewRecorder()
		e.h.LinkRepository(w, srRequest(http.MethodPost, "/", body, e.info, e.params("")))
		if w.Code != want {
			t.Fatalf("link #%d: %d, want %d: %s", i+1, w.Code, want, w.Body.String())
		}
	}

	w := httptest.NewRecorder()
	e.h.ListRepositories(w, srRequest(http.MethodGet, "/", "", e.info, e.params("")))
	var links []map[string]any
	srData(t, w, &links)
	if w.Code != http.StatusOK || len(links) != 1 || links[0]["assigned"] != true || links[0]["linked_by"] != e.info.UserID.String() {
		t.Fatalf("list: %d %v", w.Code, links)
	}

	w = httptest.NewRecorder()
	e.h.UnlinkRepository(w, srRequest(http.MethodDelete, "/", "", e.info, e.params(e.repo.ID.String())))
	if w.Code != http.StatusNoContent {
		t.Fatalf("unlink: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	e.h.UnlinkRepository(w, srRequest(http.MethodDelete, "/", "", e.info, e.params(e.repo.ID.String())))
	if w.Code != http.StatusNotFound {
		t.Fatalf("second unlink: %d", w.Code)
	}
}

func TestWorkItemRepositories_LinkErrors(t *testing.T) {
	e := newSRItemHandlerEnv(t)
	cases := []struct {
		name, body string
		info       *model.AuthInfo
		status     int
		key        string
	}{
		{"unassigned repo", `{"repository_id":"` + uuid.NewString() + `"}`, e.info, http.StatusBadRequest, "repo_not_assigned_to_project"},
		{"invalid id", `{"repository_id":"x"}`, e.info, http.StatusBadRequest, ""},
		{"unauthenticated", `{"repository_id":"` + e.repo.ID.String() + `"}`, nil, http.StatusUnauthorized, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			e.h.LinkRepository(w, srRequest(http.MethodPost, "/", tc.body, tc.info, e.params("")))
			if w.Code != tc.status || (tc.key != "" && !strings.Contains(w.Body.String(), tc.key)) {
				t.Fatalf("status %d body %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestCreateWorkItem_Handler_WithRepositoryIDs(t *testing.T) {
	e := newSRItemHandlerEnv(t)
	body := `{"type":"task","title":"With repo","repository_ids":["` + e.repo.ID.String() + `"]}`
	w := httptest.NewRecorder()
	e.h.Create(w, srRequest(http.MethodPost, "/", body, e.info, map[string]string{"projectKey": "TEST"}))
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var item map[string]any
	srData(t, w, &item)

	w = httptest.NewRecorder()
	e.h.ListRepositories(w, srRequest(http.MethodGet, "/", "", e.info,
		map[string]string{"projectKey": "TEST", "itemNumber": strconv.Itoa(int(item["item_number"].(float64)))}))
	var links []map[string]any
	srData(t, w, &links)
	if len(links) != 1 {
		t.Fatalf("links = %v", links)
	}

	for name, body := range map[string]string{
		"malformed id":    `{"type":"task","title":"Bad","repository_ids":["nope"]}`,
		"unassigned repo": `{"type":"task","title":"Bad","repository_ids":["` + uuid.NewString() + `"]}`,
	} {
		w = httptest.NewRecorder()
		e.h.Create(w, srRequest(http.MethodPost, "/", body, e.info, map[string]string{"projectKey": "TEST"}))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
}

func TestListWorkItems_Handler_RepositoriesParam(t *testing.T) {
	itemRepo := newMockWorkItemRepo()
	h, info, projectKey := workItemTestSetupWithItemRepo(t, itemRepo)
	repoID := uuid.New()

	w := httptest.NewRecorder()
	h.List(w, srRequest(http.MethodGet, "/?repositories="+repoID.String()+",none", "", info, map[string]string{"projectKey": projectKey}))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if itemRepo.lastFilter == nil || !itemRepo.lastFilter.SourceRepoNone ||
		len(itemRepo.lastFilter.SourceRepoIDs) != 1 || itemRepo.lastFilter.SourceRepoIDs[0] != repoID {
		t.Fatalf("filter = %+v", itemRepo.lastFilter)
	}

	w = httptest.NewRecorder()
	h.List(w, srRequest(http.MethodGet, "/?repositories=bogus", "", info, map[string]string{"projectKey": projectKey}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid param: %d", w.Code)
	}
}
```

- [ ] **Step 4: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/handler/ -run 'WorkItemRepositories|WithRepositoryIDs|RepositoriesParam' -v`
Expected: FAIL (build error: `h.LinkRepository undefined`).

- [ ] **Step 5: Implement `api/internal/handler/workitem_source_repo.go`**

```go
package handler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type itemSourceRepoResponse struct {
	sourceRepoResponse
	Assigned bool      `json:"assigned"`
	LinkedBy uuid.UUID `json:"linked_by"`
	LinkedAt time.Time `json:"linked_at"`
}

func toItemSourceRepoResponse(l *model.WorkItemSourceRepo) itemSourceRepoResponse {
	return itemSourceRepoResponse{
		sourceRepoResponse: toSourceRepoResponse(&l.SourceRepo),
		Assigned:           l.Assigned,
		LinkedBy:           l.LinkedBy,
		LinkedAt:           l.LinkedAt.UTC(),
	}
}

func parseItemNumber(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(chi.URLParam(r, "itemNumber"))
	if err != nil || n <= 0 {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid item number")
		return 0, false
	}
	return n, true
}

// ListRepositories handles GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/repositories
func (h *WorkItemHandler) ListRepositories(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	links, err := h.items.ListItemRepos(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to list work item repositories")
		return
	}
	resp := make([]itemSourceRepoResponse, len(links))
	for i := range links {
		resp[i] = toItemSourceRepoResponse(&links[i])
	}
	writeData(w, http.StatusOK, resp)
}

// LinkRepository handles POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/repositories
func (h *WorkItemHandler) LinkRepository(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	repoID, ok := decodeRepositoryID(w, r)
	if !ok {
		return
	}
	link, created, err := h.items.LinkItemRepo(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, repoID)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to link repository")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeData(w, status, toItemSourceRepoResponse(link))
}

// UnlinkRepository handles DELETE /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/repositories/{repoId}
func (h *WorkItemHandler) UnlinkRepository(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	if err := h.items.UnlinkItemRepo(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, repoID); err != nil {
		handleSourceRepoError(w, r, err, "failed to unlink repository")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
```

- [ ] **Step 6: Accept `repository_ids` on create.** In `api/internal/handler/workitem.go`, add a field to `createWorkItemRequest` after `WatcherIDs`:

```go
	RepositoryIDs []string               `json:"repository_ids,omitempty"`
```

In `Create`, directly after the `if req.MilestoneID != nil { … }` block:

```go
	for _, raw := range req.RepositoryIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "invalid repository_ids")
			return
		}
		input.RepositoryIDs = append(input.RepositoryIDs, id)
	}
```

`Create` sends service errors through the work item error mapper. Check that a `model.ErrValidation` keyed error becomes a 400 via `writeErrorFromService` there. `TestCreateWorkItem_Handler_WithRepositoryIDs` covers it.

- [ ] **Step 7: Parse `repositories=` on list.** In `List`, directly after the closing `}` of the `if milestoneRaw != "" { … }` block:

```go
	// Parse repositories (multi-value; "none" = items with no linked repository)
	if raw := q.Get("repositories"); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "none" {
				filter.SourceRepoNone = true
				continue
			}
			id, err := uuid.Parse(part)
			if err != nil {
				writeError(w, http.StatusBadRequest, CodeValidationError, "invalid repositories parameter")
				return
			}
			filter.SourceRepoIDs = append(filter.SourceRepoIDs, id)
		}
	}
```

- [ ] **Step 8: Run the handler package**

Run: `cd api && mise exec -- go test ./internal/handler/ -race -cover`
Expected: PASS, coverage ≥ 80%.

- [ ] **Step 9: Commit**

```bash
git add api/internal/handler/workitem.go api/internal/handler/workitem_test.go api/internal/handler/workitem_source_repo.go api/internal/handler/workitem_source_repo_test.go
git commit -m "Add work item repository link endpoints and filters"
```

---

### Task 11: Worker sync and config

**Files:**
- Create: `api/internal/workers/repo_sync.go`
- Create: `api/internal/workers/repo_sync_test.go`
- Modify: `api/internal/config/config.go` (struct lines ~77-81, `Load()` lines ~153-165, struct literal lines ~200-201)

- [ ] **Step 1: Write the failing tests** in `api/internal/workers/repo_sync_test.go`:

```go
package workers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

type srFakeStore struct {
	repos        map[uuid.UUID]*model.SourceRepo
	results      map[uuid.UUID][]model.SourceRepoSyncResult
	stale        []model.SourceRepo
	staleBefore  time.Time
	pendingAfter time.Time
	limit        int
}

func newSRFakeStore(repos ...*model.SourceRepo) *srFakeStore {
	s := &srFakeStore{repos: map[uuid.UUID]*model.SourceRepo{}, results: map[uuid.UUID][]model.SourceRepoSyncResult{}}
	for _, r := range repos {
		s.repos[r.ID] = r
		s.stale = append(s.stale, *r)
	}
	return s
}

func (s *srFakeStore) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	r, ok := s.repos[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return r, nil
}

func (s *srFakeStore) RecordSync(_ context.Context, id uuid.UUID, res model.SourceRepoSyncResult) error {
	s.results[id] = append(s.results[id], res)
	return nil
}

func (s *srFakeStore) ListStale(_ context.Context, staleBefore, pendingBefore time.Time, limit int) ([]model.SourceRepo, error) {
	s.staleBefore, s.pendingAfter, s.limit = staleBefore, pendingBefore, limit
	return s.stale, nil
}

type srFakeProvider struct {
	errs      map[string]error // by repo URL
	calls     []string
	gotTokens []string
}

func (p *srFakeProvider) Name() string { return model.SourceRepoProviderGitHub }

func (p *srFakeProvider) Fetch(_ context.Context, repoURL, token string) (model.SourceRepoMetadata, error) {
	p.calls = append(p.calls, repoURL)
	p.gotTokens = append(p.gotTokens, token)
	if err := p.errs[repoURL]; err != nil {
		return model.SourceRepoMetadata{}, err
	}
	return model.SourceRepoMetadata{FullName: "acme/api", DefaultBranch: "main", Visibility: "public", Stars: 3}, nil
}

type srFakeDecryptor struct{ err error }

func (d srFakeDecryptor) Decrypt(s string) (string, error) {
	if d.err != nil {
		return "", d.err
	}
	return strings.TrimPrefix(s, "enc:"), nil
}

var srFixedNow = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func newTestSyncer(store *srFakeStore, p *srFakeProvider, dec srFakeDecryptor) *RepoSyncer {
	s := NewRepoSyncer(store, dec, map[string]vcs.Provider{model.SourceRepoProviderGitHub: p}, zerolog.Nop())
	s.now = func() time.Time { return srFixedNow }
	return s
}

func ghRepo(url string) *model.SourceRepo {
	return &model.SourceRepo{ID: uuid.New(), URL: url, Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncPending}
}

func syncPayload(t *testing.T, id uuid.UUID) []byte {
	t.Helper()
	b, err := json.Marshal(model.RepositorySyncEvent{RepositoryID: id})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRepoSyncTask_Name(t *testing.T) {
	if got := NewRepoSyncTask(nil, zerolog.Nop()).Name(); got != model.EventRepositorySync {
		t.Fatalf("Name() = %q, want %q", got, model.EventRepositorySync)
	}
}

func TestRepoSyncTask_SuccessRecordsMetadataAndDecryptsToken(t *testing.T) {
	repo := ghRepo("https://github.com/acme/api")
	tok := "enc:secret"
	repo.TokenEnc = &tok
	store, p := newSRFakeStore(repo), &srFakeProvider{}
	task := NewRepoSyncTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

	if err := task.Execute(context.Background(), syncPayload(t, repo.ID)); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(p.gotTokens) != 1 || p.gotTokens[0] != "secret" {
		t.Fatalf("tokens = %v", p.gotTokens)
	}
	res := store.results[repo.ID]
	if len(res) != 1 || res[0].Status != model.SourceRepoSyncOK || res[0].Metadata == nil ||
		res[0].Metadata.FullName != "acme/api" || !res[0].SyncedAt.Equal(srFixedNow) {
		t.Fatalf("results = %+v", res)
	}
}

func TestRepoSyncTask_PermanentErrorsAreRecordedNotRetried(t *testing.T) {
	cases := map[error]string{
		vcs.ErrNotFound:    model.SourceRepoErrNotFound,
		vcs.ErrAuth:        model.SourceRepoErrAuthFailed,
		vcs.ErrRateLimited: model.SourceRepoErrRateLimited,
	}
	for fetchErr, key := range cases {
		t.Run(key, func(t *testing.T) {
			repo := ghRepo("https://github.com/acme/api")
			store := newSRFakeStore(repo)
			p := &srFakeProvider{errs: map[string]error{repo.URL: fetchErr}}
			task := NewRepoSyncTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

			if err := task.Execute(context.Background(), syncPayload(t, repo.ID)); err != nil {
				t.Fatalf("permanent failure must not be retried, got %v", err)
			}
			res := store.results[repo.ID]
			if len(res) != 1 || res[0].Status != model.SourceRepoSyncError || res[0].ErrorKey == nil || *res[0].ErrorKey != key || res[0].Metadata != nil {
				t.Fatalf("results = %+v", res)
			}
		})
	}
}

func TestRepoSyncTask_TransientErrorIsRecordedAndReturned(t *testing.T) {
	repo := ghRepo("https://github.com/acme/api")
	store := newSRFakeStore(repo)
	p := &srFakeProvider{errs: map[string]error{repo.URL: errors.New("connection reset")}}
	task := NewRepoSyncTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

	if err := task.Execute(context.Background(), syncPayload(t, repo.ID)); err == nil {
		t.Fatal("transient failure must be returned so the dispatcher redelivers it")
	}
	res := store.results[repo.ID]
	if len(res) != 1 || *res[0].ErrorKey != model.SourceRepoErrFetchFailed || res[0].SyncedAt.IsZero() {
		t.Fatalf("results = %+v", res)
	}
}

func TestRepoSyncTask_Noops(t *testing.T) {
	generic := &model.SourceRepo{ID: uuid.New(), URL: "https://gitlab.com/a/b", Provider: model.SourceRepoProviderGeneric}
	store, p := newSRFakeStore(generic), &srFakeProvider{}
	task := NewRepoSyncTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

	for name, payload := range map[string][]byte{
		"missing repo": syncPayload(t, uuid.New()),
		"generic repo": syncPayload(t, generic.ID),
		"bad payload":  []byte(`{`),
		"nil id":       []byte(`{}`),
	} {
		if err := task.Execute(context.Background(), payload); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(p.calls) != 0 || len(store.results) != 0 {
		t.Fatalf("no-op payloads fetched %v / recorded %v", p.calls, store.results)
	}
}

func TestRepoSyncTask_DecryptFailureRecordsAuthFailed(t *testing.T) {
	repo := ghRepo("https://github.com/acme/api")
	tok := "enc:x"
	repo.TokenEnc = &tok
	store, p := newSRFakeStore(repo), &srFakeProvider{}
	task := NewRepoSyncTask(newTestSyncer(store, p, srFakeDecryptor{err: errors.New("bad key")}), zerolog.Nop())

	if err := task.Execute(context.Background(), syncPayload(t, repo.ID)); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(p.calls) != 0 {
		t.Fatal("must not call the provider without a usable token")
	}
	if res := store.results[repo.ID]; len(res) != 1 || *res[0].ErrorKey != model.SourceRepoErrAuthFailed {
		t.Fatalf("results = %+v", res)
	}
}

func TestRepoRefreshTask_WindowsAndStopOnRateLimit(t *testing.T) {
	a, b, c := ghRepo("https://github.com/a/a"), ghRepo("https://github.com/b/b"), ghRepo("https://github.com/c/c")
	store := newSRFakeStore(a, b, c)
	p := &srFakeProvider{errs: map[string]error{b.URL: vcs.ErrRateLimited}}
	task := NewRepoRefreshTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !store.staleBefore.Equal(srFixedNow.Add(-24*time.Hour)) || !store.pendingAfter.Equal(srFixedNow.Add(-10*time.Minute)) || store.limit != 50 {
		t.Fatalf("windows: stale %v pending %v limit %d", store.staleBefore, store.pendingAfter, store.limit)
	}
	if len(p.calls) != 2 {
		t.Fatalf("calls = %v, want the batch to stop after the rate-limited repo", p.calls)
	}
}

func TestRepoRefreshTask_ContinuesPastPermanentAndJoinsTransient(t *testing.T) {
	a, b, c := ghRepo("https://github.com/a/a"), ghRepo("https://github.com/b/b"), ghRepo("https://github.com/c/c")
	store := newSRFakeStore(a, b, c)
	p := &srFakeProvider{errs: map[string]error{a.URL: vcs.ErrNotFound, b.URL: errors.New("timeout")}}
	task := NewRepoRefreshTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

	err := task.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("Run error = %v, want the transient failure", err)
	}
	if len(p.calls) != 3 {
		t.Fatalf("calls = %v", p.calls)
	}
}
```

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd api && mise exec -- go test ./internal/workers/ -run 'RepoSync|RepoRefresh' -v`
Expected: FAIL (build error: `undefined: NewRepoSyncer`).

- [ ] **Step 3: Implement `api/internal/workers/repo_sync.go`**

```go
package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

const (
	repoRefreshBatch = 50
	repoStaleAfter   = 24 * time.Hour
	// repoPendingAfter re-queues repositories whose create-time sync event
	// was lost (e.g. the worker was down).
	repoPendingAfter = 10 * time.Minute
)

// repoSyncStore is the persistence RepoSyncer needs (repository.SourceRepoRepository).
type repoSyncStore interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error)
	RecordSync(ctx context.Context, id uuid.UUID, result model.SourceRepoSyncResult) error
	ListStale(ctx context.Context, staleBefore, pendingBefore time.Time, limit int) ([]model.SourceRepo, error)
}

// repoTokenDecryptor decrypts stored tokens (crypto.Encryptor).
type repoTokenDecryptor interface {
	Decrypt(encoded string) (string, error)
}

// RepoSyncer fetches a repository's metadata from its provider and records
// the outcome. Both RepoSyncTask and RepoRefreshTask use it.
type RepoSyncer struct {
	store     repoSyncStore
	decryptor repoTokenDecryptor
	providers map[string]vcs.Provider
	now       func() time.Time
	logger    zerolog.Logger
}

// NewRepoSyncer creates a RepoSyncer. providers is keyed by provider name;
// repositories whose provider has no entry are never synced.
func NewRepoSyncer(store repoSyncStore, decryptor repoTokenDecryptor, providers map[string]vcs.Provider, logger zerolog.Logger) *RepoSyncer {
	return &RepoSyncer{store: store, decryptor: decryptor, providers: providers, now: time.Now, logger: logger}
}

// Sync syncs the repository with the given ID. It returns nil when there is
// nothing to do or the sync succeeded, an error matching a vcs sentinel
// (see isPermanentSyncError) after recording a permanent failure, and any
// other error for a transient failure worth retrying.
func (s *RepoSyncer) Sync(ctx context.Context, id uuid.UUID) error {
	repo, err := s.store.GetByID(ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return nil // deleted since the event was published
	}
	if err != nil {
		return fmt.Errorf("loading repository %s: %w", id, err)
	}
	return s.syncRepo(ctx, repo)
}

func (s *RepoSyncer) syncRepo(ctx context.Context, repo *model.SourceRepo) error {
	provider, ok := s.providers[repo.Provider]
	if !ok {
		return nil
	}

	token := ""
	if repo.HasToken() {
		plain, err := s.decryptor.Decrypt(*repo.TokenEnc)
		if err != nil {
			if recErr := s.record(ctx, repo.ID, failure(model.SourceRepoErrAuthFailed, s.now())); recErr != nil {
				return recErr
			}
			return fmt.Errorf("%w: decrypting token: %v", vcs.ErrAuth, err)
		}
		token = plain
	}

	md, err := provider.Fetch(ctx, repo.URL, token)
	if err != nil {
		if recErr := s.record(ctx, repo.ID, failure(syncErrorKey(err), s.now())); recErr != nil {
			return recErr
		}
		return fmt.Errorf("syncing repository %s: %w", repo.ID, err)
	}
	return s.record(ctx, repo.ID, model.SourceRepoSyncResult{
		Status: model.SourceRepoSyncOK, Metadata: &md, SyncedAt: s.now().UTC(),
	})
}

// record stores a result. A repository deleted mid-sync is not an error.
func (s *RepoSyncer) record(ctx context.Context, id uuid.UUID, result model.SourceRepoSyncResult) error {
	if err := s.store.RecordSync(ctx, id, result); err != nil && !errors.Is(err, model.ErrNotFound) {
		return fmt.Errorf("recording repository sync: %w", err)
	}
	return nil
}

func failure(key string, at time.Time) model.SourceRepoSyncResult {
	return model.SourceRepoSyncResult{Status: model.SourceRepoSyncError, ErrorKey: &key, SyncedAt: at.UTC()}
}

func syncErrorKey(err error) string {
	switch {
	case errors.Is(err, vcs.ErrNotFound):
		return model.SourceRepoErrNotFound
	case errors.Is(err, vcs.ErrAuth):
		return model.SourceRepoErrAuthFailed
	case errors.Is(err, vcs.ErrRateLimited):
		return model.SourceRepoErrRateLimited
	default:
		return model.SourceRepoErrFetchFailed
	}
}

// isPermanentSyncError reports whether err is a recorded outcome that an
// immediate retry cannot change.
func isPermanentSyncError(err error) bool {
	return errors.Is(err, vcs.ErrNotFound) || errors.Is(err, vcs.ErrAuth) ||
		errors.Is(err, vcs.ErrRateLimited) || errors.Is(err, vcs.ErrInvalidURL)
}

// RepoSyncTask handles repository.sync events.
type RepoSyncTask struct {
	syncer *RepoSyncer
	logger zerolog.Logger
}

// NewRepoSyncTask creates a RepoSyncTask.
func NewRepoSyncTask(syncer *RepoSyncer, logger zerolog.Logger) *RepoSyncTask {
	return &RepoSyncTask{syncer: syncer, logger: logger}
}

// Name returns model.EventRepositorySync, the subject SourceRepoService publishes.
func (t *RepoSyncTask) Name() string { return model.EventRepositorySync }

// Execute syncs the repository in the payload. Permanent failures are
// recorded and acknowledged; transient ones are returned for redelivery.
func (t *RepoSyncTask) Execute(ctx context.Context, payload []byte) error {
	var evt model.RepositorySyncEvent
	if err := json.Unmarshal(payload, &evt); err != nil || evt.RepositoryID == uuid.Nil {
		t.logger.Error().Err(err).Msg("invalid repository sync payload")
		return nil
	}
	err := t.syncer.Sync(ctx, evt.RepositoryID)
	if err != nil && isPermanentSyncError(err) {
		t.logger.Info().Err(err).Str("repository_id", evt.RepositoryID.String()).Msg("repository sync failed permanently")
		return nil
	}
	return err
}

// RepoRefreshTask re-syncs stale repositories on a schedule.
type RepoRefreshTask struct {
	syncer *RepoSyncer
	logger zerolog.Logger
}

// NewRepoRefreshTask creates a RepoRefreshTask.
func NewRepoRefreshTask(syncer *RepoSyncer, logger zerolog.Logger) *RepoRefreshTask {
	return &RepoRefreshTask{syncer: syncer, logger: logger}
}

// Run syncs up to repoRefreshBatch stale repositories, oldest first. It stops
// at the first rate limit, so the remaining repos are not marked
// rate-limited, and returns the joined transient failures.
func (t *RepoRefreshTask) Run(ctx context.Context) error {
	now := t.syncer.now().UTC()
	repos, err := t.syncer.store.ListStale(ctx, now.Add(-repoStaleAfter), now.Add(-repoPendingAfter), repoRefreshBatch)
	if err != nil {
		return fmt.Errorf("listing stale repositories: %w", err)
	}
	var errs []error
	for i := range repos {
		if ctx.Err() != nil {
			break
		}
		err := t.syncer.syncRepo(ctx, &repos[i])
		if errors.Is(err, vcs.ErrRateLimited) {
			t.logger.Warn().Msg("provider rate limit reached; stopping repository refresh batch")
			break
		}
		if err != nil && !isPermanentSyncError(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
```

- [ ] **Step 4: Add the config value** in `api/internal/config/config.go`. In the struct, after `TokenCleanupInterval`:

```go
	RepoSyncInterval time.Duration // How often the worker re-syncs stale source repositories (default: 1h)
```

In `Load()`, after the `tokenCleanupInterval` block:

```go
	repoSyncInterval := 1 * time.Hour
	if v := os.Getenv("REPO_SYNC_INTERVAL"); v != "" {
		if parsed, err := time.ParseDuration(v); err == nil && parsed > 0 {
			repoSyncInterval = parsed
		}
	}
```

In the returned struct literal, after `TokenCleanupInterval: tokenCleanupInterval,`:

```go
		RepoSyncInterval:     repoSyncInterval,
```

`config` has no test file; this follows the untested `TOKEN_CLEANUP_INTERVAL` pattern beside it.

- [ ] **Step 5: Run the tests**

Run: `cd api && mise exec -- go test ./internal/workers/ ./internal/config/ -race -cover`
Expected: PASS. `workers` stays ≥ 80%.

- [ ] **Step 6: Commit**

```bash
git add api/internal/workers/repo_sync.go api/internal/workers/repo_sync_test.go api/internal/config/config.go
git commit -m "Add repository sync worker tasks"
```

---

### Task 12: Wire the server and the worker

**Files:**
- Modify: `api/cmd/server/main.go`:
  - repositories (lines ~76-112)
  - `NewWorkItemService` options (line ~165)
  - after the encryptor (line ~238)
  - publishers (lines ~258-269)
  - handlers (lines ~308-327)
  - routes (lines ~436-457, ~586, ~616)
- Modify: `api/cmd/worker/main.go`:
  - repositories (lines ~55-72)
  - after `dispatcher.Register(embedBackfill)` (line ~209)
  - after the `token.cleanup` `scheduler.Add` (line ~276)

- [ ] **Step 1: Server: repositories.** After `namespaceMemberRepo := repository.NewNamespaceMemberRepository(db)`:

```go
	sourceRepoRepo := repository.NewSourceRepoRepository(db)
	projectSourceRepoRepo := repository.NewProjectSourceRepoRepository(db)
	workItemSourceRepoRepo := repository.NewWorkItemSourceRepoRepository(db)
```

- [ ] **Step 2: Server: work item option.** Add as the last argument of `service.NewWorkItemService(`, after `service.WithDescriptionRevisions(descriptionRevisionRepo),`:

```go
		service.WithSourceRepos(workItemSourceRepoRepo, sourceRepoRepo, projectSourceRepoRepo),
```

- [ ] **Step 3: Server: the service needs the encryptor**, so construct it directly after the `encryptor, err := crypto.NewEncryptor(encKey)` error check:

```go
	sourceRepoService := service.NewSourceRepoService(service.SourceRepoDeps{
		Repos:       sourceRepoRepo,
		Assignments: projectSourceRepoRepo,
		Namespaces:  namespaceRepo,
		NSMembers:   namespaceMemberRepo,
		Projects:    projectRepo,
		Members:     projectMemberRepo,
		Encryptor:   encryptor,
	})
	namespaceService.SetSourceRepoAssignments(projectSourceRepoRepo)
```

- [ ] **Step 4: Server: publisher.** After `namespaceService.SetPublisher(publisher)`:

```go
	sourceRepoService.SetPublisher(publisher)
```

- [ ] **Step 5: Server: handler.** After `namespaces := handler.NewNamespaceHandler(namespaceService, cfg.BaseURL)`:

```go
	sourceRepos := handler.NewSourceRepoHandler(sourceRepoService)
```

- [ ] **Step 6: Server: routes.**

(a) Inside `r.Route("/{slug}", …)` under `/namespaces`, after the `r.Route("/invites", …)` block:

```go
					r.Route("/"+handler.PathRepositories, func(r chi.Router) {
						r.Get("/", sourceRepos.ListNamespace)
						r.Post("/", sourceRepos.CreateNamespace)
						r.Route("/{repoId}", func(r chi.Router) {
							r.Get("/", sourceRepos.GetNamespace)
							r.Patch("/", sourceRepos.UpdateNamespace)
							r.Delete("/", sourceRepos.DeleteNamespace)
							r.Post("/sync", sourceRepos.SyncNamespace)
						})
					})
```

(b) In the namespace-scoped project routes, in the same `ExcludeCustomer` group as `r.Route("/"+handler.PathMilestones, …)`, directly after that block:

```go
						r.Route("/"+handler.PathRepositories, func(r chi.Router) {
							r.Get("/", sourceRepos.ListProject)
							r.Get("/available", sourceRepos.ListAvailableProject)
							r.Post("/", sourceRepos.AssignProject)
							r.Delete("/{repoId}", sourceRepos.UnassignProject)
						})
```

(c) Inside `r.Route("/{itemNumber}", …)`, directly after the `r.Route("/"+handler.PathRelations, …)` block:

```go
								r.Route("/"+handler.PathRepositories, func(r chi.Router) {
									r.Get("/", items.ListRepositories)
									r.Post("/", items.LinkRepository)
									r.Delete("/{repoId}", items.UnlinkRepository)
								})
```

- [ ] **Step 7: Worker.** Add `"net/http"`, `"github.com/aidan-bailey/weaver/internal/vcs"` and `vcsgithub "github.com/aidan-bailey/weaver/internal/vcs/github"` to the imports. Add `sourceRepoRepo := repository.NewSourceRepoRepository(db)` to the repository block. After `dispatcher.Register(embedBackfill)`:

```go
	// Source repository metadata sync
	repoSyncer := workers.NewRepoSyncer(sourceRepoRepo, encryptor, map[string]vcs.Provider{
		model.SourceRepoProviderGitHub: vcsgithub.New(vcsgithub.DefaultBaseURL, &http.Client{Timeout: 15 * time.Second}),
	}, log.Logger)
	dispatcher.Register(workers.NewRepoSyncTask(repoSyncer, log.Logger))
```

Add `"github.com/aidan-bailey/weaver/internal/model"` to the imports if the worker does not import it already. After the `token.cleanup` `scheduler.Add(...)` block:

```go
	repoRefresh := workers.NewRepoRefreshTask(repoSyncer, log.Logger)
	scheduler.Add(workers.PeriodicTask{
		Name:     "repository.refresh",
		Interval: cfg.RepoSyncInterval,
		Fn:       repoRefresh.Run,
	})
```

- [ ] **Step 8: Build and run the whole API suite**

Run: `make test-api`
Expected: PASS for every package, with no package dropping below its previous coverage.

- [ ] **Step 9: Smoke-test against the dev stack.** This is the entry point the real client hits.

Run `make dev`. In another shell, with an admin token in `$TOKEN` (log in at `/api/v1/auth/login`), run:

```bash
curl -s -X POST localhost:8080/api/v1/namespaces/default/repositories \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"url":"https://github.com/golang/go"}' | jq '.data | {name, url, provider, sync_status, has_token}'
sleep 5
curl -s localhost:8080/api/v1/namespaces/default/repositories -H "Authorization: Bearer $TOKEN" \
  | jq '.data[] | {name, sync_status, default_branch, stars}'
```

Expected:
- The first call prints `"sync_status": "pending"`.
- After the worker runs, the list prints `"sync_status": "ok"` with `default_branch` and `stars` set.
- If the machine has no internet, the list prints `"sync_status": "error"` with `sync_error: "repo_fetch_failed"`. That still proves the event round trip.

- [ ] **Step 10: Commit**

```bash
git add api/cmd/server/main.go api/cmd/worker/main.go
git commit -m "Wire source repositories into the server and worker"
```

---

### Task 13: Final Part 1 gate

- [ ] **Step 1:** Run `make test-api` and `make lint-docs`.
  Expected: both PASS.
- [ ] **Step 2:** Run `cd api && mise exec -- go vet ./...`.
  Expected: no output.
- [ ] **Step 3:** Check the event-name rule from `api/CLAUDE.md`. The `Publish` subject and `Name()` must be the same string.
  Run: `grep -rn "EventRepositorySync" api/internal api/cmd`
  Expected: hits in `model/source_repo.go`, `service/source_repo.go` (the publish), `workers/repo_sync.go` (`Name()`) and the tests.

---

### Task 14: Record the spec deviations

**Files:**
- Modify: `docs/superpowers/specs/2026-11-28-namespace-repositories-design.md`

- [ ] **Step 1: Add a section** at the end of the spec:

```markdown
## Amendments (2026-11-28, during planning)

1. `repository_ids` on create: every ID is validated before the item is inserted, then all links go in one statement. They are not in the item's transaction, because the repository layer has no cross-repository transactions. A link failure after the insert is logged, not returned.
2. Activity events use `recordEventWithMetadata` with `{repository_id, repository_name, repository_url}`, like `relation_added`.
3. `vcs.Provider` has no `Matches`; `vcs.Normalize` picks the provider. `Fetch` returns `model.SourceRepoMetadata`.
4. New endpoint `GET /{ns}/projects/{key}/repositories/available` (project owner/admin): the namespace catalog minus the project's assigned repos. Project admins pick repos without namespace membership.
5. Moving a project to another namespace clears its assignments. Linking also checks that the repo is in the project's namespace.
6. `SavedSearchFilters` (typed) gains `repositories`.
7. The default namespace has no reachable Namespace Settings page, so its catalog is managed from a System Settings → Repositories page (system admins). Other namespaces use the Namespace Settings tab.
8. On the work item page, repositories are a "Repositories" tab beside "Relations", not a block inside it.
9. A manual refresh (`POST …/sync`) marks the repository `pending` before publishing, so the catalog UI, which polls while any repository is pending, shows the refresh land.
```

- [ ] **Step 2: Commit**

```bash
git add docs/superpowers/specs/2026-11-28-namespace-repositories-design.md
git commit -m "Record namespace repository spec amendments"
```
