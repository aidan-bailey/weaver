# GitHub App, Part 1: Backend Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The API and worker can authenticate GitHub metadata syncs as a GitHub App installation, system admins grant installations to namespaces, and namespace owners/admins list an installation's repositories to pick from. Part 2 (`2026-11-30-github-app-2-frontend.md`) and Part 3 (`2026-11-30-github-app-3-e2e-docs.md`) build on it.

**Architecture:** `api/internal/vcs/github/app` signs App JWTs, mints and caches installation tokens, and lists installations and their repos. Two new tables hold installations and namespace grants. `GitHubAppService` reconciles installations, manages grants, serves the picker and tells `SourceRepoService` which owners a namespace's installations cover. The worker's `RepoSyncer` resolves a repo's token (its PAT, else a granted installation's token, else none), and `repository.refresh` reconciles installations first.

**Tech Stack:** Go, `database/sql` + `lib/pq`, chi, zerolog, `golang-jwt/jwt/v5` (already in `api/go.mod`), golang-migrate.

**Spec:** `docs/superpowers/specs/2026-11-30-github-app-design.md`.

---

## Repo rules that apply to every task

From `CLAUDE.md`, `api/CLAUDE.md`, `api/internal/database/CLAUDE.md` and `api/internal/workers/CLAUDE.md`:

- Run Go through mise: `cd api && mise exec -- go test ./internal/<pkg>/... -race`. Never a bare `go`.
- Dependencies point `handler → service → repository`. `service` declares the interfaces `repository` implements.
- Wrap every returned error with `%w` and context. User-facing validation errors are `model.NewKeyedError(sentinel, "snake_key", "english message", params)` and reach clients through `writeErrorFromService`.
- Log through `log.Ctx(ctx)` in the API; workers use their injected `zerolog.Logger`.
- Never add JSON tags to `model.SourceRepo`; serialize it only through `toSourceRepoResponse`.
- Times are written in UTC. Migrations come only from `make migrate-new`.
- The only event published is the existing `repository.sync`; no new `Task`.
- **Never** add a `Co-Authored-By` trailer to a commit (`.githooks/commit-msg` rejects it). No work item ID was given, so messages have no `[KEY-N]` prefix.
- **Landmine (nil interfaces):** when the App is not configured, leave every interface-typed App dependency unset. Assigning a nil `*app.Client` to an interface makes the interface non-nil, and the "not configured" branches stop working without any error.

## Contract (names Parts 2–3 rely on)

**Config:** `GITHUB_APP_CLIENT_ID`, `GITHUB_APP_SLUG`, `GITHUB_APP_PRIVATE_KEY` | `GITHUB_APP_PRIVATE_KEY_FILE`, `GITHUB_API_URL` (default `https://api.github.com`).

**HTTP API** (under `/api/v1`, `{"data": ...}` envelope):

| Method | Path | Who | Result |
|---|---|---|---|
| GET | `/admin/github-app` | system admin | `GitHubAppView` |
| POST | `/admin/github-app/installations/reconcile` | system admin | `GitHubAppView`; 400 `github_app_not_configured` |
| PUT | `/admin/github-app/installations/{installationId}/namespaces/{slug}` | system admin | 204; 404; 400 `github_app_installation_inactive` |
| DELETE | `/admin/github-app/installations/{installationId}/namespaces/{slug}` | system admin | 204; 404 |
| GET | `/namespaces/{slug}/github-installations` | ns owner/admin | `[GitHubInstallation]` (active, granted; `[]` when not configured) |
| GET | `/namespaces/{slug}/github-installations/{installationId}/repositories` | ns owner/admin | `GitHubAppRepoList`; 404 not granted/inactive; 400 `github_app_not_configured`, `github_app_installation_unavailable`, `repo_rate_limited` |

`GitHubInstallation` JSON: `{id, installation_id, account_login, account_type, repository_selection, status, last_reconciled_at, created_at, updated_at}`.
`GitHubAppView`: `{configured, install_url, installations: [GitHubInstallation + {namespaces: [{slug, name}]}]}`.
`GitHubAppRepoList`: `{repositories: [{full_name, url, description, private, archived, registered}], truncated}`.

Catalog and project repository responses gain `auth: "token" | "app" | "none"`. Work item repository responses omit it (`omitempty`), because `WorkItemService` builds them.

**Error keys:** `github_app_not_configured`, `github_app_installation_inactive`, `github_app_installation_unavailable`, sync-result key `repo_app_unavailable`. (Part 2 adds them to every locale.)

---

## File structure

| File | Responsibility |
|---|---|
| `api/internal/vcs/vcs.go` (modify) | App sentinels, `GitHubOwner` |
| `api/internal/model/github_app.go` (create) | installation, grant, view and picker types; status, auth and error-key constants |
| `api/internal/model/source_repo.go` (modify) | `SourceRepo.AuthSource` |
| `api/internal/config/github_app.go` (create) | `LoadGitHubApp` |
| `api/internal/config/config.go` (modify) | `GitHubAPIURL` |
| `api/internal/vcs/github/app/app.go` (create) | JWT, token cache, HTTP helpers |
| `api/internal/vcs/github/app/list.go` (create) | `ListInstallations`, `ListInstallationRepos`, pagination |
| `api/internal/database/migrations/000064_create_github_installations.*.sql` (create) | tables |
| `api/internal/repository/github_installation.go` (create) | installation + grant persistence |
| `api/internal/repository/source_repo.go` (modify) | `ListGitHubWithoutTokenByOwner` |
| `api/internal/service/namespace_access.go` (create) | `resolveNamespace`, shared by both services |
| `api/internal/service/github_app.go` (create) | `GitHubAppService` |
| `api/internal/service/source_repo.go` (modify) | auth annotation |
| `api/internal/workers/repo_sync.go` (modify) | token resolution, reconcile hook |
| `api/internal/handler/github_app.go` (create) | admin + namespace endpoints |
| `api/internal/handler/source_repo.go` (modify) | `auth` in the DTO |
| `api/cmd/server/main.go`, `api/cmd/worker/main.go` (modify) | wiring and routes |

---

### Task 1: `vcs` sentinels and `GitHubOwner`

**Files:**
- Modify: `api/internal/vcs/vcs.go` (sentinel block at lines 15-22; add a function after `DefaultName`)
- Test: `api/internal/vcs/vcs_test.go`

- [ ] **Step 1: Write the failing test** (append to `api/internal/vcs/vcs_test.go`)

```go
func TestGitHubOwner(t *testing.T) {
	tests := []struct {
		in        string
		wantOwner string
		wantOK    bool
	}{
		{"https://github.com/acme/api", "acme", true},
		{"https://GitHub.com/Acme/api", "Acme", true},
		{"https://gitlab.com/acme/api", "", false},
		{"https://github.com/acme", "", false},
		{"https://github.com/acme/api/extra", "", false},
		{"::not a url", "", false},
	}
	for _, tt := range tests {
		owner, ok := GitHubOwner(tt.in)
		if owner != tt.wantOwner || ok != tt.wantOK {
			t.Errorf("GitHubOwner(%q) = %q, %v; want %q, %v", tt.in, owner, ok, tt.wantOwner, tt.wantOK)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `cd api && mise exec -- go test ./internal/vcs/ -run TestGitHubOwner -v`
Expected: FAIL, `undefined: GitHubOwner`.

- [ ] **Step 3: Implement**

In `api/internal/vcs/vcs.go`, add after the existing sentinel `var (...)` block:

```go
// GitHub App sentinels. ErrInstallationGone and ErrInstallationSuspended mean
// GitHub no longer lets the App use an installation; ErrAppAuth means GitHub
// rejected the App's own credentials (private key, client ID or clock skew).
var (
	ErrInstallationGone      = errors.New("github app installation not found")
	ErrInstallationSuspended = errors.New("github app installation suspended")
	ErrAppAuth               = errors.New("github app authentication failed")
)
```

and after `DefaultName`:

```go
// GitHubOwner returns the owner of a normalized github.com repository URL
// ("https://github.com/owner/repo"). ok is false for any other URL.
func GitHubOwner(normalized string) (string, bool) {
	u, err := url.Parse(normalized)
	if err != nil || strings.ToLower(u.Hostname()) != githubHost {
		return "", false
	}
	segments := splitPath(u.Path)
	if len(segments) != 2 {
		return "", false
	}
	return segments[0], true
}
```

- [ ] **Step 4: Run the package tests**

Run: `cd api && mise exec -- go test ./internal/vcs/ -race -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/vcs/vcs.go api/internal/vcs/vcs_test.go
git commit -m "Add GitHub App sentinels and GitHubOwner to vcs"
```

---

### Task 2: Model types

**Files:**
- Create: `api/internal/model/github_app.go`
- Modify: `api/internal/model/source_repo.go` (the `SourceRepo` struct)

- [ ] **Step 1: Create `api/internal/model/github_app.go`**

```go
package model

import (
	"time"

	"github.com/google/uuid"
)

// GitHub App installation statuses.
const (
	GitHubInstallationActive    = "active"
	GitHubInstallationSuspended = "suspended"
	GitHubInstallationRemoved   = "removed"
)

// Source repository auth sources: SourceRepo.AuthSource and the API's "auth".
const (
	SourceRepoAuthToken = "token"
	SourceRepoAuthApp   = "app"
	SourceRepoAuthNone  = "none"
)

// SourceRepoErrAppUnavailable is the sync error key for a repository whose
// GitHub App installation is gone or suspended, or whose App credentials
// GitHub rejected. It is stored in sync_error, so never rename it.
const SourceRepoErrAppUnavailable = "repo_app_unavailable"

// GitHubInstallation is an installation of this instance's GitHub App on a
// GitHub account. It holds no secret.
type GitHubInstallation struct {
	ID                  uuid.UUID `json:"id"`
	InstallationID      int64     `json:"installation_id"`
	AccountLogin        string    `json:"account_login"`
	AccountType         string    `json:"account_type"`
	RepositorySelection string    `json:"repository_selection"`
	Status              string    `json:"status"`
	LastReconciledAt    time.Time `json:"last_reconciled_at"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// GitHubInstallationGrant is one namespace an installation is granted to.
type GitHubInstallationGrant struct {
	InstallationID uuid.UUID `json:"-"`
	NamespaceID    uuid.UUID `json:"-"`
	Slug           string    `json:"slug"`
	DisplayName    string    `json:"name"`
}

// GitHubInstallationView is an installation with the namespaces granted it.
type GitHubInstallationView struct {
	GitHubInstallation
	Namespaces []GitHubInstallationGrant `json:"namespaces"`
}

// GitHubAppView is the system admin's view of the App.
type GitHubAppView struct {
	Configured    bool                     `json:"configured"`
	InstallURL    string                   `json:"install_url"`
	Installations []GitHubInstallationView `json:"installations"`
}

// GitHubAppRepo is a repository an installation can see, as the picker shows it.
type GitHubAppRepo struct {
	FullName    string `json:"full_name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Private     bool   `json:"private"`
	Archived    bool   `json:"archived"`
	Registered  bool   `json:"registered"` // already in the namespace catalog
}

// GitHubAppRepoList is the picker's list. Truncated is set when the
// installation has more repositories than one listing returns.
type GitHubAppRepoList struct {
	Repositories []GitHubAppRepo `json:"repositories"`
	Truncated    bool            `json:"truncated"`
}
```

- [ ] **Step 2: Add `AuthSource` to `SourceRepo`**

In `api/internal/model/source_repo.go`, add after `LastSyncedAt` in `SourceRepo`:

```go
	// AuthSource is one of SourceRepoAuth*, set by SourceRepoService on the
	// repositories it returns; empty where it was not computed.
	AuthSource string
```

- [ ] **Step 3: Build**

Run: `cd api && mise exec -- go build ./...`
Expected: no output.

- [ ] **Step 4: Commit**

```bash
git add api/internal/model/github_app.go api/internal/model/source_repo.go
git commit -m "Add GitHub App installation model types"
```

---

### Task 3: Configuration

**Files:**
- Create: `api/internal/config/github_app.go`, `api/internal/config/github_app_test.go`
- Modify: `api/internal/config/config.go` (`Config` struct and the `cfg := &Config{...}` literal)

- [ ] **Step 1: Write the failing test** (`api/internal/config/github_app_test.go`)

```go
package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"strings"
	"sync"
	"testing"
)

var (
	testKeyOnce sync.Once
	testKey     *rsa.PrivateKey
)

func rsaKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	testKeyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		testKey = k
	})
	return testKey
}

func pkcs1PEM(t *testing.T) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey(t))}))
}

func pkcs8PEM(t *testing.T) string {
	b, err := x509.MarshalPKCS8PrivateKey(rsaKey(t))
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b}))
}

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func noFile(string) ([]byte, error) { return nil, errors.New("no such file") }

func TestLoadGitHubApp_NotConfigured(t *testing.T) {
	app, err := LoadGitHubApp(envOf(nil), noFile)
	if app != nil || err != nil {
		t.Fatalf("got %+v, %v; want nil, nil", app, err)
	}
}

func TestLoadGitHubApp_InlineKeys(t *testing.T) {
	for name, key := range map[string]string{
		"pkcs1":           pkcs1PEM(t),
		"pkcs8":           pkcs8PEM(t),
		"escaped newline": strings.ReplaceAll(pkcs1PEM(t), "\n", `\n`),
	} {
		t.Run(name, func(t *testing.T) {
			app, err := LoadGitHubApp(envOf(map[string]string{
				"GITHUB_APP_CLIENT_ID": "Iv1.abc", "GITHUB_APP_SLUG": "weaver-test", "GITHUB_APP_PRIVATE_KEY": key,
			}), noFile)
			if err != nil {
				t.Fatalf("LoadGitHubApp: %v", err)
			}
			if app.ClientID != "Iv1.abc" || app.Slug != "weaver-test" || app.Key == nil || !app.Key.Equal(rsaKey(t)) {
				t.Fatalf("app = %+v", app)
			}
		})
	}
}

func TestLoadGitHubApp_KeyFile(t *testing.T) {
	var gotPath string
	read := func(p string) ([]byte, error) { gotPath = p; return []byte(pkcs1PEM(t)), nil }
	app, err := LoadGitHubApp(envOf(map[string]string{
		"GITHUB_APP_CLIENT_ID": "Iv1.abc", "GITHUB_APP_SLUG": "weaver-test", "GITHUB_APP_PRIVATE_KEY_FILE": "/run/key.pem",
	}), read)
	if err != nil || app == nil || gotPath != "/run/key.pem" {
		t.Fatalf("got %+v, %v, path %q", app, err, gotPath)
	}
}

func TestLoadGitHubApp_Errors(t *testing.T) {
	base := map[string]string{"GITHUB_APP_CLIENT_ID": "Iv1.abc", "GITHUB_APP_SLUG": "weaver-test"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	tests := map[string]map[string]string{
		"slug only":       {"GITHUB_APP_SLUG": "weaver-test"},
		"no key":          base,
		"both key vars":   with(map[string]string{"GITHUB_APP_PRIVATE_KEY": pkcs1PEM(t), "GITHUB_APP_PRIVATE_KEY_FILE": "/k"}),
		"unreadable file": with(map[string]string{"GITHUB_APP_PRIVATE_KEY_FILE": "/missing"}),
		"bad key":         with(map[string]string{"GITHUB_APP_PRIVATE_KEY": "not a key"}),
	}
	for name, env := range tests {
		t.Run(name, func(t *testing.T) {
			if app, err := LoadGitHubApp(envOf(env), noFile); err == nil {
				t.Fatalf("got %+v, want an error", app)
			}
		})
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `cd api && mise exec -- go test ./internal/config/ -v`
Expected: FAIL, `undefined: LoadGitHubApp`.

- [ ] **Step 3: Implement `api/internal/config/github_app.go`**

```go
package config

import (
	"crypto/rsa"
	"errors"
	"fmt"
	"strings"

	"github.com/golang-jwt/jwt/v5"
)

// DefaultGitHubAPIURL is the public GitHub REST API.
const DefaultGitHubAPIURL = "https://api.github.com"

// GitHubApp is this instance's GitHub App registration.
type GitHubApp struct {
	ClientID string // JWT issuer
	Slug     string // the App's URL slug, for the install link
	Key      *rsa.PrivateKey
}

// LoadGitHubApp reads the GITHUB_APP_* variables through getenv, and the key
// file through readFile. It returns nil, nil when none is set, and an error
// for a partial set, both key variables, an unreadable key file, or a key
// that is not an RSA private key (PKCS#1 or PKCS#8 PEM). An inline key
// without newlines may use the two characters `\n` for them.
func LoadGitHubApp(getenv func(string) string, readFile func(string) ([]byte, error)) (*GitHubApp, error) {
	clientID := strings.TrimSpace(getenv("GITHUB_APP_CLIENT_ID"))
	slug := strings.TrimSpace(getenv("GITHUB_APP_SLUG"))
	inline := strings.TrimSpace(getenv("GITHUB_APP_PRIVATE_KEY"))
	file := strings.TrimSpace(getenv("GITHUB_APP_PRIVATE_KEY_FILE"))

	if clientID == "" && slug == "" && inline == "" && file == "" {
		return nil, nil
	}
	if inline != "" && file != "" {
		return nil, errors.New("set only one of GITHUB_APP_PRIVATE_KEY and GITHUB_APP_PRIVATE_KEY_FILE")
	}
	if clientID == "" || slug == "" || (inline == "" && file == "") {
		return nil, errors.New("GITHUB_APP_CLIENT_ID, GITHUB_APP_SLUG and GITHUB_APP_PRIVATE_KEY or GITHUB_APP_PRIVATE_KEY_FILE must all be set")
	}

	keyPEM := []byte(inline)
	if file != "" {
		b, err := readFile(file)
		if err != nil {
			return nil, fmt.Errorf("reading GITHUB_APP_PRIVATE_KEY_FILE: %w", err)
		}
		keyPEM = b
	} else if !strings.Contains(inline, "\n") {
		keyPEM = []byte(strings.ReplaceAll(inline, `\n`, "\n"))
	}

	key, err := jwt.ParseRSAPrivateKeyFromPEM(keyPEM)
	if err != nil {
		return nil, fmt.Errorf("parsing GitHub App private key: %w", err)
	}
	return &GitHubApp{ClientID: clientID, Slug: slug, Key: key}, nil
}
```

- [ ] **Step 4: Add `GitHubAPIURL` to `Config`**

In `api/internal/config/config.go`, add to the `Config` struct after `GitHubClientSecret string`:

```go
	// GitHub REST API base URL, used by the metadata provider and the GitHub App.
	GitHubAPIURL string
```

and to the `cfg := &Config{...}` literal after `GitHubClientSecret: ...`:

```go
		GitHubAPIURL:        envOrDefault("GITHUB_API_URL", DefaultGitHubAPIURL),
```

- [ ] **Step 5: Run the tests**

Run: `cd api && mise exec -- go test ./internal/config/ -race -v`
Expected: PASS (all four tests).

- [ ] **Step 6: Commit**

```bash
git add api/internal/config/
git commit -m "Load GitHub App configuration from the environment"
```

---

### Task 4: App client: JWT and installation tokens

**Files:**
- Create: `api/internal/vcs/github/app/app.go`, `api/internal/vcs/github/app/app_test.go`

- [ ] **Step 1: Write the failing tests** (`api/internal/vcs/github/app/app_test.go`)

```go
package app

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

var (
	keyOnce sync.Once
	key     *rsa.PrivateKey
)

func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	keyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		key = k
	})
	return key
}

var fixedNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// newTestClient returns a client against h whose clock reads *now.
func newTestClient(t *testing.T, h http.HandlerFunc, now *time.Time) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New(srv.URL, "Iv1.test", testKey(t), srv.Client())
	c.now = func() time.Time { return *now }
	return c, srv
}

// tokenHandler answers access-token requests with tok, expiring at exp, and counts them.
func tokenHandler(count *atomic.Int32, tok string, exp time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"token":%q,"expires_at":%q}`, tok, exp.Format(time.RFC3339))
	}
}

func TestToken_SignsJWTAndSendsHeaders(t *testing.T) {
	now := fixedNow
	var gotAuth, gotPath, gotMethod, gotVersion string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath, gotMethod = r.Header.Get("Authorization"), r.URL.Path, r.Method
		gotVersion = r.Header.Get("X-GitHub-Api-Version")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"token":"ghs_1","expires_at":%q}`, now.Add(time.Hour).Format(time.RFC3339))
	}, &now)

	tok, err := c.Token(context.Background(), 42)
	if err != nil || tok != "ghs_1" {
		t.Fatalf("Token = %q, %v", tok, err)
	}
	if gotMethod != http.MethodPost || gotPath != "/app/installations/42/access_tokens" || gotVersion != apiVersion {
		t.Fatalf("request = %s %s (version %q)", gotMethod, gotPath, gotVersion)
	}

	raw := gotAuth[len("Bearer "):]
	claims := &jwt.RegisteredClaims{}
	_, err = jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithoutClaimsValidation()).
		ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return &testKey(t).PublicKey, nil })
	if err != nil {
		t.Fatalf("JWT does not verify: %v", err)
	}
	if claims.Issuer != "Iv1.test" {
		t.Errorf("iss = %q", claims.Issuer)
	}
	if !claims.IssuedAt.Time.Equal(now.Add(-60 * time.Second)) {
		t.Errorf("iat = %v", claims.IssuedAt.Time)
	}
	if !claims.ExpiresAt.Time.Equal(now.Add(9 * time.Minute)) {
		t.Errorf("exp = %v", claims.ExpiresAt.Time)
	}
}

func TestToken_CachesUntilRefreshMargin(t *testing.T) {
	now := fixedNow
	var count atomic.Int32
	c, _ := newTestClient(t, tokenHandler(&count, "ghs_1", fixedNow.Add(time.Hour)), &now)

	for i := 0; i < 3; i++ {
		if _, err := c.Token(context.Background(), 7); err != nil {
			t.Fatal(err)
		}
	}
	if count.Load() != 1 {
		t.Fatalf("minted %d times, want 1", count.Load())
	}

	now = fixedNow.Add(56 * time.Minute) // 4 minutes left: inside the margin
	if _, err := c.Token(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if count.Load() != 2 {
		t.Fatalf("minted %d times, want a refresh", count.Load())
	}
}

func TestToken_ConcurrentMissMintsOnce(t *testing.T) {
	now := fixedNow
	var count atomic.Int32
	c, _ := newTestClient(t, tokenHandler(&count, "ghs_1", fixedNow.Add(time.Hour)), &now)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Token(context.Background(), 7); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatalf("minted %d times, want 1", count.Load())
	}
}

func TestToken_ErrorMapping(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		headers map[string]string
		want    error // nil = transient (no sentinel)
	}{
		{"gone", http.StatusNotFound, nil, vcs.ErrInstallationGone},
		{"suspended", http.StatusForbidden, nil, vcs.ErrInstallationSuspended},
		{"rate limited 403", http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0"}, vcs.ErrRateLimited},
		{"rate limited 429", http.StatusTooManyRequests, nil, vcs.ErrRateLimited},
		{"bad credentials", http.StatusUnauthorized, nil, vcs.ErrAppAuth},
		{"server error", http.StatusInternalServerError, nil, nil},
	}
	sentinels := []error{vcs.ErrInstallationGone, vcs.ErrInstallationSuspended, vcs.ErrRateLimited, vcs.ErrAppAuth}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := fixedNow
			c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tt.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tt.status)
			}, &now)
			_, err := c.Token(context.Background(), 1)
			if err == nil {
				t.Fatal("want an error")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if tt.want == nil {
				for _, s := range sentinels {
					if errors.Is(err, s) {
						t.Fatalf("transient error %v matches %v", err, s)
					}
				}
			}
		})
	}
}

func TestToken_BadJSONAndEmptyToken(t *testing.T) {
	for name, body := range map[string]string{"bad json": `{`, "empty token": `{"token":""}`} {
		t.Run(name, func(t *testing.T) {
			now := fixedNow
			c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusCreated)
				fmt.Fprint(w, body)
			}, &now)
			if _, err := c.Token(context.Background(), 1); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `cd api && mise exec -- go test ./internal/vcs/github/app/ -v`
Expected: FAIL to compile, `undefined: New`.

- [ ] **Step 3: Implement `api/internal/vcs/github/app/app.go`**

```go
// Package app authenticates to GitHub as a GitHub App: it signs App JWTs,
// mints and caches installation access tokens, and lists the App's
// installations and the repositories an installation can see.
package app

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

const (
	apiVersion     = "2022-11-28"
	requestTimeout = 10 * time.Second
	maxBodyBytes   = 1 << 20
	// tokenRefreshMargin is how long before expiry a cached token is replaced.
	tokenRefreshMargin = 5 * time.Minute
	// GitHub rejects an App JWT that expires more than 10 minutes ahead; the
	// backdated iat and the shorter lifetime absorb clock drift.
	jwtBackdate = 60 * time.Second
	jwtLifetime = 9 * time.Minute
)

type cachedToken struct {
	value     string
	expiresAt time.Time
}

// Client calls the GitHub REST API as one GitHub App. It is safe for
// concurrent use; installation tokens are cached in memory per process.
type Client struct {
	baseURL  string
	clientID string
	key      *rsa.PrivateKey
	http     *http.Client
	now      func() time.Time

	mu     sync.Mutex
	locks  map[int64]*sync.Mutex
	tokens map[int64]cachedToken
}

// New returns a Client for the App with clientID (the JWT issuer) and key,
// calling the API at baseURL. A nil httpClient uses http.DefaultClient.
func New(baseURL, clientID string, key *rsa.PrivateKey, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		clientID: clientID,
		key:      key,
		http:     httpClient,
		now:      time.Now,
		locks:    map[int64]*sync.Mutex{},
		tokens:   map[int64]cachedToken{},
	}
}

// appJWT signs a fresh App JWT.
func (c *Client) appJWT() (string, error) {
	now := c.now()
	claims := jwt.RegisteredClaims{
		Issuer:    c.clientID,
		IssuedAt:  jwt.NewNumericDate(now.Add(-jwtBackdate)),
		ExpiresAt: jwt.NewNumericDate(now.Add(jwtLifetime)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(c.key)
	if err != nil {
		return "", fmt.Errorf("signing github app jwt: %w", err)
	}
	return signed, nil
}

func (c *Client) installationLock(id int64) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.locks[id]
	if !ok {
		l = &sync.Mutex{}
		c.locks[id] = l
	}
	return l
}

func (c *Client) forget(id int64) {
	c.mu.Lock()
	delete(c.tokens, id)
	c.mu.Unlock()
}

// Token returns an access token for installationID: the cached one while it
// has more than tokenRefreshMargin left, otherwise a newly minted one.
// Concurrent misses for one installation mint once. Errors match
// vcs.ErrInstallationGone (404), vcs.ErrRateLimited, vcs.ErrInstallationSuspended
// (other 403), vcs.ErrAppAuth (401), or none of them for a transient failure.
func (c *Client) Token(ctx context.Context, installationID int64) (string, error) {
	lock := c.installationLock(installationID)
	lock.Lock()
	defer lock.Unlock()

	c.mu.Lock()
	cached, ok := c.tokens[installationID]
	c.mu.Unlock()
	if ok && cached.expiresAt.Sub(c.now()) > tokenRefreshMargin {
		return cached.value, nil
	}

	appJWT, err := c.appJWT()
	if err != nil {
		return "", err
	}
	endpoint := fmt.Sprintf("%s/app/installations/%d/access_tokens", c.baseURL, installationID)
	resp, err := c.do(ctx, http.MethodPost, endpoint, appJWT)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		c.forget(installationID)
		return "", installationError(resp)
	}

	var body struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := decode(resp, &body); err != nil {
		return "", err
	}
	if body.Token == "" {
		return "", errors.New("github returned an empty installation token")
	}
	c.mu.Lock()
	c.tokens[installationID] = cachedToken{value: body.Token, expiresAt: body.ExpiresAt}
	c.mu.Unlock()
	return body.Token, nil
}

// installationError maps a failed response to a request about one installation.
func installationError(resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return vcs.ErrInstallationGone
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && isRateLimited(resp.Header):
		return vcs.ErrRateLimited
	case resp.StatusCode == http.StatusForbidden:
		return vcs.ErrInstallationSuspended
	case resp.StatusCode == http.StatusUnauthorized:
		return vcs.ErrAppAuth
	default:
		return fmt.Errorf("github returned status %d", resp.StatusCode)
	}
}

// appError maps a failed response to a request made with the App JWT.
func appError(resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && isRateLimited(resp.Header):
		return vcs.ErrRateLimited
	case resp.StatusCode == http.StatusUnauthorized:
		return vcs.ErrAppAuth
	default:
		return fmt.Errorf("github returned status %d", resp.StatusCode)
	}
}

func isRateLimited(h http.Header) bool {
	return h.Get("X-RateLimit-Remaining") == "0" || h.Get("Retry-After") != ""
}

// do sends one request with GitHub's headers and a per-request timeout,
// which ends when the response body is closed.
func (c *Client) do(ctx context.Context, method, endpoint, bearer string) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("building github request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "Weaver")
	req.Header.Set("Authorization", "Bearer "+bearer)

	resp, err := c.http.Do(req)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("calling github: %w", err)
	}
	resp.Body = cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnClose) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

func decode(resp *http.Response, v any) error {
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(v); err != nil {
		return fmt.Errorf("decoding github response: %w", err)
	}
	return nil
}
```

- [ ] **Step 4: Run the tests**

Run: `cd api && mise exec -- go test ./internal/vcs/github/app/ -race -v`
Expected: PASS. (`appError` is unused until Task 5; `go vet` does not flag unused functions.)

- [ ] **Step 5: Commit**

```bash
git add api/internal/vcs/github/app/
git commit -m "Add GitHub App client with cached installation tokens"
```

---

### Task 5: App client: listing installations and repositories

**Files:**
- Create: `api/internal/vcs/github/app/list.go`, `api/internal/vcs/github/app/list_test.go`

- [ ] **Step 1: Write the failing tests** (`api/internal/vcs/github/app/list_test.go`)

```go
package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

func TestListInstallations_PaginatesAndMaps(t *testing.T) {
	now := fixedNow
	var srvURL string
	c, srv := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("per_page") != "100" {
			t.Errorf("per_page = %q", r.URL.Query().Get("per_page"))
		}
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", fmt.Sprintf(`<%s/app/installations?per_page=100&page=2>; rel="next", <%s/app/installations?per_page=100&page=2>; rel="last"`, srvURL, srvURL))
			fmt.Fprint(w, `[{"id":1,"account":{"login":"acme","type":"Organization"},"repository_selection":"all","suspended_at":null}]`)
			return
		}
		fmt.Fprint(w, `[{"id":2,"account":{"login":"octo","type":"User"},"repository_selection":"selected","suspended_at":"2026-11-01T00:00:00Z"}]`)
	}, &now)
	srvURL = srv.URL

	got, complete, err := c.ListInstallations(context.Background())
	if err != nil || !complete {
		t.Fatalf("ListInstallations: complete=%v err=%v", complete, err)
	}
	want := []Installation{
		{ID: 1, AccountLogin: "acme", AccountType: "Organization", RepositorySelection: "all"},
		{ID: 2, AccountLogin: "octo", AccountType: "User", RepositorySelection: "selected", Suspended: true},
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v", got)
	}
}

func TestListInstallations_PageCapIsIncomplete(t *testing.T) {
	now := fixedNow
	var calls atomic.Int32
	var srvURL string
	c, srv := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Link", fmt.Sprintf(`<%s/app/installations?page=%d>; rel="next"`, srvURL, n+1))
		fmt.Fprint(w, `[]`)
	}, &now)
	srvURL = srv.URL

	_, complete, err := c.ListInstallations(context.Background())
	if err != nil || complete || calls.Load() != maxPages {
		t.Fatalf("complete=%v err=%v calls=%d", complete, err, calls.Load())
	}
}

func TestListInstallations_IgnoresForeignNextLink(t *testing.T) {
	now := fixedNow
	var calls atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Link", `<https://evil.example/app/installations?page=2>; rel="next"`)
		fmt.Fprint(w, `[]`)
	}, &now)

	_, complete, err := c.ListInstallations(context.Background())
	if err != nil || !complete || calls.Load() != 1 {
		t.Fatalf("complete=%v err=%v calls=%d", complete, err, calls.Load())
	}
}

func TestListInstallations_Unauthorized(t *testing.T) {
	now := fixedNow
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }, &now)
	if _, _, err := c.ListInstallations(context.Background()); !errors.Is(err, vcs.ErrAppAuth) {
		t.Fatalf("err = %v, want ErrAppAuth", err)
	}
}

func TestListInstallationRepos_UsesInstallationToken(t *testing.T) {
	now := fixedNow
	var gotAuth string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/installations/5/access_tokens":
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"token":"ghs_5","expires_at":%q}`, fixedNow.Add(time.Hour).Format(time.RFC3339))
		case "/installation/repositories":
			gotAuth = r.Header.Get("Authorization")
			fmt.Fprint(w, `{"total_count":1,"repositories":[{"full_name":"acme/api","html_url":"https://github.com/acme/api","description":"The API","private":true,"archived":false}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}, &now)

	repos, truncated, err := c.ListInstallationRepos(context.Background(), 5)
	if err != nil || truncated {
		t.Fatalf("truncated=%v err=%v", truncated, err)
	}
	if gotAuth != "Bearer ghs_5" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	want := Repo{FullName: "acme/api", HTMLURL: "https://github.com/acme/api", Description: "The API", Private: true}
	if len(repos) != 1 || repos[0] != want {
		t.Fatalf("repos = %+v", repos)
	}
}

func TestListInstallationRepos_TokenAndListErrors(t *testing.T) {
	now := fixedNow
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/app/installations/5/access_tokens" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		t.Errorf("listing called after a failed token")
	}, &now)
	if _, _, err := c.ListInstallationRepos(context.Background(), 5); !errors.Is(err, vcs.ErrInstallationGone) {
		t.Fatalf("err = %v, want ErrInstallationGone", err)
	}

	var mints atomic.Int32
	c2, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/app/installations/5/access_tokens" {
			mints.Add(1)
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"token":"ghs_5","expires_at":%q}`, fixedNow.Add(time.Hour).Format(time.RFC3339))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}, &now)
	if _, _, err := c2.ListInstallationRepos(context.Background(), 5); !errors.Is(err, vcs.ErrAppAuth) {
		t.Fatalf("err = %v, want ErrAppAuth", err)
	}
	if _, err := c2.Token(context.Background(), 5); err != nil || mints.Load() != 2 {
		t.Fatalf("a rejected token must be dropped from the cache: mints=%d err=%v", mints.Load(), err)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `cd api && mise exec -- go test ./internal/vcs/github/app/ -run 'TestList' -v`
Expected: FAIL to compile, `undefined: Installation`.

- [ ] **Step 3: Implement `api/internal/vcs/github/app/list.go`**

```go
package app

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	perPage  = 100
	maxPages = 10
)

// Installation is one installation of the App, as GET /app/installations lists it.
type Installation struct {
	ID                  int64
	AccountLogin        string
	AccountType         string // "User" or "Organization" (other values are possible for enterprises)
	RepositorySelection string // "all" or "selected"
	Suspended           bool
}

// Repo is a repository an installation can access.
type Repo struct {
	FullName    string
	HTMLURL     string
	Description string
	Private     bool
	Archived    bool
}

// ListInstallations lists the App's installations, following pagination for
// at most maxPages pages. complete is false when the cap stopped it.
func (c *Client) ListInstallations(ctx context.Context) ([]Installation, bool, error) {
	next := fmt.Sprintf("%s/app/installations?per_page=%d", c.baseURL, perPage)
	var out []Installation
	for page := 0; page < maxPages && next != ""; page++ {
		appJWT, err := c.appJWT()
		if err != nil {
			return nil, false, err
		}
		var body []struct {
			ID      int64 `json:"id"`
			Account struct {
				Login string `json:"login"`
				Type  string `json:"type"`
			} `json:"account"`
			RepositorySelection string     `json:"repository_selection"`
			SuspendedAt         *time.Time `json:"suspended_at"`
		}
		next, err = c.getPage(ctx, next, appJWT, appError, &body)
		if err != nil {
			return nil, false, fmt.Errorf("listing github app installations: %w", err)
		}
		for _, in := range body {
			out = append(out, Installation{
				ID:                  in.ID,
				AccountLogin:        in.Account.Login,
				AccountType:         in.Account.Type,
				RepositorySelection: in.RepositorySelection,
				Suspended:           in.SuspendedAt != nil,
			})
		}
	}
	return out, next == "", nil
}

// ListInstallationRepos lists the repositories installationID can access,
// with an installation token, for at most maxPages pages. truncated is true
// when the cap stopped it. A rejected token is dropped from the cache.
func (c *Client) ListInstallationRepos(ctx context.Context, installationID int64) ([]Repo, bool, error) {
	next := fmt.Sprintf("%s/installation/repositories?per_page=%d", c.baseURL, perPage)
	var out []Repo
	for page := 0; page < maxPages && next != ""; page++ {
		token, err := c.Token(ctx, installationID)
		if err != nil {
			return nil, false, err
		}
		var body struct {
			Repositories []struct {
				FullName    string  `json:"full_name"`
				HTMLURL     string  `json:"html_url"`
				Description *string `json:"description"`
				Private     bool    `json:"private"`
				Archived    bool    `json:"archived"`
			} `json:"repositories"`
		}
		next, err = c.getPage(ctx, next, token, installationError, &body)
		if err != nil {
			c.forget(installationID)
			return nil, false, fmt.Errorf("listing installation repositories: %w", err)
		}
		for _, r := range body.Repositories {
			repo := Repo{FullName: r.FullName, HTMLURL: r.HTMLURL, Private: r.Private, Archived: r.Archived}
			if r.Description != nil {
				repo.Description = *r.Description
			}
			out = append(out, repo)
		}
	}
	return out, next != "", nil
}

// getPage GETs endpoint with bearer, maps a non-200 with mapErr, decodes the
// body into v, and returns the next page's URL ("" on the last page).
func (c *Client) getPage(ctx context.Context, endpoint, bearer string, mapErr func(*http.Response) error, v any) (string, error) {
	resp, err := c.do(ctx, http.MethodGet, endpoint, bearer)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", mapErr(resp)
	}
	if err := decode(resp, v); err != nil {
		return "", err
	}
	return c.nextLink(resp.Header), nil
}

// nextLink returns the rel="next" URL from a Link header, only when it points
// at baseURL, so a forged header cannot send the App's credentials elsewhere.
func (c *Client) nextLink(h http.Header) string {
	for _, part := range strings.Split(h.Get("Link"), ",") {
		segs := strings.Split(part, ";")
		if len(segs) < 2 {
			continue
		}
		target := strings.Trim(strings.TrimSpace(segs[0]), "<>")
		for _, param := range segs[1:] {
			if strings.TrimSpace(param) == `rel="next"` && strings.HasPrefix(target, c.baseURL+"/") {
				return target
			}
		}
	}
	return ""
}
```

- [ ] **Step 4: Run the package with coverage**

Run: `cd api && mise exec -- go test ./internal/vcs/github/app/ -race -cover -v`
Expected: PASS, coverage ≥ 80%.

- [ ] **Step 5: Commit**

```bash
git add api/internal/vcs/github/app/
git commit -m "List GitHub App installations and installation repositories"
```

---

### Task 6: Migration and repositories

**Files:**
- Create: `api/internal/database/migrations/000064_create_github_installations.up.sql` / `.down.sql` (through `make migrate-new`)
- Create: `api/internal/repository/github_installation.go`
- Modify: `api/internal/repository/source_repo.go` (add a method after `ListStale`)

The `repository` package has no unit tests in this codebase; its queries are covered by E2E (Part 3).

- [ ] **Step 1: Create the migration pair**

Run: `make migrate-new name=create_github_installations`
Expected: `Created migrations: 000064_create_github_installations.{up,down}.sql`. If the number is not 000064, use the number it printed everywhere below.

- [ ] **Step 2: Write the up migration**

```sql
-- Installations of this instance's GitHub App, kept in step with
-- GET /app/installations by GitHubAppService.Reconcile.
CREATE TABLE github_installations (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    installation_id      BIGINT NOT NULL UNIQUE,
    account_login        TEXT NOT NULL,
    account_type         TEXT NOT NULL CHECK (account_type IN ('User', 'Organization')),
    repository_selection TEXT NOT NULL CHECK (repository_selection IN ('all', 'selected')),
    status               TEXT NOT NULL CHECK (status IN ('active', 'suspended', 'removed')),
    last_reconciled_at   TIMESTAMPTZ NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_github_installations_login ON github_installations (lower(account_login));

-- Namespaces a system admin has granted an installation to.
CREATE TABLE namespace_github_installations (
    namespace_id    UUID NOT NULL REFERENCES namespaces(id) ON DELETE CASCADE,
    installation_id UUID NOT NULL REFERENCES github_installations(id) ON DELETE CASCADE,
    granted_by      UUID NOT NULL REFERENCES users(id),
    granted_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (namespace_id, installation_id)
);

CREATE INDEX idx_namespace_github_installations_installation
    ON namespace_github_installations (installation_id);
```

- [ ] **Step 3: Write the down migration**

```sql
DROP TABLE IF EXISTS namespace_github_installations;
DROP TABLE IF EXISTS github_installations;
```

- [ ] **Step 4: Create `api/internal/repository/github_installation.go`**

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

// githubInstallationColumns lists github_installations columns, aliased gi,
// in the order scanGitHubInstallation reads them.
const githubInstallationColumns = `gi.id, gi.installation_id, gi.account_login, gi.account_type,
	gi.repository_selection, gi.status, gi.last_reconciled_at, gi.created_at, gi.updated_at`

func scanGitHubInstallation(s sourceRepoScanner, gi *model.GitHubInstallation) error {
	if err := s.Scan(&gi.ID, &gi.InstallationID, &gi.AccountLogin, &gi.AccountType,
		&gi.RepositorySelection, &gi.Status, &gi.LastReconciledAt, &gi.CreatedAt, &gi.UpdatedAt); err != nil {
		return err
	}
	gi.LastReconciledAt = gi.LastReconciledAt.UTC()
	gi.CreatedAt = gi.CreatedAt.UTC()
	gi.UpdatedAt = gi.UpdatedAt.UTC()
	return nil
}

func scanGitHubInstallationRows(rows *sql.Rows) ([]model.GitHubInstallation, error) {
	defer rows.Close()
	out := []model.GitHubInstallation{}
	for rows.Next() {
		var gi model.GitHubInstallation
		if err := scanGitHubInstallation(rows, &gi); err != nil {
			return nil, fmt.Errorf("scanning github installation row: %w", err)
		}
		out = append(out, gi)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating github installation rows: %w", err)
	}
	return out, nil
}

// GitHubInstallationRepository persists GitHub App installations and their
// namespace grants.
type GitHubInstallationRepository struct {
	db *sql.DB
}

// NewGitHubInstallationRepository creates a GitHubInstallationRepository.
func NewGitHubInstallationRepository(db *sql.DB) *GitHubInstallationRepository {
	return &GitHubInstallationRepository{db: db}
}

// Upsert inserts inst, or updates the row with its installation_id. inst.ID,
// CreatedAt and UpdatedAt are set from the stored row, so an existing row
// keeps its ID and grants.
func (r *GitHubInstallationRepository) Upsert(ctx context.Context, inst *model.GitHubInstallation) error {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO github_installations
		   (id, installation_id, account_login, account_type, repository_selection, status, last_reconciled_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 ON CONFLICT (installation_id) DO UPDATE SET
		   account_login = EXCLUDED.account_login,
		   account_type = EXCLUDED.account_type,
		   repository_selection = EXCLUDED.repository_selection,
		   status = EXCLUDED.status,
		   last_reconciled_at = EXCLUDED.last_reconciled_at,
		   updated_at = now()
		 RETURNING id, created_at, updated_at`,
		inst.ID, inst.InstallationID, inst.AccountLogin, inst.AccountType,
		inst.RepositorySelection, inst.Status, inst.LastReconciledAt.UTC(),
	).Scan(&inst.ID, &inst.CreatedAt, &inst.UpdatedAt)
	if err != nil {
		return fmt.Errorf("upserting github installation: %w", err)
	}
	return nil
}

// MarkRemovedExcept sets status 'removed' on every installation whose GitHub
// ID is not in keep.
func (r *GitHubInstallationRepository) MarkRemovedExcept(ctx context.Context, keep []int64, at time.Time) error {
	if keep == nil {
		keep = []int64{}
	}
	_, err := r.db.ExecContext(ctx,
		`UPDATE github_installations
		 SET status = $1, last_reconciled_at = $2, updated_at = now()
		 WHERE status <> $1 AND NOT (installation_id = ANY($3))`,
		model.GitHubInstallationRemoved, at.UTC(), pq.Array(keep))
	if err != nil {
		return fmt.Errorf("marking github installations removed: %w", err)
	}
	return nil
}

// GetByID returns one installation by Weaver's ID.
func (r *GitHubInstallationRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.GitHubInstallation, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+githubInstallationColumns+` FROM github_installations gi WHERE gi.id = $1`, id)
	var gi model.GitHubInstallation
	if err := scanGitHubInstallation(row, &gi); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting github installation: %w", err)
	}
	return &gi, nil
}

// List returns every installation by account login.
func (r *GitHubInstallationRepository) List(ctx context.Context) ([]model.GitHubInstallation, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+githubInstallationColumns+` FROM github_installations gi ORDER BY lower(gi.account_login)`)
	if err != nil {
		return nil, fmt.Errorf("listing github installations: %w", err)
	}
	return scanGitHubInstallationRows(rows)
}

// SetStatus sets one installation's status.
func (r *GitHubInstallationRepository) SetStatus(ctx context.Context, id uuid.UUID, status string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE github_installations SET status = $2, updated_at = now() WHERE id = $1`, id, status)
	if err != nil {
		return fmt.Errorf("setting github installation status: %w", err)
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

// Grant grants an installation to a namespace. It reports false when the
// grant already existed.
func (r *GitHubInstallationRepository) Grant(ctx context.Context, namespaceID, installationID, grantedBy uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO namespace_github_installations (namespace_id, installation_id, granted_by)
		 VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, namespaceID, installationID, grantedBy)
	if err != nil {
		return false, fmt.Errorf("granting github installation: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	return n == 1, nil
}

// Revoke removes a grant. It reports false when there was none.
func (r *GitHubInstallationRepository) Revoke(ctx context.Context, namespaceID, installationID uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM namespace_github_installations WHERE namespace_id = $1 AND installation_id = $2`,
		namespaceID, installationID)
	if err != nil {
		return false, fmt.Errorf("revoking github installation: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	return n == 1, nil
}

// ListGrants returns every grant with its namespace's slug and name.
func (r *GitHubInstallationRepository) ListGrants(ctx context.Context) ([]model.GitHubInstallationGrant, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT g.installation_id, g.namespace_id, n.slug, n.display_name
		 FROM namespace_github_installations g
		 JOIN namespaces n ON n.id = g.namespace_id
		 ORDER BY lower(n.display_name)`)
	if err != nil {
		return nil, fmt.Errorf("listing github installation grants: %w", err)
	}
	defer rows.Close()
	out := []model.GitHubInstallationGrant{}
	for rows.Next() {
		var g model.GitHubInstallationGrant
		if err := rows.Scan(&g.InstallationID, &g.NamespaceID, &g.Slug, &g.DisplayName); err != nil {
			return nil, fmt.Errorf("scanning github installation grant: %w", err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating github installation grants: %w", err)
	}
	return out, nil
}

// ListActiveForNamespace returns the active installations granted to a namespace.
func (r *GitHubInstallationRepository) ListActiveForNamespace(ctx context.Context, namespaceID uuid.UUID) ([]model.GitHubInstallation, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+githubInstallationColumns+`
		 FROM github_installations gi
		 JOIN namespace_github_installations g ON g.installation_id = gi.id
		 WHERE g.namespace_id = $1 AND gi.status = $2
		 ORDER BY lower(gi.account_login)`, namespaceID, model.GitHubInstallationActive)
	if err != nil {
		return nil, fmt.Errorf("listing namespace github installations: %w", err)
	}
	return scanGitHubInstallationRows(rows)
}

// FindActiveGrantedInstallation returns the active installation granted to a
// namespace whose account login is owner (case-insensitive).
func (r *GitHubInstallationRepository) FindActiveGrantedInstallation(ctx context.Context, namespaceID uuid.UUID, owner string) (*model.GitHubInstallation, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+githubInstallationColumns+`
		 FROM github_installations gi
		 JOIN namespace_github_installations g ON g.installation_id = gi.id
		 WHERE g.namespace_id = $1 AND gi.status = $2 AND lower(gi.account_login) = lower($3)
		 LIMIT 1`, namespaceID, model.GitHubInstallationActive, owner)
	var gi model.GitHubInstallation
	if err := scanGitHubInstallation(row, &gi); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("finding github installation: %w", err)
	}
	return &gi, nil
}
```

- [ ] **Step 5: Add `ListGitHubWithoutTokenByOwner` to `api/internal/repository/source_repo.go`** (after `ListStale`)

```go
// ListGitHubWithoutTokenByOwner returns a namespace's non-deleted GitHub
// repositories with no token whose URL owner is owner (case-insensitive).
// Normalized GitHub URLs are "https://github.com/owner/repo", so the owner
// is the fourth "/"-separated part.
func (r *SourceRepoRepository) ListGitHubWithoutTokenByOwner(ctx context.Context, namespaceID uuid.UUID, owner string) ([]model.SourceRepo, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 WHERE sr.namespace_id = $1 AND sr.provider = $2 AND sr.token_enc IS NULL AND sr.deleted_at IS NULL
		   AND lower(split_part(sr.url, '/', 4)) = lower($3)
		 ORDER BY lower(sr.name)`,
		namespaceID, model.SourceRepoProviderGitHub, owner)
	if err != nil {
		return nil, fmt.Errorf("listing source repositories by owner: %w", err)
	}
	return scanSourceRepoRows(rows)
}
```

- [ ] **Step 6: Build and vet**

Run: `cd api && mise exec -- go build ./... && mise exec -- go vet ./internal/repository/`
Expected: no output.

- [ ] **Step 7: Apply the migration to a dev database (if the worktree has its own stack)**

Only when `.env` has this worktree's own `COMPOSE_PROJECT_NAME` and `POSTGRES_PORT` (`docs/claude/worktree-dev-stack.md`); otherwise skip, and Part 3's E2E run applies it.
Run: `make migrate`
Expected: migration 64 applied with no error.

- [ ] **Step 8: Commit**

```bash
git add api/internal/database/migrations/000064_create_github_installations.up.sql \
        api/internal/database/migrations/000064_create_github_installations.down.sql \
        api/internal/repository/github_installation.go api/internal/repository/source_repo.go
git commit -m "Persist GitHub App installations and namespace grants"
```

---

### Task 7: Service: shared namespace access, reconcile and grants

**Files:**
- Create: `api/internal/service/namespace_access.go`
- Modify: `api/internal/service/source_repo.go` (`namespaceFor`, lines ~396-421)
- Create: `api/internal/service/github_app.go`, `api/internal/service/github_app_test.go`

- [ ] **Step 1: Move the namespace check into `api/internal/service/namespace_access.go`**

```go
package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/aidan-bailey/weaver/internal/model"
)

// resolveNamespace resolves slug and checks the caller is a namespace member
// holding one of roles (any role when none are given). System admins pass.
func resolveNamespace(ctx context.Context, namespaces SourceRepoNamespaceLookup, members SourceRepoNamespaceMembers,
	info *model.AuthInfo, slug string, roles ...string) (*model.Namespace, error) {
	ns, err := namespaces.GetBySlug(ctx, slug)
	if err != nil {
		return nil, fmt.Errorf("resolving namespace: %w", err)
	}
	if info.GlobalRole == model.RoleAdmin {
		return ns, nil
	}
	member, err := members.GetByNamespaceAndUser(ctx, ns.ID, info.UserID)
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
```

Replace the body of `SourceRepoService.namespaceFor` in `api/internal/service/source_repo.go` with a call to it, keeping the doc comment:

```go
func (s *SourceRepoService) namespaceFor(ctx context.Context, info *model.AuthInfo, slug string, roles ...string) (*model.Namespace, error) {
	return resolveNamespace(ctx, s.namespaces, s.nsMembers, info, slug, roles...)
}
```

Run: `cd api && mise exec -- go test ./internal/service/ -run 'NamespaceRepo|ProjectRepo' -race`
Expected: PASS (no behavior change).

- [ ] **Step 2: Write the failing tests** (`api/internal/service/github_app_test.go`)

```go
package service

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	ghapp "github.com/aidan-bailey/weaver/internal/vcs/github/app"
)

// --- fakes ---

type gaFakeInstallations struct {
	byID   map[uuid.UUID]*model.GitHubInstallation
	grants map[[2]uuid.UUID]bool // {namespaceID, installationID}
	slugs  map[uuid.UUID][2]string
}

func newGAFakeInstallations() *gaFakeInstallations {
	return &gaFakeInstallations{byID: map[uuid.UUID]*model.GitHubInstallation{}, grants: map[[2]uuid.UUID]bool{}, slugs: map[uuid.UUID][2]string{}}
}

func (f *gaFakeInstallations) Upsert(_ context.Context, inst *model.GitHubInstallation) error {
	for id, e := range f.byID {
		if e.InstallationID == inst.InstallationID {
			inst.ID = id
		}
	}
	cp := *inst
	f.byID[inst.ID] = &cp
	return nil
}

func (f *gaFakeInstallations) MarkRemovedExcept(_ context.Context, keep []int64, at time.Time) error {
	kept := map[int64]bool{}
	for _, k := range keep {
		kept[k] = true
	}
	for _, e := range f.byID {
		if !kept[e.InstallationID] && e.Status != model.GitHubInstallationRemoved {
			e.Status, e.LastReconciledAt = model.GitHubInstallationRemoved, at
		}
	}
	return nil
}

func (f *gaFakeInstallations) GetByID(_ context.Context, id uuid.UUID) (*model.GitHubInstallation, error) {
	e, ok := f.byID[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	cp := *e
	return &cp, nil
}

func (f *gaFakeInstallations) List(_ context.Context) ([]model.GitHubInstallation, error) {
	out := []model.GitHubInstallation{}
	for _, e := range f.byID {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountLogin < out[j].AccountLogin })
	return out, nil
}

func (f *gaFakeInstallations) Grant(_ context.Context, nsID, instID, _ uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{nsID, instID}
	if f.grants[key] {
		return false, nil
	}
	f.grants[key] = true
	return true, nil
}

func (f *gaFakeInstallations) Revoke(_ context.Context, nsID, instID uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{nsID, instID}
	if !f.grants[key] {
		return false, nil
	}
	delete(f.grants, key)
	return true, nil
}

func (f *gaFakeInstallations) ListGrants(_ context.Context) ([]model.GitHubInstallationGrant, error) {
	out := []model.GitHubInstallationGrant{}
	for key := range f.grants {
		s := f.slugs[key[0]]
		out = append(out, model.GitHubInstallationGrant{NamespaceID: key[0], InstallationID: key[1], Slug: s[0], DisplayName: s[1]})
	}
	return out, nil
}

func (f *gaFakeInstallations) ListActiveForNamespace(_ context.Context, nsID uuid.UUID) ([]model.GitHubInstallation, error) {
	out := []model.GitHubInstallation{}
	for key := range f.grants {
		if e := f.byID[key[1]]; key[0] == nsID && e != nil && e.Status == model.GitHubInstallationActive {
			out = append(out, *e)
		}
	}
	return out, nil
}

// ListGitHubWithoutTokenByOwner makes srFakeCatalog satisfy GitHubAppSourceRepos.
func (f *srFakeCatalog) ListGitHubWithoutTokenByOwner(_ context.Context, nsID uuid.UUID, owner string) ([]model.SourceRepo, error) {
	var out []model.SourceRepo
	for id, r := range f.repos {
		o, ok := vcs.GitHubOwner(r.URL)
		if !f.deleted[id] && r.NamespaceID == nsID && r.Provider == model.SourceRepoProviderGitHub &&
			!r.HasToken() && ok && strings.EqualFold(o, owner) {
			out = append(out, *r)
		}
	}
	return out, nil
}

type gaFakeClient struct {
	installations []ghapp.Installation
	complete      bool
	listErr       error
	repos         []ghapp.Repo
	truncated     bool
	reposErr      error
	gotRepoInst   int64
}

func (c *gaFakeClient) ListInstallations(context.Context) ([]ghapp.Installation, bool, error) {
	return c.installations, c.complete, c.listErr
}

func (c *gaFakeClient) ListInstallationRepos(_ context.Context, id int64) ([]ghapp.Repo, bool, error) {
	c.gotRepoInst = id
	return c.repos, c.truncated, c.reposErr
}

// --- env ---

type gaTestEnv struct {
	svc           *GitHubAppService
	installations *gaFakeInstallations
	catalog       *srFakeCatalog
	client        *gaFakeClient
	publisher     *srFakePublisher
	nsMembers     *mockNamespaceMemberRepo
	ns            *model.Namespace
}

var gaNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// newGATestEnv builds the service; configured=false leaves Client unset.
func newGATestEnv(t *testing.T, configured bool) *gaTestEnv {
	t.Helper()
	e := &gaTestEnv{installations: newGAFakeInstallations(), catalog: newSRFakeCatalog(),
		client: &gaFakeClient{complete: true}, publisher: &srFakePublisher{}, nsMembers: newMockNamespaceMemberRepo()}
	nsRepo := newMockNamespaceRepo()
	e.ns = &model.Namespace{ID: uuid.New(), Slug: "acme", DisplayName: "Acme"}
	nsRepo.Create(context.Background(), e.ns)
	e.installations.slugs[e.ns.ID] = [2]string{"acme", "Acme"}

	deps := GitHubAppDeps{Installations: e.installations, Repos: e.catalog, Namespaces: nsRepo,
		NSMembers: e.nsMembers, Slug: "weaver-test"}
	if configured {
		deps.Client = e.client
	}
	e.svc = NewGitHubAppService(deps)
	e.svc.now = func() time.Time { return gaNow }
	e.svc.SetPublisher(e.publisher)
	return e
}

func (e *gaTestEnv) seedInstallation(login, status string) *model.GitHubInstallation {
	inst := &model.GitHubInstallation{ID: uuid.New(), InstallationID: int64(len(e.installations.byID) + 100),
		AccountLogin: login, AccountType: "Organization", RepositorySelection: "all", Status: status}
	e.installations.byID[inst.ID] = inst
	return inst
}

func (e *gaTestEnv) seedRepo(url string, token bool) *model.SourceRepo {
	r := &model.SourceRepo{ID: uuid.New(), NamespaceID: e.ns.ID, Name: url, URL: url,
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
	if token {
		enc := "enc(t)"
		r.TokenEnc = &enc
	}
	e.catalog.Create(context.Background(), r)
	return r
}

func (e *gaTestEnv) nsUser(role string) *model.AuthInfo {
	info := userAuthInfo()
	e.nsMembers.Add(context.Background(), &model.NamespaceMember{NamespaceID: e.ns.ID, UserID: info.UserID, Role: role})
	return info
}

// --- Reconcile ---

func TestReconcile_UpsertsAndMarksRemovedOnCompleteListing(t *testing.T) {
	e := newGATestEnv(t, true)
	gone := e.seedInstallation("old-org", model.GitHubInstallationActive)
	kept := e.seedInstallation("acme", model.GitHubInstallationActive)
	e.client.installations = []ghapp.Installation{
		{ID: kept.InstallationID, AccountLogin: "Acme", AccountType: "Organization", RepositorySelection: "selected"},
		{ID: 900, AccountLogin: "octo", AccountType: "User", RepositorySelection: "all", Suspended: true},
		{ID: 901, AccountLogin: "big-co", AccountType: "Enterprise", RepositorySelection: "all"},
	}

	if err := e.svc.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if got := e.installations.byID[kept.ID]; got.AccountLogin != "Acme" || got.RepositorySelection != "selected" ||
		got.Status != model.GitHubInstallationActive || !got.LastReconciledAt.Equal(gaNow) {
		t.Fatalf("kept = %+v", got)
	}
	if e.installations.byID[gone.ID].Status != model.GitHubInstallationRemoved {
		t.Fatalf("missing installation not marked removed")
	}
	var octo, enterprise bool
	for _, in := range e.installations.byID {
		octo = octo || (in.InstallationID == 900 && in.Status == model.GitHubInstallationSuspended)
		enterprise = enterprise || in.InstallationID == 901
	}
	if !octo || enterprise {
		t.Fatalf("octo suspended=%v, enterprise stored=%v", octo, enterprise)
	}
}

func TestReconcile_IncompleteListingRemovesNothing(t *testing.T) {
	e := newGATestEnv(t, true)
	inst := e.seedInstallation("acme", model.GitHubInstallationActive)
	e.client.complete = false
	if err := e.svc.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.installations.byID[inst.ID].Status != model.GitHubInstallationActive {
		t.Fatal("an incomplete listing must not mark installations removed")
	}
}

func TestReconcile_ErrorsAndNotConfigured(t *testing.T) {
	if err := newGATestEnv(t, false).svc.Reconcile(context.Background()); srErrKey(err) != "github_app_not_configured" {
		t.Fatalf("err = %v", err)
	}
	e := newGATestEnv(t, true)
	e.client.listErr = vcs.ErrAppAuth
	if err := e.svc.Reconcile(context.Background()); !errors.Is(err, vcs.ErrAppAuth) {
		t.Fatalf("err = %v", err)
	}
}

// --- Admin view and grants ---

func TestAdminView(t *testing.T) {
	e := newGATestEnv(t, true)
	inst := e.seedInstallation("acme", model.GitHubInstallationActive)
	e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] = true

	if _, err := e.svc.AdminView(context.Background(), userAuthInfo()); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin err = %v", err)
	}
	v, err := e.svc.AdminView(context.Background(), adminAuthInfo())
	if err != nil {
		t.Fatal(err)
	}
	if !v.Configured || v.InstallURL != "https://github.com/apps/weaver-test/installations/new" ||
		len(v.Installations) != 1 || len(v.Installations[0].Namespaces) != 1 || v.Installations[0].Namespaces[0].Slug != "acme" {
		t.Fatalf("view = %+v", v)
	}

	nv, err := newGATestEnv(t, false).svc.AdminView(context.Background(), adminAuthInfo())
	if err != nil || nv.Configured || nv.InstallURL != "" || nv.Installations == nil {
		t.Fatalf("unconfigured view = %+v, %v", nv, err)
	}
}

func TestAdminReconcile(t *testing.T) {
	e := newGATestEnv(t, true)
	e.client.installations = []ghapp.Installation{{ID: 5, AccountLogin: "acme", AccountType: "Organization", RepositorySelection: "all"}}
	if _, err := e.svc.AdminReconcile(context.Background(), userAuthInfo()); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin err = %v", err)
	}
	v, err := e.svc.AdminReconcile(context.Background(), adminAuthInfo())
	if err != nil || len(v.Installations) != 1 {
		t.Fatalf("view = %+v, %v", v, err)
	}
}

func TestGrant_PublishesForMatchingTokenlessRepos(t *testing.T) {
	e := newGATestEnv(t, true)
	inst := e.seedInstallation("acme", model.GitHubInstallationActive)
	match := e.seedRepo("https://github.com/ACME/api", false)
	e.seedRepo("https://github.com/acme/web", true)  // has a token
	e.seedRepo("https://github.com/other/api", false) // other owner

	if err := e.svc.Grant(context.Background(), userAuthInfo(), inst.ID, "acme"); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin err = %v", err)
	}
	if err := e.svc.Grant(context.Background(), adminAuthInfo(), inst.ID, "acme"); err != nil {
		t.Fatalf("Grant: %v", err)
	}
	if len(e.publisher.payloads) != 1 || e.publisher.payloads[0].(model.RepositorySyncEvent).RepositoryID != match.ID ||
		e.publisher.subjects[0] != model.EventRepositorySync {
		t.Fatalf("published %v %v", e.publisher.subjects, e.publisher.payloads)
	}

	// Granting again changes nothing and publishes nothing.
	if err := e.svc.Grant(context.Background(), adminAuthInfo(), inst.ID, "acme"); err != nil {
		t.Fatal(err)
	}
	if len(e.publisher.payloads) != 1 {
		t.Fatalf("an existing grant published again: %v", e.publisher.payloads)
	}
}

func TestGrant_Errors(t *testing.T) {
	e := newGATestEnv(t, true)
	active := e.seedInstallation("acme", model.GitHubInstallationActive)
	suspended := e.seedInstallation("octo", model.GitHubInstallationSuspended)

	if err := e.svc.Grant(context.Background(), adminAuthInfo(), uuid.New(), "acme"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown installation err = %v", err)
	}
	if err := e.svc.Grant(context.Background(), adminAuthInfo(), active.ID, "nope"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown namespace err = %v", err)
	}
	if err := e.svc.Grant(context.Background(), adminAuthInfo(), suspended.ID, "acme"); srErrKey(err) != "github_app_installation_inactive" {
		t.Fatalf("inactive err = %v", err)
	}
}

func TestRevoke(t *testing.T) {
	e := newGATestEnv(t, true)
	inst := e.seedInstallation("acme", model.GitHubInstallationActive)
	e.seedRepo("https://github.com/acme/api", false)

	if err := e.svc.Revoke(context.Background(), userAuthInfo(), inst.ID, "acme"); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin err = %v", err)
	}
	// No grant yet: idempotent, nothing published.
	if err := e.svc.Revoke(context.Background(), adminAuthInfo(), inst.ID, "acme"); err != nil || len(e.publisher.payloads) != 0 {
		t.Fatalf("revoke without grant: %v, %v", err, e.publisher.payloads)
	}
	e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] = true
	if err := e.svc.Revoke(context.Background(), adminAuthInfo(), inst.ID, "acme"); err != nil || len(e.publisher.payloads) != 1 {
		t.Fatalf("revoke: %v, %v", err, e.publisher.payloads)
	}
	if e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] {
		t.Fatal("grant still present")
	}
}
```

- [ ] **Step 3: Run them and see them fail**

Run: `cd api && mise exec -- go test ./internal/service/ -run 'Reconcile|AdminView|AdminReconcile|Grant|Revoke' -v`
Expected: FAIL to compile, `undefined: GitHubAppService`.

- [ ] **Step 4: Implement `api/internal/service/github_app.go`** (Task 8 appends the picker and auth methods)

```go
package service

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	ghapp "github.com/aidan-bailey/weaver/internal/vcs/github/app"
)

// GitHubInstallationRepository defines persistence for GitHub App
// installations and their namespace grants.
type GitHubInstallationRepository interface {
	Upsert(ctx context.Context, inst *model.GitHubInstallation) error
	MarkRemovedExcept(ctx context.Context, keep []int64, at time.Time) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.GitHubInstallation, error)
	List(ctx context.Context) ([]model.GitHubInstallation, error)
	Grant(ctx context.Context, namespaceID, installationID, grantedBy uuid.UUID) (bool, error)
	Revoke(ctx context.Context, namespaceID, installationID uuid.UUID) (bool, error)
	ListGrants(ctx context.Context) ([]model.GitHubInstallationGrant, error)
	ListActiveForNamespace(ctx context.Context, namespaceID uuid.UUID) ([]model.GitHubInstallation, error)
}

// GitHubAppSourceRepos is the source repository persistence GitHubAppService reads.
type GitHubAppSourceRepos interface {
	ListByNamespace(ctx context.Context, namespaceID uuid.UUID, includeArchived bool) ([]model.SourceRepo, error)
	ListGitHubWithoutTokenByOwner(ctx context.Context, namespaceID uuid.UUID, owner string) ([]model.SourceRepo, error)
}

// GitHubAppClient calls GitHub as the App (*app.Client in vcs/github/app).
type GitHubAppClient interface {
	ListInstallations(ctx context.Context) ([]ghapp.Installation, bool, error)
	ListInstallationRepos(ctx context.Context, installationID int64) ([]ghapp.Repo, bool, error)
}

// GitHubAppDeps groups GitHubAppService's dependencies. Leave Client unset
// when the App is not configured: a nil *app.Client stored in the interface
// would not compare equal to nil.
type GitHubAppDeps struct {
	Installations GitHubInstallationRepository
	Repos         GitHubAppSourceRepos
	Namespaces    SourceRepoNamespaceLookup
	NSMembers     SourceRepoNamespaceMembers
	Client        GitHubAppClient
	Slug          string
}

// GitHubAppService reconciles the App's installations, manages which
// namespaces may use them, and lists an installation's repositories for the
// catalog picker. System admins manage installations; namespace owners/admins
// only see the installations granted to their namespace.
type GitHubAppService struct {
	installations GitHubInstallationRepository
	repos         GitHubAppSourceRepos
	namespaces    SourceRepoNamespaceLookup
	nsMembers     SourceRepoNamespaceMembers
	client        GitHubAppClient
	slug          string
	publisher     EventPublisher
	now           func() time.Time
}

// NewGitHubAppService creates a GitHubAppService.
func NewGitHubAppService(d GitHubAppDeps) *GitHubAppService {
	return &GitHubAppService{
		installations: d.Installations,
		repos:         d.Repos,
		namespaces:    d.Namespaces,
		nsMembers:     d.NSMembers,
		client:        d.Client,
		slug:          d.Slug,
		now:           time.Now,
	}
}

// SetPublisher configures the publisher for repository.sync events.
func (s *GitHubAppService) SetPublisher(p EventPublisher) {
	s.publisher = p
}

// Configured reports whether the instance has a GitHub App.
func (s *GitHubAppService) Configured() bool {
	return s.client != nil
}

func errGitHubAppNotConfigured() error {
	return model.NewKeyedError(model.ErrValidation, "github_app_not_configured",
		"the GitHub App is not configured on this instance", nil)
}

func errGitHubAppInstallationInactive() error {
	return model.NewKeyedError(model.ErrValidation, "github_app_installation_inactive",
		"only an active GitHub App installation can be granted", nil)
}

func requireSystemAdmin(info *model.AuthInfo) error {
	if info == nil || info.GlobalRole != model.RoleAdmin {
		return model.ErrForbidden
	}
	return nil
}

// Reconcile brings github_installations in line with GitHub's list of the
// App's installations. Installations GitHub no longer returns are marked
// removed, but only after a complete listing. Installations on accounts other
// than users and organizations (enterprises) are skipped.
func (s *GitHubAppService) Reconcile(ctx context.Context) error {
	if !s.Configured() {
		return errGitHubAppNotConfigured()
	}
	list, complete, err := s.client.ListInstallations(ctx)
	if err != nil {
		return fmt.Errorf("listing github app installations: %w", err)
	}
	now := s.now().UTC()
	keep := make([]int64, 0, len(list))
	for _, in := range list {
		if in.AccountType != "User" && in.AccountType != "Organization" {
			log.Ctx(ctx).Warn().Int64("installation_id", in.ID).Str("account_type", in.AccountType).
				Msg("skipping github app installation on an unsupported account type")
			continue
		}
		inst := &model.GitHubInstallation{
			ID:                  uuid.New(),
			InstallationID:      in.ID,
			AccountLogin:        in.AccountLogin,
			AccountType:         in.AccountType,
			RepositorySelection: "selected",
			Status:              model.GitHubInstallationActive,
			LastReconciledAt:    now,
		}
		if in.RepositorySelection == "all" {
			inst.RepositorySelection = "all"
		}
		if in.Suspended {
			inst.Status = model.GitHubInstallationSuspended
		}
		if err := s.installations.Upsert(ctx, inst); err != nil {
			return fmt.Errorf("storing github app installation: %w", err)
		}
		keep = append(keep, in.ID)
	}
	if complete {
		if err := s.installations.MarkRemovedExcept(ctx, keep, now); err != nil {
			return fmt.Errorf("marking removed github app installations: %w", err)
		}
	}
	return nil
}

// AdminView returns the App's configuration and every installation with its
// grants. Requires a system admin.
func (s *GitHubAppService) AdminView(ctx context.Context, info *model.AuthInfo) (*model.GitHubAppView, error) {
	if err := requireSystemAdmin(info); err != nil {
		return nil, err
	}
	return s.view(ctx)
}

// AdminReconcile reconciles installations and returns the updated view.
// Requires a system admin.
func (s *GitHubAppService) AdminReconcile(ctx context.Context, info *model.AuthInfo) (*model.GitHubAppView, error) {
	if err := requireSystemAdmin(info); err != nil {
		return nil, err
	}
	if err := s.Reconcile(ctx); err != nil {
		return nil, err
	}
	return s.view(ctx)
}

func (s *GitHubAppService) view(ctx context.Context) (*model.GitHubAppView, error) {
	v := &model.GitHubAppView{Configured: s.Configured(), Installations: []model.GitHubInstallationView{}}
	if v.Configured {
		v.InstallURL = "https://github.com/apps/" + url.PathEscape(s.slug) + "/installations/new"
	}
	insts, err := s.installations.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing github app installations: %w", err)
	}
	grants, err := s.installations.ListGrants(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing github app grants: %w", err)
	}
	byInstallation := map[uuid.UUID][]model.GitHubInstallationGrant{}
	for _, g := range grants {
		byInstallation[g.InstallationID] = append(byInstallation[g.InstallationID], g)
	}
	for _, in := range insts {
		namespaces := byInstallation[in.ID]
		if namespaces == nil {
			namespaces = []model.GitHubInstallationGrant{}
		}
		v.Installations = append(v.Installations, model.GitHubInstallationView{GitHubInstallation: in, Namespaces: namespaces})
	}
	return v, nil
}

// Grant lets a namespace use an active installation, and queues a sync of
// the namespace's token-less repositories with the installation's owner.
// Idempotent. Requires a system admin.
func (s *GitHubAppService) Grant(ctx context.Context, info *model.AuthInfo, installationID uuid.UUID, slug string) error {
	if err := requireSystemAdmin(info); err != nil {
		return err
	}
	inst, ns, err := s.installationAndNamespace(ctx, installationID, slug)
	if err != nil {
		return err
	}
	if inst.Status != model.GitHubInstallationActive {
		return errGitHubAppInstallationInactive()
	}
	created, err := s.installations.Grant(ctx, ns.ID, inst.ID, info.UserID)
	if err != nil {
		return fmt.Errorf("granting github app installation: %w", err)
	}
	if created {
		log.Ctx(ctx).Info().Str("installation", inst.AccountLogin).Str("namespace", ns.Slug).Msg("github app installation granted")
		s.publishOwnerSyncs(ctx, ns.ID, inst.AccountLogin)
	}
	return nil
}

// Revoke stops a namespace using an installation, and queues a sync of the
// repositories it covered. Idempotent. Requires a system admin.
func (s *GitHubAppService) Revoke(ctx context.Context, info *model.AuthInfo, installationID uuid.UUID, slug string) error {
	if err := requireSystemAdmin(info); err != nil {
		return err
	}
	inst, ns, err := s.installationAndNamespace(ctx, installationID, slug)
	if err != nil {
		return err
	}
	removed, err := s.installations.Revoke(ctx, ns.ID, inst.ID)
	if err != nil {
		return fmt.Errorf("revoking github app installation: %w", err)
	}
	if removed {
		log.Ctx(ctx).Info().Str("installation", inst.AccountLogin).Str("namespace", ns.Slug).Msg("github app installation revoked")
		s.publishOwnerSyncs(ctx, ns.ID, inst.AccountLogin)
	}
	return nil
}

func (s *GitHubAppService) installationAndNamespace(ctx context.Context, installationID uuid.UUID, slug string) (*model.GitHubInstallation, *model.Namespace, error) {
	inst, err := s.installations.GetByID(ctx, installationID)
	if err != nil {
		return nil, nil, fmt.Errorf("loading github app installation: %w", err)
	}
	ns, err := s.namespaces.GetBySlug(ctx, slug)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving namespace: %w", err)
	}
	return inst, ns, nil
}

// publishOwnerSyncs queues repository.sync for the namespace's token-less
// GitHub repositories owned by owner, whose auth just changed.
func (s *GitHubAppService) publishOwnerSyncs(ctx context.Context, namespaceID uuid.UUID, owner string) {
	if s.publisher == nil {
		return
	}
	repos, err := s.repos.ListGitHubWithoutTokenByOwner(ctx, namespaceID, owner)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("listing repositories to re-sync after a github app grant change")
		return
	}
	for _, r := range repos {
		if err := s.publisher.Publish(model.EventRepositorySync, model.RepositorySyncEvent{RepositoryID: r.ID}); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("repository_id", r.ID.String()).Msg("failed to publish repository sync")
		}
	}
}
```

- [ ] **Step 5: Run the tests**

Run: `cd api && mise exec -- go test ./internal/service/ -run 'Reconcile|AdminView|AdminReconcile|Grant|Revoke' -race -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add api/internal/service/namespace_access.go api/internal/service/source_repo.go \
        api/internal/service/github_app.go api/internal/service/github_app_test.go
git commit -m "Add GitHubAppService reconcile and namespace grants"
```

---

### Task 8: Service: picker, auth sources and repository annotation

**Files:**
- Modify: `api/internal/service/github_app.go` (append), `api/internal/service/source_repo.go`
- Modify: `api/internal/service/github_app_test.go` (append)

- [ ] **Step 1: Write the failing tests** (append to `api/internal/service/github_app_test.go`)

```go
// --- Auth sources and picker ---

func TestAuthSources(t *testing.T) {
	e := newGATestEnv(t, true)
	acme := e.seedInstallation("Acme", model.GitHubInstallationActive)
	gone := e.seedInstallation("old", model.GitHubInstallationRemoved)
	e.installations.grants[[2]uuid.UUID{e.ns.ID, acme.ID}] = true
	e.installations.grants[[2]uuid.UUID{e.ns.ID, gone.ID}] = true

	got, err := e.svc.AuthSources(context.Background(), e.ns.ID)
	if err != nil || len(got) != 1 || !got["acme"] {
		t.Fatalf("AuthSources = %v, %v", got, err)
	}
	if got, err := newGATestEnv(t, false).svc.AuthSources(context.Background(), e.ns.ID); err != nil || len(got) != 0 {
		t.Fatalf("unconfigured AuthSources = %v, %v", got, err)
	}
}

func TestListNamespaceInstallations(t *testing.T) {
	e := newGATestEnv(t, true)
	inst := e.seedInstallation("acme", model.GitHubInstallationActive)
	e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] = true

	if _, err := e.svc.ListNamespaceInstallations(context.Background(), e.nsUser(model.NamespaceRoleMember), "acme"); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("member err = %v", err)
	}
	got, err := e.svc.ListNamespaceInstallations(context.Background(), e.nsUser(model.NamespaceRoleAdmin), "acme")
	if err != nil || len(got) != 1 || got[0].ID != inst.ID {
		t.Fatalf("got %+v, %v", got, err)
	}

	u := newGATestEnv(t, false)
	if got, err := u.svc.ListNamespaceInstallations(context.Background(), adminAuthInfo(), "acme"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("unconfigured = %+v, %v", got, err)
	}
}

func TestListInstallationRepos(t *testing.T) {
	e := newGATestEnv(t, true)
	inst := e.seedInstallation("acme", model.GitHubInstallationActive)
	other := e.seedInstallation("other", model.GitHubInstallationActive) // not granted
	e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] = true
	e.seedRepo("https://github.com/acme/api", false)
	e.client.repos = []ghapp.Repo{
		{FullName: "acme/api", HTMLURL: "https://github.com/acme/api", Private: true},
		{FullName: "acme/web", HTMLURL: "https://github.com/acme/web", Description: "Site"},
	}
	e.client.truncated = true
	owner := e.nsUser(model.NamespaceRoleOwner)

	got, err := e.svc.ListInstallationRepos(context.Background(), owner, "acme", inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if e.client.gotRepoInst != inst.InstallationID || !got.Truncated || len(got.Repositories) != 2 ||
		!got.Repositories[0].Registered || got.Repositories[1].Registered || got.Repositories[1].Description != "Site" ||
		got.Repositories[0].URL != "https://github.com/acme/api" {
		t.Fatalf("got %+v", got)
	}

	if _, err := e.svc.ListInstallationRepos(context.Background(), owner, "acme", other.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("ungranted err = %v", err)
	}
	if _, err := e.svc.ListInstallationRepos(context.Background(), e.nsUser(model.NamespaceRoleMember), "acme", inst.ID); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("member err = %v", err)
	}
}

func TestListInstallationRepos_Errors(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{vcs.ErrInstallationGone, "github_app_installation_unavailable"},
		{vcs.ErrInstallationSuspended, "github_app_installation_unavailable"},
		{vcs.ErrAppAuth, "github_app_installation_unavailable"},
		{vcs.ErrRateLimited, "repo_rate_limited"},
	}
	for _, tt := range tests {
		e := newGATestEnv(t, true)
		inst := e.seedInstallation("acme", model.GitHubInstallationActive)
		e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] = true
		e.client.reposErr = tt.err
		if _, err := e.svc.ListInstallationRepos(context.Background(), adminAuthInfo(), "acme", inst.ID); srErrKey(err) != tt.want {
			t.Errorf("%v: err = %v, want key %s", tt.err, err, tt.want)
		}
	}

	e := newGATestEnv(t, true)
	inst := e.seedInstallation("acme", model.GitHubInstallationActive)
	e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] = true
	e.client.reposErr = errors.New("timeout")
	if _, err := e.svc.ListInstallationRepos(context.Background(), adminAuthInfo(), "acme", inst.ID); err == nil || srErrKey(err) != "" {
		t.Fatalf("transient err = %v", err)
	}

	u := newGATestEnv(t, false)
	if _, err := u.svc.ListInstallationRepos(context.Background(), adminAuthInfo(), "acme", uuid.New()); srErrKey(err) != "github_app_not_configured" {
		t.Fatalf("unconfigured err = %v", err)
	}
}

// --- SourceRepoService annotation ---

type srFakeAuthSources struct {
	logins map[string]bool
	err    error
}

func (f srFakeAuthSources) AuthSources(context.Context, uuid.UUID) (map[string]bool, error) {
	return f.logins, f.err
}

func TestSourceRepoService_AnnotatesAuth(t *testing.T) {
	e := newSRTestEnv(t)
	e.svc.SetAuthSources(srFakeAuthSources{logins: map[string]bool{"acme": true}})
	app := e.seedRepo(t, e.ns.ID, "https://github.com/ACME/api")
	tok := e.seedRepo(t, e.ns.ID, "https://github.com/acme/web")
	enc := "enc(t)"
	e.catalog.repos[tok.ID].TokenEnc = &enc
	none := e.seedRepo(t, e.ns.ID, "https://github.com/other/api")
	admin := adminAuthInfo()

	repos, err := e.svc.ListNamespaceRepos(context.Background(), admin, "acme", false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[uuid.UUID]string{app.ID: model.SourceRepoAuthApp, tok.ID: model.SourceRepoAuthToken, none.ID: model.SourceRepoAuthNone}
	for _, r := range repos {
		if r.AuthSource != want[r.ID] {
			t.Errorf("%s: AuthSource = %q, want %q", r.URL, r.AuthSource, want[r.ID])
		}
	}

	got, err := e.svc.GetNamespaceRepo(context.Background(), admin, "acme", app.ID)
	if err != nil || got.AuthSource != model.SourceRepoAuthApp {
		t.Fatalf("GetNamespaceRepo = %+v, %v", got, err)
	}

	if _, _, err := e.svc.AssignProjectRepo(context.Background(), admin, "TEST", app.ID); err != nil {
		t.Fatal(err)
	}
	assigned, err := e.svc.ListProjectRepos(context.Background(), admin, "TEST")
	if err != nil || len(assigned) != 1 || assigned[0].AuthSource != model.SourceRepoAuthApp {
		t.Fatalf("ListProjectRepos = %+v, %v", assigned, err)
	}
	available, err := e.svc.ListAvailableProjectRepos(context.Background(), admin, "TEST")
	if err != nil || len(available) != 2 || available[0].AuthSource == "" {
		t.Fatalf("ListAvailableProjectRepos = %+v, %v", available, err)
	}
}

func TestSourceRepoService_AuthSourcesErrorFallsBack(t *testing.T) {
	e := newSRTestEnv(t)
	e.svc.SetAuthSources(srFakeAuthSources{err: errors.New("db down")})
	e.seedRepo(t, e.ns.ID, "https://github.com/acme/api")
	repos, err := e.svc.ListNamespaceRepos(context.Background(), adminAuthInfo(), "acme", false)
	if err != nil || len(repos) != 1 || repos[0].AuthSource != model.SourceRepoAuthNone {
		t.Fatalf("repos = %+v, %v", repos, err)
	}

	created, err := newSRTestEnv(t).svc.CreateNamespaceRepo(context.Background(), adminAuthInfo(), "acme",
		CreateSourceRepoInput{URL: "https://github.com/acme/x"})
	if err != nil || created.AuthSource != model.SourceRepoAuthNone {
		t.Fatalf("created without auth sources = %+v, %v", created, err)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `cd api && mise exec -- go test ./internal/service/ -run 'AuthSources|NamespaceInstallations|InstallationRepos|AnnotatesAuth|FallsBack' -v`
Expected: FAIL to compile, `e.svc.AuthSources undefined` / `SetAuthSources undefined`.

- [ ] **Step 3: Append the picker and auth methods to `api/internal/service/github_app.go`**

Add `"errors"`, `"strings"` and `"github.com/aidan-bailey/weaver/internal/vcs"` to its imports, then append:

```go
func errGitHubAppInstallationUnavailable() error {
	return model.NewKeyedError(model.ErrValidation, "github_app_installation_unavailable",
		"GitHub no longer lets Weaver use this installation", nil)
}

func errGitHubRateLimited() error {
	return model.NewKeyedError(model.ErrValidation, "repo_rate_limited", "GitHub's rate limit was reached", nil)
}

// AuthSources returns the lower-cased account logins of the active
// installations granted to a namespace. It is empty when the App is not configured.
func (s *GitHubAppService) AuthSources(ctx context.Context, namespaceID uuid.UUID) (map[string]bool, error) {
	if !s.Configured() {
		return map[string]bool{}, nil
	}
	insts, err := s.installations.ListActiveForNamespace(ctx, namespaceID)
	if err != nil {
		return nil, fmt.Errorf("listing namespace github installations: %w", err)
	}
	logins := make(map[string]bool, len(insts))
	for _, in := range insts {
		logins[strings.ToLower(in.AccountLogin)] = true
	}
	return logins, nil
}

// ListNamespaceInstallations returns the active installations granted to a
// namespace (none when the App is not configured). Database only. Requires
// namespace owner/admin.
func (s *GitHubAppService) ListNamespaceInstallations(ctx context.Context, info *model.AuthInfo, slug string) ([]model.GitHubInstallation, error) {
	ns, err := resolveNamespace(ctx, s.namespaces, s.nsMembers, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return nil, err
	}
	if !s.Configured() {
		return []model.GitHubInstallation{}, nil
	}
	insts, err := s.installations.ListActiveForNamespace(ctx, ns.ID)
	if err != nil {
		return nil, fmt.Errorf("listing namespace github installations: %w", err)
	}
	if insts == nil {
		insts = []model.GitHubInstallation{}
	}
	return insts, nil
}

// ListInstallationRepos lists the repositories an installation granted to
// the namespace can see, marking those already in its catalog. Requires
// namespace owner/admin.
func (s *GitHubAppService) ListInstallationRepos(ctx context.Context, info *model.AuthInfo, slug string, installationID uuid.UUID) (*model.GitHubAppRepoList, error) {
	ns, err := resolveNamespace(ctx, s.namespaces, s.nsMembers, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return nil, err
	}
	if !s.Configured() {
		return nil, errGitHubAppNotConfigured()
	}
	granted, err := s.installations.ListActiveForNamespace(ctx, ns.ID)
	if err != nil {
		return nil, fmt.Errorf("listing namespace github installations: %w", err)
	}
	var inst *model.GitHubInstallation
	for i := range granted {
		if granted[i].ID == installationID {
			inst = &granted[i]
		}
	}
	if inst == nil {
		return nil, model.ErrNotFound
	}

	repos, truncated, err := s.client.ListInstallationRepos(ctx, inst.InstallationID)
	if err != nil {
		switch {
		case errors.Is(err, vcs.ErrInstallationGone), errors.Is(err, vcs.ErrInstallationSuspended), errors.Is(err, vcs.ErrAppAuth):
			return nil, errGitHubAppInstallationUnavailable()
		case errors.Is(err, vcs.ErrRateLimited):
			return nil, errGitHubRateLimited()
		default:
			return nil, fmt.Errorf("listing installation repositories: %w", err)
		}
	}

	existing, err := s.repos.ListByNamespace(ctx, ns.ID, true)
	if err != nil {
		return nil, fmt.Errorf("listing source repositories: %w", err)
	}
	registered := make(map[string]bool, len(existing))
	for _, r := range existing {
		registered[strings.ToLower(r.URL)] = true
	}

	out := &model.GitHubAppRepoList{Repositories: make([]model.GitHubAppRepo, 0, len(repos)), Truncated: truncated}
	for _, r := range repos {
		repoURL := r.HTMLURL
		if normalized, _, err := vcs.Normalize(r.HTMLURL); err == nil {
			repoURL = normalized
		}
		out.Repositories = append(out.Repositories, model.GitHubAppRepo{
			FullName:    r.FullName,
			URL:         repoURL,
			Description: r.Description,
			Private:     r.Private,
			Archived:    r.Archived,
			Registered:  registered[strings.ToLower(repoURL)],
		})
	}
	return out, nil
}
```

- [ ] **Step 4: Annotate repositories in `api/internal/service/source_repo.go`**

Add the interface after `SourceRepoEncryptor`:

```go
// SourceRepoAuthSources reports which GitHub owners a namespace's GitHub App
// installations cover (GitHubAppService).
type SourceRepoAuthSources interface {
	AuthSources(ctx context.Context, namespaceID uuid.UUID) (map[string]bool, error)
}
```

Add a field `authSources SourceRepoAuthSources` to `SourceRepoService`, and after `SetPublisher`:

```go
// SetAuthSources configures how repositories' auth sources are resolved.
// Without it, repositories report only "token" or "none".
func (s *SourceRepoService) SetAuthSources(a SourceRepoAuthSources) {
	s.authSources = a
}
```

Append to the `// --- helpers ---` section:

```go
// authLogins returns the owners covered by a namespace's App installations.
// A lookup failure is logged and treated as none, so listings still work.
func (s *SourceRepoService) authLogins(ctx context.Context, namespaceID *uuid.UUID) map[string]bool {
	if s.authSources == nil || namespaceID == nil {
		return nil
	}
	logins, err := s.authSources.AuthSources(ctx, *namespaceID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("resolving github app auth sources")
		return nil
	}
	return logins
}

// annotateAuth sets AuthSource on repos, which all belong to namespaceID.
func (s *SourceRepoService) annotateAuth(ctx context.Context, namespaceID *uuid.UUID, repos []model.SourceRepo) {
	logins := s.authLogins(ctx, namespaceID)
	for i := range repos {
		repos[i].AuthSource = authSourceFor(&repos[i], logins)
	}
}

// annotateRepo sets AuthSource on one repository.
func (s *SourceRepoService) annotateRepo(ctx context.Context, repo *model.SourceRepo) {
	repo.AuthSource = authSourceFor(repo, s.authLogins(ctx, &repo.NamespaceID))
}

// authSourceFor applies the precedence: the repository's own token, then a
// granted installation covering its owner, then none.
func authSourceFor(r *model.SourceRepo, logins map[string]bool) string {
	if r.HasToken() {
		return model.SourceRepoAuthToken
	}
	if r.Provider == model.SourceRepoProviderGitHub {
		if owner, ok := vcs.GitHubOwner(r.URL); ok && logins[strings.ToLower(owner)] {
			return model.SourceRepoAuthApp
		}
	}
	return model.SourceRepoAuthNone
}
```

Then call them before each successful return:

| Method | Insert before its final `return` |
|---|---|
| `ListNamespaceRepos` | `s.annotateAuth(ctx, &ns.ID, repos)` |
| `GetNamespaceRepo` | replace `return s.repoInNamespace(ctx, ns.ID, repoID)` with `repo, err := s.repoInNamespace(ctx, ns.ID, repoID)`, `if err != nil { return nil, err }`, `s.annotateRepo(ctx, repo)`, `return repo, nil` |
| `CreateNamespaceRepo` | `s.annotateRepo(ctx, repo)` (after `s.publishSync`) |
| `UpdateNamespaceRepo` | `s.annotateRepo(ctx, repo)` (after the `tokenChanged` publish) |
| `ListProjectRepos` | `s.annotateAuth(ctx, project.NamespaceID, repos)` |
| `ListAvailableProjectRepos` | `s.annotateAuth(ctx, project.NamespaceID, available)` |
| `AssignProjectRepo` | `s.annotateRepo(ctx, repo)` |

- [ ] **Step 5: Run the service package**

Run: `cd api && mise exec -- go test ./internal/service/ -race -cover`
Expected: PASS, coverage ≥ 80%.

- [ ] **Step 6: Commit**

```bash
git add api/internal/service/github_app.go api/internal/service/github_app_test.go api/internal/service/source_repo.go
git commit -m "Serve GitHub App repository picker and repository auth sources"
```

---

### Task 9: Worker: token resolution and reconcile

**Files:**
- Modify: `api/internal/workers/repo_sync.go`
- Modify: `api/internal/workers/repo_sync_test.go` (append)

- [ ] **Step 1: Write the failing tests** (append to `api/internal/workers/repo_sync_test.go`)

```go
type srFakeInstallations struct {
	inst     *model.GitHubInstallation // returned for any owner when set
	err      error
	gotOwner string
	statuses map[uuid.UUID]string
}

func (f *srFakeInstallations) FindActiveGrantedInstallation(_ context.Context, _ uuid.UUID, owner string) (*model.GitHubInstallation, error) {
	f.gotOwner = owner
	if f.err != nil {
		return nil, f.err
	}
	if f.inst == nil {
		return nil, model.ErrNotFound
	}
	return f.inst, nil
}

func (f *srFakeInstallations) SetStatus(_ context.Context, id uuid.UUID, status string) error {
	if f.statuses == nil {
		f.statuses = map[uuid.UUID]string{}
	}
	f.statuses[id] = status
	return nil
}

type srFakeTokens struct {
	token string
	err   error
	calls []int64
}

func (f *srFakeTokens) Token(_ context.Context, id int64) (string, error) {
	f.calls = append(f.calls, id)
	return f.token, f.err
}

func appInstallation() *model.GitHubInstallation {
	return &model.GitHubInstallation{ID: uuid.New(), InstallationID: 77, AccountLogin: "acme", Status: model.GitHubInstallationActive}
}

func TestRepoSync_AppTokenUsedWhenNoPAT(t *testing.T) {
	repo := ghRepo("https://github.com/acme/api")
	store := newSRFakeStore(repo)
	p := &srFakeProvider{}
	installs := &srFakeInstallations{inst: appInstallation()}
	tokens := &srFakeTokens{token: "ghs_app"}
	s := newTestSyncer(store, p, srFakeDecryptor{})
	s.SetGitHubApp(installs, tokens)

	if err := s.Sync(context.Background(), repo.ID); err != nil {
		t.Fatal(err)
	}
	if installs.gotOwner != "acme" || len(tokens.calls) != 1 || tokens.calls[0] != 77 || p.gotTokens[0] != "ghs_app" {
		t.Fatalf("owner %q, token calls %v, provider tokens %v", installs.gotOwner, tokens.calls, p.gotTokens)
	}
	if res := store.results[repo.ID]; len(res) != 1 || res[0].Status != model.SourceRepoSyncOK {
		t.Fatalf("results = %+v", res)
	}
}

func TestRepoSync_PATWinsOverApp(t *testing.T) {
	repo := ghRepo("https://github.com/acme/api")
	tok := "enc:pat"
	repo.TokenEnc = &tok
	p := &srFakeProvider{}
	tokens := &srFakeTokens{token: "ghs_app"}
	s := newTestSyncer(newSRFakeStore(repo), p, srFakeDecryptor{})
	s.SetGitHubApp(&srFakeInstallations{inst: appInstallation()}, tokens)

	if err := s.Sync(context.Background(), repo.ID); err != nil {
		t.Fatal(err)
	}
	if len(tokens.calls) != 0 || p.gotTokens[0] != "pat" {
		t.Fatalf("token calls %v, provider tokens %v", tokens.calls, p.gotTokens)
	}
}

func TestRepoSync_NoInstallationOrNoAppIsAnonymous(t *testing.T) {
	repo := ghRepo("https://github.com/acme/api")
	p := &srFakeProvider{}
	s := newTestSyncer(newSRFakeStore(repo), p, srFakeDecryptor{})
	s.SetGitHubApp(&srFakeInstallations{}, &srFakeTokens{token: "x"})
	if err := s.Sync(context.Background(), repo.ID); err != nil || p.gotTokens[0] != "" {
		t.Fatalf("err %v, tokens %v", err, p.gotTokens)
	}

	p2 := &srFakeProvider{}
	if err := newTestSyncer(newSRFakeStore(repo), p2, srFakeDecryptor{}).Sync(context.Background(), repo.ID); err != nil || p2.gotTokens[0] != "" {
		t.Fatalf("unconfigured: err %v, tokens %v", err, p2.gotTokens)
	}
}

func TestRepoSyncTask_AppTokenFailures(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantKey    string
		wantStatus string // installation status set, "" = unchanged
		wantRetry  bool
	}{
		{"gone", vcs.ErrInstallationGone, model.SourceRepoErrAppUnavailable, model.GitHubInstallationRemoved, false},
		{"suspended", vcs.ErrInstallationSuspended, model.SourceRepoErrAppUnavailable, model.GitHubInstallationSuspended, false},
		{"app auth", vcs.ErrAppAuth, model.SourceRepoErrAppUnavailable, "", false},
		{"rate limited", vcs.ErrRateLimited, model.SourceRepoErrRateLimited, "", false},
		{"transient", errors.New("timeout"), model.SourceRepoErrFetchFailed, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := ghRepo("https://github.com/acme/api")
			store := newSRFakeStore(repo)
			p := &srFakeProvider{}
			inst := appInstallation()
			installs := &srFakeInstallations{inst: inst}
			s := newTestSyncer(store, p, srFakeDecryptor{})
			s.SetGitHubApp(installs, &srFakeTokens{err: tt.err})

			err := NewRepoSyncTask(s, zerolog.Nop()).Execute(context.Background(), syncPayload(t, repo.ID))
			if (err != nil) != tt.wantRetry {
				t.Fatalf("Execute err = %v, want retry %v", err, tt.wantRetry)
			}
			res := store.results[repo.ID]
			if len(res) != 1 || res[0].Status != model.SourceRepoSyncError || *res[0].ErrorKey != tt.wantKey ||
				!res[0].SyncedAt.Equal(srFixedNow) {
				t.Fatalf("results = %+v", res)
			}
			if installs.statuses[inst.ID] != tt.wantStatus {
				t.Fatalf("installation status = %q, want %q", installs.statuses[inst.ID], tt.wantStatus)
			}
			if len(p.calls) != 0 {
				t.Fatal("provider called without a token")
			}
		})
	}
}

func TestRepoSync_InstallationLookupErrorIsRetried(t *testing.T) {
	repo := ghRepo("https://github.com/acme/api")
	store := newSRFakeStore(repo)
	s := newTestSyncer(store, &srFakeProvider{}, srFakeDecryptor{})
	s.SetGitHubApp(&srFakeInstallations{err: errors.New("db down")}, &srFakeTokens{})
	if err := NewRepoSyncTask(s, zerolog.Nop()).Execute(context.Background(), syncPayload(t, repo.ID)); err == nil {
		t.Fatal("want a retryable error")
	}
}

type srFakeReconciler struct {
	calls int
	err   error
}

func (f *srFakeReconciler) Reconcile(context.Context) error {
	f.calls++
	return f.err
}

func TestRepoRefreshTask_ReconcilesFirstAndContinuesOnFailure(t *testing.T) {
	a := ghRepo("https://github.com/a/a")
	p := &srFakeProvider{}
	task := NewRepoRefreshTask(newTestSyncer(newSRFakeStore(a), p, srFakeDecryptor{}), zerolog.Nop())
	r := &srFakeReconciler{err: errors.New("github down")}
	task.SetReconciler(r)

	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if r.calls != 1 || len(p.calls) != 1 {
		t.Fatalf("reconcile calls %d, provider calls %v", r.calls, p.calls)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `cd api && mise exec -- go test ./internal/workers/ -run 'RepoSync|RepoRefresh' -v`
Expected: FAIL to compile, `s.SetGitHubApp undefined`.

- [ ] **Step 3: Implement in `api/internal/workers/repo_sync.go`**

Add after `repoTokenDecryptor`:

```go
// InstallationTokens mints GitHub App installation tokens (*app.Client).
type InstallationTokens interface {
	Token(ctx context.Context, installationID int64) (string, error)
}

// repoInstallationStore finds the installation that covers a repository
// (repository.GitHubInstallationRepository).
type repoInstallationStore interface {
	FindActiveGrantedInstallation(ctx context.Context, namespaceID uuid.UUID, owner string) (*model.GitHubInstallation, error)
	SetStatus(ctx context.Context, id uuid.UUID, status string) error
}

// installationReconciler refreshes the App's installations (service.GitHubAppService).
type installationReconciler interface {
	Reconcile(ctx context.Context) error
}
```

Add two fields to `RepoSyncer`: `installations repoInstallationStore` and `tokens InstallationTokens`, and after `NewRepoSyncer`:

```go
// SetGitHubApp lets the syncer authenticate as the GitHub App for
// repositories without their own token. Call it only when the App is
// configured: without it, such repositories sync anonymously.
func (s *RepoSyncer) SetGitHubApp(installations repoInstallationStore, tokens InstallationTokens) {
	s.installations = installations
	s.tokens = tokens
}
```

Replace the token block in `syncRepo` (from `token := ""` through the closing brace of `if repo.HasToken() { ... }`) with:

```go
	token, err := s.resolveToken(ctx, repo)
	if err != nil {
		return err
	}
```

and add the resolver after `syncRepo`:

```go
// resolveToken picks the repository's credential: its own token, else a
// token for the active installation granted to its namespace that covers its
// owner, else none. A failure is recorded before it is returned, wrapped so
// isPermanentSyncError classifies it.
func (s *RepoSyncer) resolveToken(ctx context.Context, repo *model.SourceRepo) (string, error) {
	if repo.HasToken() {
		plain, err := s.decryptor.Decrypt(*repo.TokenEnc)
		if err != nil {
			if recErr := s.record(ctx, repo.ID, failure(model.SourceRepoErrAuthFailed, s.now())); recErr != nil {
				return "", recErr
			}
			return "", fmt.Errorf("%w: decrypting token: %v", vcs.ErrAuth, err)
		}
		return plain, nil
	}
	if s.tokens == nil || repo.Provider != model.SourceRepoProviderGitHub {
		return "", nil
	}
	owner, ok := vcs.GitHubOwner(repo.URL)
	if !ok {
		return "", nil
	}
	inst, err := s.installations.FindActiveGrantedInstallation(ctx, repo.NamespaceID, owner)
	if errors.Is(err, model.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("finding github app installation for repository %s: %w", repo.ID, err)
	}

	token, err := s.tokens.Token(ctx, inst.InstallationID)
	if err == nil {
		return token, nil
	}
	key := model.SourceRepoErrFetchFailed
	switch {
	case errors.Is(err, vcs.ErrInstallationGone):
		key = model.SourceRepoErrAppUnavailable
		s.setInstallationStatus(ctx, inst, model.GitHubInstallationRemoved)
	case errors.Is(err, vcs.ErrInstallationSuspended):
		key = model.SourceRepoErrAppUnavailable
		s.setInstallationStatus(ctx, inst, model.GitHubInstallationSuspended)
	case errors.Is(err, vcs.ErrAppAuth):
		key = model.SourceRepoErrAppUnavailable
		s.logger.Error().Err(err).Msg("GitHub rejected the GitHub App's credentials; check GITHUB_APP_CLIENT_ID and the private key")
	case errors.Is(err, vcs.ErrRateLimited):
		key = model.SourceRepoErrRateLimited
	}
	if recErr := s.record(ctx, repo.ID, failure(key, s.now())); recErr != nil {
		return "", recErr
	}
	return "", fmt.Errorf("minting installation token for repository %s: %w", repo.ID, err)
}

func (s *RepoSyncer) setInstallationStatus(ctx context.Context, inst *model.GitHubInstallation, status string) {
	if err := s.installations.SetStatus(ctx, inst.ID, status); err != nil {
		s.logger.Warn().Err(err).Int64("installation_id", inst.InstallationID).Msg("failed to record github app installation status")
	}
}
```

Extend `isPermanentSyncError`:

```go
func isPermanentSyncError(err error) bool {
	return errors.Is(err, vcs.ErrNotFound) || errors.Is(err, vcs.ErrAuth) ||
		errors.Is(err, vcs.ErrRateLimited) || errors.Is(err, vcs.ErrInvalidURL) ||
		errors.Is(err, vcs.ErrInstallationGone) || errors.Is(err, vcs.ErrInstallationSuspended) ||
		errors.Is(err, vcs.ErrAppAuth)
}
```

Add a `reconciler installationReconciler` field to `RepoRefreshTask`, a setter, and a first step in `Run`:

```go
// SetReconciler makes each run refresh the App's installations first. Call
// it only when the App is configured.
func (t *RepoRefreshTask) SetReconciler(r installationReconciler) {
	t.reconciler = r
}
```

At the top of `Run`, before `now := ...`:

```go
	if t.reconciler != nil {
		if err := t.reconciler.Reconcile(ctx); err != nil {
			t.logger.Warn().Err(err).Msg("reconciling github app installations failed; syncing repositories anyway")
		}
	}
```

- [ ] **Step 4: Run the workers package**

Run: `cd api && mise exec -- go test ./internal/workers/ -race -cover`
Expected: PASS, coverage ≥ 80%.

- [ ] **Step 5: Commit**

```bash
git add api/internal/workers/repo_sync.go api/internal/workers/repo_sync_test.go
git commit -m "Sync repositories with GitHub App installation tokens"
```

---

### Task 10: Handlers

**Files:**
- Create: `api/internal/handler/github_app.go`, `api/internal/handler/github_app_test.go`
- Modify: `api/internal/handler/source_repo.go` (`sourceRepoResponse`, `toSourceRepoResponse`)
- Modify: `api/internal/handler/source_repo_test.go` (append)

- [ ] **Step 1: Write the failing tests** (`api/internal/handler/github_app_test.go`)

```go
package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/vcs"
	ghapp "github.com/aidan-bailey/weaver/internal/vcs/github/app"
)

type gaHFakeInstallations struct {
	byID   map[uuid.UUID]*model.GitHubInstallation
	grants map[[2]uuid.UUID]bool
}

func (f *gaHFakeInstallations) Upsert(_ context.Context, inst *model.GitHubInstallation) error {
	for id, e := range f.byID {
		if e.InstallationID == inst.InstallationID {
			inst.ID = id
		}
	}
	cp := *inst
	f.byID[inst.ID] = &cp
	return nil
}
func (f *gaHFakeInstallations) MarkRemovedExcept(context.Context, []int64, time.Time) error { return nil }
func (f *gaHFakeInstallations) GetByID(_ context.Context, id uuid.UUID) (*model.GitHubInstallation, error) {
	if e, ok := f.byID[id]; ok {
		return e, nil
	}
	return nil, model.ErrNotFound
}
func (f *gaHFakeInstallations) List(context.Context) ([]model.GitHubInstallation, error) {
	out := []model.GitHubInstallation{}
	for _, e := range f.byID {
		out = append(out, *e)
	}
	return out, nil
}
func (f *gaHFakeInstallations) Grant(_ context.Context, ns, inst, _ uuid.UUID) (bool, error) {
	k := [2]uuid.UUID{ns, inst}
	created := !f.grants[k]
	f.grants[k] = true
	return created, nil
}
func (f *gaHFakeInstallations) Revoke(_ context.Context, ns, inst uuid.UUID) (bool, error) {
	k := [2]uuid.UUID{ns, inst}
	had := f.grants[k]
	delete(f.grants, k)
	return had, nil
}
func (f *gaHFakeInstallations) ListGrants(context.Context) ([]model.GitHubInstallationGrant, error) {
	out := []model.GitHubInstallationGrant{}
	for k := range f.grants {
		out = append(out, model.GitHubInstallationGrant{NamespaceID: k[0], InstallationID: k[1], Slug: "acme", DisplayName: "Acme"})
	}
	return out, nil
}
func (f *gaHFakeInstallations) ListActiveForNamespace(_ context.Context, ns uuid.UUID) ([]model.GitHubInstallation, error) {
	out := []model.GitHubInstallation{}
	for k := range f.grants {
		if e := f.byID[k[1]]; k[0] == ns && e.Status == model.GitHubInstallationActive {
			out = append(out, *e)
		}
	}
	return out, nil
}

// ListGitHubWithoutTokenByOwner makes srFakeCatalog satisfy service.GitHubAppSourceRepos.
func (f *srFakeCatalog) ListGitHubWithoutTokenByOwner(_ context.Context, nsID uuid.UUID, owner string) ([]model.SourceRepo, error) {
	var out []model.SourceRepo
	for id, r := range f.repos {
		o, ok := vcs.GitHubOwner(r.URL)
		if !f.deleted[id] && r.NamespaceID == nsID && !r.HasToken() && ok && strings.EqualFold(o, owner) {
			out = append(out, *r)
		}
	}
	return out, nil
}

type gaHFakeClient struct {
	repos    []ghapp.Repo
	reposErr error
}

func (c *gaHFakeClient) ListInstallations(context.Context) ([]ghapp.Installation, bool, error) {
	return []ghapp.Installation{{ID: 5, AccountLogin: "acme", AccountType: "Organization", RepositorySelection: "all"}}, true, nil
}
func (c *gaHFakeClient) ListInstallationRepos(context.Context, int64) ([]ghapp.Repo, bool, error) {
	return c.repos, false, c.reposErr
}

type gaHandlerEnv struct {
	h             *GitHubAppHandler
	installations *gaHFakeInstallations
	client        *gaHFakeClient
	nsMembers     *srFakeNSMembers
	ns            *model.Namespace
	publisher     *srFakePublisher
}

func newGAHandlerEnv(t *testing.T, configured bool) *gaHandlerEnv {
	t.Helper()
	e := &gaHandlerEnv{
		installations: &gaHFakeInstallations{byID: map[uuid.UUID]*model.GitHubInstallation{}, grants: map[[2]uuid.UUID]bool{}},
		client:        &gaHFakeClient{},
		nsMembers:     &srFakeNSMembers{roles: map[[2]uuid.UUID]string{}},
		ns:            &model.Namespace{ID: uuid.New(), Slug: "acme", DisplayName: "Acme"},
		publisher:     &srFakePublisher{},
	}
	deps := service.GitHubAppDeps{
		Installations: e.installations,
		Repos:         newSRFakeCatalog(),
		Namespaces:    &srFakeNamespaces{bySlug: map[string]*model.Namespace{"acme": e.ns}},
		NSMembers:     e.nsMembers,
		Slug:          "weaver-test",
	}
	if configured {
		deps.Client = e.client
	}
	svc := service.NewGitHubAppService(deps)
	svc.SetPublisher(e.publisher)
	e.h = NewGitHubAppHandler(svc)
	return e
}

func (e *gaHandlerEnv) seed(status string) *model.GitHubInstallation {
	inst := &model.GitHubInstallation{ID: uuid.New(), InstallationID: 5, AccountLogin: "acme",
		AccountType: "Organization", RepositorySelection: "all", Status: status}
	e.installations.byID[inst.ID] = inst
	return inst
}

func gaAdmin() *model.AuthInfo {
	return &model.AuthInfo{UserID: uuid.New(), Email: "a@test.com", GlobalRole: model.RoleAdmin}
}

func gaUser() *model.AuthInfo {
	return &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
}

func gaErrorKey(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct {
		Error struct {
			Key string `json:"error_key"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return resp.Error.Key
}

func TestGitHubAppHandler_AdminGetAndReconcile(t *testing.T) {
	e := newGAHandlerEnv(t, true)

	w := httptest.NewRecorder()
	e.h.AdminGet(w, srRequest(http.MethodGet, "/admin/github-app", "", gaUser(), nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d", w.Code)
	}

	w = httptest.NewRecorder()
	e.h.AdminReconcile(w, srRequest(http.MethodPost, "/admin/github-app/installations/reconcile", "", gaAdmin(), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("reconcile status = %d: %s", w.Code, w.Body.String())
	}
	var view model.GitHubAppView
	srData(t, w, &view)
	if !view.Configured || len(view.Installations) != 1 || view.Installations[0].AccountLogin != "acme" ||
		view.InstallURL != "https://github.com/apps/weaver-test/installations/new" {
		t.Fatalf("view = %+v", view)
	}

	w = httptest.NewRecorder()
	e.h.AdminGet(w, srRequest(http.MethodGet, "/admin/github-app", "", nil, nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", w.Code)
	}
}

func TestGitHubAppHandler_ReconcileNotConfigured(t *testing.T) {
	e := newGAHandlerEnv(t, false)
	w := httptest.NewRecorder()
	e.h.AdminReconcile(w, srRequest(http.MethodPost, "/admin/github-app/installations/reconcile", "", gaAdmin(), nil))
	if w.Code != http.StatusBadRequest || gaErrorKey(t, w) != "github_app_not_configured" {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
}

func TestGitHubAppHandler_GrantRevoke(t *testing.T) {
	e := newGAHandlerEnv(t, true)
	active := e.seed(model.GitHubInstallationActive)
	params := map[string]string{"installationId": active.ID.String(), "slug": "acme"}

	w := httptest.NewRecorder()
	e.h.AdminGrant(w, srRequest(http.MethodPut, "/", "", gaAdmin(), params))
	if w.Code != http.StatusNoContent || !e.installations.grants[[2]uuid.UUID{e.ns.ID, active.ID}] {
		t.Fatalf("grant status = %d", w.Code)
	}

	w = httptest.NewRecorder()
	e.h.AdminRevoke(w, srRequest(http.MethodDelete, "/", "", gaAdmin(), params))
	if w.Code != http.StatusNoContent || e.installations.grants[[2]uuid.UUID{e.ns.ID, active.ID}] {
		t.Fatalf("revoke status = %d", w.Code)
	}

	for name, tc := range map[string]struct {
		params map[string]string
		info   *model.AuthInfo
		status int
		key    string
	}{
		"non-admin":          {params, gaUser(), http.StatusForbidden, ""},
		"bad id":             {map[string]string{"installationId": "x", "slug": "acme"}, gaAdmin(), http.StatusBadRequest, ""},
		"unknown id":         {map[string]string{"installationId": uuid.New().String(), "slug": "acme"}, gaAdmin(), http.StatusNotFound, ""},
		"unknown namespace":  {map[string]string{"installationId": active.ID.String(), "slug": "nope"}, gaAdmin(), http.StatusNotFound, ""},
		"inactive":           {map[string]string{"installationId": e.seed(model.GitHubInstallationSuspended).ID.String(), "slug": "acme"}, gaAdmin(), http.StatusBadRequest, "github_app_installation_inactive"},
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			e.h.AdminGrant(w, srRequest(http.MethodPut, "/", "", tc.info, tc.params))
			if w.Code != tc.status || (tc.key != "" && gaErrorKey(t, w) != tc.key) {
				t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestGitHubAppHandler_NamespaceRoutes(t *testing.T) {
	e := newGAHandlerEnv(t, true)
	inst := e.seed(model.GitHubInstallationActive)
	e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] = true
	e.client.repos = []ghapp.Repo{{FullName: "acme/api", HTMLURL: "https://github.com/acme/api", Private: true}}

	owner := gaUser()
	e.nsMembers.roles[[2]uuid.UUID{e.ns.ID, owner.UserID}] = model.NamespaceRoleOwner
	member := gaUser()
	e.nsMembers.roles[[2]uuid.UUID{e.ns.ID, member.UserID}] = model.NamespaceRoleMember

	w := httptest.NewRecorder()
	e.h.ListNamespaceInstallations(w, srRequest(http.MethodGet, "/", "", owner, map[string]string{"slug": "acme"}))
	var insts []model.GitHubInstallation
	srData(t, w, &insts)
	if w.Code != http.StatusOK || len(insts) != 1 || insts[0].ID != inst.ID {
		t.Fatalf("installations status = %d body = %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	e.h.ListNamespaceInstallations(w, srRequest(http.MethodGet, "/", "", member, map[string]string{"slug": "acme"}))
	if w.Code != http.StatusForbidden {
		t.Fatalf("member status = %d", w.Code)
	}

	repoParams := map[string]string{"slug": "acme", "installationId": inst.ID.String()}
	w = httptest.NewRecorder()
	e.h.ListInstallationRepos(w, srRequest(http.MethodGet, "/", "", owner, repoParams))
	var list model.GitHubAppRepoList
	srData(t, w, &list)
	if w.Code != http.StatusOK || len(list.Repositories) != 1 || !list.Repositories[0].Private {
		t.Fatalf("repos status = %d body = %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	e.h.ListInstallationRepos(w, srRequest(http.MethodGet, "/", "", owner,
		map[string]string{"slug": "acme", "installationId": uuid.New().String()}))
	if w.Code != http.StatusNotFound {
		t.Fatalf("ungranted status = %d", w.Code)
	}

	e.client.reposErr = vcs.ErrInstallationGone
	w = httptest.NewRecorder()
	e.h.ListInstallationRepos(w, srRequest(http.MethodGet, "/", "", owner, repoParams))
	if w.Code != http.StatusBadRequest || gaErrorKey(t, w) != "github_app_installation_unavailable" {
		t.Fatalf("gone status = %d body = %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	e.h.ListInstallationRepos(w, srRequest(http.MethodGet, "/", "", owner, map[string]string{"slug": "acme", "installationId": "x"}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad id status = %d", w.Code)
	}
}
```

Append to `api/internal/handler/source_repo_test.go`:

```go
type srHFakeAuthSources map[string]bool

func (f srHFakeAuthSources) AuthSources(context.Context, uuid.UUID) (map[string]bool, error) {
	return f, nil
}

func TestSourceRepoHandler_ResponseCarriesAuth(t *testing.T) {
	e := newSRHandlerEnv(t)
	e.h.repos.SetAuthSources(srHFakeAuthSources{"acme": true})
	repo := e.seed("https://github.com/acme/api")

	w := httptest.NewRecorder()
	e.h.GetNamespace(w, srRequest(http.MethodGet, "/", "", e.nsUser(model.NamespaceRoleMember),
		map[string]string{"slug": "acme", "repoId": repo.ID.String()}))
	var got map[string]any
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["auth"] != "app" {
		t.Fatalf("status = %d auth = %v", w.Code, got["auth"])
	}
}

func TestToSourceRepoResponse_OmitsEmptyAuth(t *testing.T) {
	b, err := json.Marshal(toSourceRepoResponse(&model.SourceRepo{ID: uuid.New()}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"auth"`) {
		t.Fatalf("auth present without an AuthSource: %s", b)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `cd api && mise exec -- go test ./internal/handler/ -run 'GitHubAppHandler|CarriesAuth|OmitsEmptyAuth' -v`
Expected: FAIL to compile, `undefined: GitHubAppHandler`.

- [ ] **Step 3: Add `auth` to the source repository DTO** (`api/internal/handler/source_repo.go`)

In `sourceRepoResponse`, after `HasToken`:

```go
	Auth          string     `json:"auth,omitempty"` // "token", "app" or "none"; omitted where not computed
```

In `toSourceRepoResponse`, after `HasToken: r.HasToken(),`:

```go
		Auth:          r.AuthSource,
```

- [ ] **Step 4: Implement `api/internal/handler/github_app.go`**

```go
package handler

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// GitHubAppHandler serves the GitHub App admin endpoints and the namespace
// endpoints behind the repository picker.
type GitHubAppHandler struct {
	svc *service.GitHubAppService
}

// NewGitHubAppHandler creates a GitHubAppHandler.
func NewGitHubAppHandler(svc *service.GitHubAppService) *GitHubAppHandler {
	return &GitHubAppHandler{svc: svc}
}

// AdminGet handles GET /api/v1/admin/github-app
func (h *GitHubAppHandler) AdminGet(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	view, err := h.svc.AdminView(r.Context(), info)
	if err != nil {
		handleGitHubAppError(w, r, err, "failed to load github app")
		return
	}
	writeData(w, http.StatusOK, view)
}

// AdminReconcile handles POST /api/v1/admin/github-app/installations/reconcile
func (h *GitHubAppHandler) AdminReconcile(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	view, err := h.svc.AdminReconcile(r.Context(), info)
	if err != nil {
		handleGitHubAppError(w, r, err, "failed to reconcile github app installations")
		return
	}
	writeData(w, http.StatusOK, view)
}

// AdminGrant handles PUT /api/v1/admin/github-app/installations/{installationId}/namespaces/{slug}
func (h *GitHubAppHandler) AdminGrant(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	id, ok := parseInstallationID(w, r)
	if !ok {
		return
	}
	if err := h.svc.Grant(r.Context(), info, id, chi.URLParam(r, "slug")); err != nil {
		handleGitHubAppError(w, r, err, "failed to grant github app installation")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// AdminRevoke handles DELETE /api/v1/admin/github-app/installations/{installationId}/namespaces/{slug}
func (h *GitHubAppHandler) AdminRevoke(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	id, ok := parseInstallationID(w, r)
	if !ok {
		return
	}
	if err := h.svc.Revoke(r.Context(), info, id, chi.URLParam(r, "slug")); err != nil {
		handleGitHubAppError(w, r, err, "failed to revoke github app installation")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListNamespaceInstallations handles GET /api/v1/namespaces/{slug}/github-installations
func (h *GitHubAppHandler) ListNamespaceInstallations(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	insts, err := h.svc.ListNamespaceInstallations(r.Context(), info, chi.URLParam(r, "slug"))
	if err != nil {
		handleGitHubAppError(w, r, err, "failed to list namespace github installations")
		return
	}
	writeData(w, http.StatusOK, insts)
}

// ListInstallationRepos handles GET /api/v1/namespaces/{slug}/github-installations/{installationId}/repositories
func (h *GitHubAppHandler) ListInstallationRepos(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	id, ok := parseInstallationID(w, r)
	if !ok {
		return
	}
	list, err := h.svc.ListInstallationRepos(r.Context(), info, chi.URLParam(r, "slug"), id)
	if err != nil {
		handleGitHubAppError(w, r, err, "failed to list installation repositories")
		return
	}
	writeData(w, http.StatusOK, list)
}

func parseInstallationID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	return parseUUIDParam(w, r, "installationId", "invalid installation id")
}

func handleGitHubAppError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
	case errors.Is(err, model.ErrForbidden):
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
```

- [ ] **Step 5: Run the handler package**

Run: `cd api && mise exec -- go test ./internal/handler/ -race -cover`
Expected: PASS, coverage not below its previous value and ≥ 80%.

- [ ] **Step 6: Commit**

```bash
git add api/internal/handler/github_app.go api/internal/handler/github_app_test.go \
        api/internal/handler/source_repo.go api/internal/handler/source_repo_test.go
git commit -m "Add GitHub App admin and repository picker endpoints"
```

---

### Task 11: Wiring and routes

**Files:**
- Modify: `api/cmd/server/main.go`, `api/cmd/worker/main.go`

- [ ] **Step 1: Server wiring** (`api/cmd/server/main.go`)

Add imports `"os"` and `ghapp "github.com/aidan-bailey/weaver/internal/vcs/github/app"`.

After the `sourceRepoService := service.NewSourceRepoService(...)` block (and `namespaceService.SetSourceRepoAssignments(...)`):

```go
	// GitHub App (optional): lets namespaces sync repositories through
	// installation tokens and pick repositories from an installation.
	ghAppCfg, err := config.LoadGitHubApp(os.Getenv, os.ReadFile)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid GitHub App configuration")
	}
	githubAppDeps := service.GitHubAppDeps{
		Installations: repository.NewGitHubInstallationRepository(db),
		Repos:         sourceRepoRepo,
		Namespaces:    namespaceRepo,
		NSMembers:     namespaceMemberRepo,
	}
	if ghAppCfg != nil {
		// Set Client only when configured: a nil *ghapp.Client in the
		// interface would not be nil.
		githubAppDeps.Client = ghapp.New(cfg.GitHubAPIURL, ghAppCfg.ClientID, ghAppCfg.Key, &http.Client{Timeout: 15 * time.Second})
		githubAppDeps.Slug = ghAppCfg.Slug
		log.Info().Str("slug", ghAppCfg.Slug).Msg("GitHub App configured")
	}
	githubAppService := service.NewGitHubAppService(githubAppDeps)
	sourceRepoService.SetAuthSources(githubAppService)
```

If `err` is already declared in that scope, `:=` still compiles because `ghAppCfg` is new.

After `sourceRepoService.SetPublisher(publisher)`:

```go
	githubAppService.SetPublisher(publisher)
```

After `sourceRepos := handler.NewSourceRepoHandler(sourceRepoService)`:

```go
	githubApp := handler.NewGitHubAppHandler(githubAppService)
```

Inside `r.Route("/{slug}", ...)` under `/namespaces`, after the `r.Route("/"+handler.PathRepositories, ...)` block:

```go
					r.Route("/github-installations", func(r chi.Router) {
						r.Get("/", githubApp.ListNamespaceInstallations)
						r.Get("/{installationId}/repositories", githubApp.ListInstallationRepos)
					})
```

Inside `r.Route("/admin", ...)`, after the `/api-keys` route:

```go
				r.Route("/github-app", func(r chi.Router) {
					r.Get("/", githubApp.AdminGet)
					r.Post("/installations/reconcile", githubApp.AdminReconcile)
					r.Put("/installations/{installationId}/namespaces/{slug}", githubApp.AdminGrant)
					r.Delete("/installations/{installationId}/namespaces/{slug}", githubApp.AdminRevoke)
				})
```

- [ ] **Step 2: Worker wiring** (`api/cmd/worker/main.go`)

Add import `ghapp "github.com/aidan-bailey/weaver/internal/vcs/github/app"` (and `"github.com/aidan-bailey/weaver/internal/config"` if the file reaches config only through another name; it already calls `config.Load`).

Replace the provider construction so it uses the configured API URL:

```go
	repoSyncer := workers.NewRepoSyncer(sourceRepoRepo, encryptor, map[string]vcs.Provider{
		model.SourceRepoProviderGitHub: vcsgithub.New(cfg.GitHubAPIURL, &http.Client{Timeout: 15 * time.Second}),
	}, log.Logger)
```

Directly after it:

```go
	// GitHub App (optional): installation tokens for repositories without
	// their own token, and installation reconciling on each refresh run.
	ghAppCfg, err := config.LoadGitHubApp(os.Getenv, os.ReadFile)
	if err != nil {
		log.Fatal().Err(err).Msg("invalid GitHub App configuration")
	}
	var ghAppService *service.GitHubAppService
	if ghAppCfg != nil {
		installationRepo := repository.NewGitHubInstallationRepository(db)
		appClient := ghapp.New(cfg.GitHubAPIURL, ghAppCfg.ClientID, ghAppCfg.Key, &http.Client{Timeout: 15 * time.Second})
		repoSyncer.SetGitHubApp(installationRepo, appClient)
		ghAppService = service.NewGitHubAppService(service.GitHubAppDeps{
			Installations: installationRepo,
			Repos:         sourceRepoRepo,
			Namespaces:    repository.NewNamespaceRepository(db),
			NSMembers:     repository.NewNamespaceMemberRepository(db),
			Client:        appClient,
			Slug:          ghAppCfg.Slug,
		})
		log.Info().Str("slug", ghAppCfg.Slug).Msg("GitHub App configured")
	}
```

Where `repoRefresh` is created:

```go
	repoRefresh := workers.NewRepoRefreshTask(repoSyncer, log.Logger)
	if ghAppService != nil {
		repoRefresh.SetReconciler(ghAppService)
	}
```

(`ghAppService` is a concrete pointer checked before the interface assignment, so the nil-interface trap does not apply.)

- [ ] **Step 3: Build and run the full API suite**

Run: `cd api && mise exec -- go build ./... && cd .. && make test-api`
Expected: build clean; `test-api` PASS with every package ≥ 80% (it prints coverage per package).

- [ ] **Step 4: Smoke-test the routes on a running dev stack (optional, own stack only)**

Only with this worktree's own `.env` (`docs/claude/worktree-dev-stack.md`). Start the API without App vars; as an admin:
`curl -s -H "Authorization: Bearer <admin token>" localhost:<API_PORT>/api/v1/admin/github-app`
Expected: `{"data":{"configured":false,"install_url":"","installations":[]}}`.

- [ ] **Step 5: Commit**

```bash
git add api/cmd/server/main.go api/cmd/worker/main.go
git commit -m "Wire the GitHub App into the API server and worker"
```

---

### Task 12: Record spec amendments

**Files:**
- Modify: `docs/superpowers/specs/2026-11-30-github-app-design.md` (append)

- [ ] **Step 1: Append**

```markdown
## Amendments (2026-11-30, during planning)

1. The App sentinels (`ErrInstallationGone`, `ErrInstallationSuspended`, `ErrAppAuth`) live in `api/internal/vcs`, not `vcs/github/app`, so the worker and the service match them without importing the client.
2. `auth` is set only on catalog and project-assignment responses. Work item repository responses (built by `WorkItemService`) omit it: the DTO field is `omitempty` and `AuthSource` stays empty there.
3. `SourceRepoService.namespaceFor`'s check moved to the package function `resolveNamespace`, which `GitHubAppService` shares.
4. The worker builds a `GitHubAppService` only when the App is configured, for `RepoRefreshTask.SetReconciler`; `RepoSyncer.SetGitHubApp` is likewise called only then.
5. `GET /namespaces/{slug}/github-installations` returns full `GitHubInstallation` objects (a superset of the fields §6 lists).
```

- [ ] **Step 2: Commit**

```bash
git add docs/superpowers/specs/2026-11-30-github-app-design.md
git commit -m "Record GitHub App spec amendments from planning"
```
