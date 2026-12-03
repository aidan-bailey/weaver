# Repository Page and Code Viewer Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A GitHub-style repository page under a project. It has a lazily
loaded folder tree, a highlighted file view and a branch/tag switcher, all read
from Weaver's mirror. It is the start of the ADEVT-20 repository details page.

**Architecture:**
- **Backend:** the existing `GET /api/v1/repositories/{id}/branches` also
  returns `tags` and `truncated`. The change is additive.
- **Route:** the frontend adds `projects/:projectKey/repositories/:repoId/*`.
- **Helpers:** pure, unit-tested helpers handle URLs, paths and highlighting.
  Highlighting yields tokens that React renders as text. No raw HTML is ever
  inserted.
- **Data and UI:** TanStack Query hooks read the API, and the components live
  under `web/src/components/repositories/code/`.
- **URL state:** the ref lives in `?ref=` and the line in `#L<n>`.

**Tech Stack:** Go (chi, git CLI via `gitmirror.Reader`), React 19, TanStack Query 5, react-router 7, i18next, Tailwind 4, highlight.js 11.12.0 (new), react-markdown + remark-gfm (existing), Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-03-repo-code-viewer-design.md`. Read it alongside this plan.

## Global Constraints

- **Commits:** start each message with `[ADEVT-25]`. Never add a
  `Co-Authored-By` trailer: `.githooks/commit-msg` rejects it. Stage by path,
  never with `git add -A`, `git add .` or `commit -a`.
- **Toolchain:** mise is absent on this machine, so use `nix develop -c <cmd>`.
  Run heavy work through `loom job run -d "<what>" -- <cmd>` (with Bash
  `run_in_background`) or through `loom job submit`. Heavy work means go test,
  npm lint, typecheck, vitest and builds.
- **API changes are additive only.** The existing fields of the branches
  response keep their names and meaning.
- **Locales:** every UI string goes in `web/src/i18n/en.json` *and* the other
  eight locales (`ar de es fr ja ko pt zh`). Each needs a real translation,
  with `{{var}}` placeholders kept. Enforced by the `i18n completeness` suite.
- **Errors:** every API error key the spec lists already has a translated
  `errors.<key>`. Show errors with `getLocalizedError(err, t, fallback)`.
- **UI patterns:**
  - No native `title` tooltips: use the `group/<name>` span pattern or
    `@/components/ui/Tooltip`.
  - No `window.confirm`.
  - No `dangerouslySetInnerHTML` anywhere in the viewer.
- **Unit-test imports:** a module that a unit test imports must not import
  `@/api/client`, directly or transitively.
  `web/src/components/ui/markdownComponents.tsx` imports it, so the pure
  helpers must not import that file.
- **Lint:** `npm run lint` in `web/` passes. To turn a rule off, edit
  `web/eslint.config.js` with the reason beside the change. Never scatter
  `eslint-disable` comments.
- **Times:** the API sends UTC. Display with `toLocaleString()` or
  `formatRelativeTime` from `web/src/utils/duration.ts`, as
  `MirrorStatusBadge` does.
- **Limits** (from the spec):
  - a tree response holds at most 10,000 entries
  - files over 10 MiB are refused with `file_too_large`
  - content is capped at 512 KiB, flagged `truncated`
  - binary files come back as `binary: true` with no `content`
  - the branch and tag lists are each cut at 4 MiB
- **Highlighting:**
  - Files above `200 * 1024` bytes or `5000` lines render plain.
  - The language comes from the file name only. There is no auto-detection.
- **Markdown:** no `rehype-raw`, so raw HTML in markdown is not rendered.

## Review Focus

1. **A file containing HTML or script** (`<img src=x onerror=…>`) must render
   as visible text, never as markup, in every highlight mode. This holds by
   construction: tokens become React text nodes. Task 2's
   `highlightTokens keeps markup as text` pins it.
2. **A branch name with `/` or `#`** (`feature/x`, `fix#1`) must round-trip
   through the URL and reach the API unchanged. Task 2's
   `repoViewerPath encodes refs and path segments` pins it.
3. **A file or folder name with spaces, `%`, `?`, `#` or unicode** must open
   and link correctly. Task 2's `repoViewerPath encodes refs and path segments`
   pins it.
4. **A README link that climbs above the root or is absolute** (`../../x`,
   `https://`, `mailto:`, `//host`) must not produce a broken viewer URL.
   Absolute links open externally, and climbing stops at the root. Task 2's
   `resolveRepoLink handles absolute, anchor, rooted and climbing links` pins
   it.
5. **A `blob/` URL that names a folder, or a `tree/` URL that names a file**
   (for example from a README link) redirects to the right view instead of
   showing "not found". Task 7 step 2's E2E test
   `README link to a folder opens the folder` pins it.

---

### Task 1: Tags and truncation on the branches response

**Files:**
- Modify: `api/internal/model/repo_code.go` (add `CodeRefList`)
- Modify: `api/internal/vcs/gitmirror/reader.go:148-185` (replace `Branches`
  with `Refs`)
- Modify: `api/internal/vcs/gitmirror/reader_test.go:76-136` (rename the
  `TestReader_Branches*` tests to `TestReader_Refs*`)
- Modify: `api/internal/service/repo_code.go:38-104` (the `RepoCodeReader`
  interface, `RepoCodeBranches` and `Branches`)
- Modify: `api/internal/service/repo_code_test.go` (the `rcReader` fake at
  line 74, and `TestRepoCode_BranchesResult`)
- Modify: `api/internal/handler/repo_code.go` (`repoCodeBranchesResponse` and
  `Branches`)
- Modify: `api/internal/handler/repo_code_test.go:162-198`
- Modify: `docs/ARCHITECTURE.md` (one line where the code read API is
  described: the branches response also lists tags and reports truncation)

**Interfaces:**
- Produces (for Task 6) the response of
  `GET /api/v1/repositories/{id}/branches`:
  `{ default_branch, branches: [{name, commit}], tags: [{name, commit}], truncated: bool, synced_at }`.
  `tags` is always an array, never null. A tag's `commit` is the peeled commit.

- [ ] **Step 1: Write the failing reader tests** in `reader_test.go`.
  - Rename the three `TestReader_Branches*` tests to `TestReader_Refs*` and
    call `r.Refs(ctx, id)`, which returns `model.CodeRefList`. Assert on
    `.Branches` and `.DefaultBranch` exactly as today.
  - Add `TestReader_Refs_Tags`. It starts from `newMirror(t)`, whose fixture
    already has the lightweight tag `v1`. In the bare mirror dir, run
    `gitT(t, dir, "tag", "-a", "v2", "-m", "annotated", "refs/heads/feature")`.
    Then assert:
    - the tag names equal `[]string{"v1", "v2"}`, sorted
    - each tag's `Commit == revParse(t, root, id, "refs/tags/<name>^{commit}")`,
      which proves `v2` is peeled rather than reporting the tag object's SHA
    - `Truncated == false`
  - Extend `TestReader_Refs_EmptyMirror` to assert `len(refs.Tags) == 0` and
    `refs.Tags != nil`.
  - In `TestReader_Refs_TagWithBranchName` (the existing test, renamed),
    assert that a tag named `main` appears in `.Tags` with the name `main`,
    and that `.Branches[1].Name == "main"`.
- [ ] **Step 2: Run them and see them fail**
  Run: `loom job run -d "gitmirror refs tests" -- nix develop -c sh -c 'cd api && go test ./internal/vcs/gitmirror/ -run TestReader_Refs -race'`
  Expected: FAIL to compile, because `r.Refs` and `model.CodeRefList` are
  undefined.
- [ ] **Step 3: Implement.** Add this to `model/repo_code.go`:
  ```go
  // CodeRefList is a mirror's branches and tags, sorted by name, and its
  // default branch. Truncated is set when either list hit its output cap.
  type CodeRefList struct {
      DefaultBranch string
      Branches      []CodeBranch
      Tags          []CodeBranch
      Truncated     bool
  }
  ```
  In `reader.go`:
  - Replace `Branches` with
    `func (r *Reader) Refs(ctx context.Context, repoID uuid.UUID) (model.CodeRefList, error)`.
  - Factor the existing listing loop into
    `listRefs(ctx, dir, prefix, format string) ([]model.CodeBranch, bool, error)`.
    Keep today's 4 MiB cap, half-line trim, `validCommit` check and sort by
    name.
  - **Branches** keep the current format on `refs/heads`.
  - **Tags** use
    `--format=%(refname:lstrip=2)%00%(objectname)%00%(*objectname)` on
    `refs/tags`. A tag's commit is the third field when it is non-empty, and
    the second otherwise.
  - **`Truncated`** is the OR of both lists' cut flags.
  - **Default branch:** still from `r.defaultBranch`.
  - Initialize both slices non-nil.
- [ ] **Step 4: Run the reader tests and see them pass** (the step 2 command).
  Expected: PASS.
- [ ] **Step 5: Service.** In `service/repo_code.go`:
  - The `RepoCodeReader` method becomes
    `Refs(ctx context.Context, repoID uuid.UUID) (model.CodeRefList, error)`.
  - `RepoCodeBranches` gains `Tags []model.CodeBranch` and `Truncated bool`,
    and `Branches` copies them.

  Then the tests:
  - Update the `rcReader` fake: rename it to `Refs`, have it return one tag
    `{Name: "v1", Commit: "t1"}`, and echo a `truncated` field.
  - Extend `TestRepoCode_BranchesResult` to assert `got.Tags` is `v1` and
    that `got.Truncated` matches the fake.
  - Check the wiring compiles:
    `grep -rn "RepoCodeReader\|NewRepoCodeService" api/cmd api/internal`.
- [ ] **Step 6: Handler.**
  - Add `Tags []repoCodeBranchJSON \`json:"tags"\`` and
    `Truncated bool \`json:"truncated"\`` to `repoCodeBranchesResponse`.
  - Build `tags` with `make(..., 0, n)` so it serializes as `[]`.
  - Update `TestRepoCodeHandler_Branches`. The fake carries
    `Tags: []model.CodeBranch{{Name: "v1", Commit: "t1"}}` and
    `Truncated: true`. Assert:
    - `len(data) == 5`
    - `data["truncated"] == true`
    - `data["tags"][0]` is `{name: v1, commit: t1}`
  - Extend `TestRepoCodeHandler_Branches_EmptyIsArray` to assert
    `data["tags"]` is `[]any{}` and `data["truncated"] == false`.
- [ ] **Step 7: Run the touched packages and see them pass**
  Run: `loom job run -d "repo code go tests" -- nix develop -c sh -c 'cd api && go vet ./... && go test ./internal/vcs/gitmirror/ ./internal/service/ ./internal/handler/ -race'`
  Expected: PASS.
- [ ] **Step 8: Add the ARCHITECTURE line and commit**
  ```bash
  git add api/internal/model/repo_code.go api/internal/vcs/gitmirror/reader.go api/internal/vcs/gitmirror/reader_test.go api/internal/service/repo_code.go api/internal/service/repo_code_test.go api/internal/handler/repo_code.go api/internal/handler/repo_code_test.go docs/ARCHITECTURE.md
  git commit -m "[ADEVT-25] List tags and report truncation on the branches response"
  ```

---

### Task 2: Pure helpers for viewer URLs, paths, links and highlight tokens

**Files:**
- Modify: `web/package.json`, `web/package-lock.json` (add `"highlight.js": "11.12.0"`, pinned exactly like the other deps)
- Create: `web/src/utils/repoCode.ts`, `web/src/utils/repoCode.test.ts`
- Create: `web/src/utils/highlight.ts`, `web/src/utils/highlight.test.ts`
- Modify: `web/src/index.css` (token colours, light and dark)

**Interfaces:**
- Produces, from `web/src/utils/repoCode.ts`. The file is client-free;
  `RepoTreeEntry` is declared here, and Task 3's API module re-exports it.
  ```ts
  export type RepoEntryType = 'file' | 'dir' | 'symlink' | 'submodule'
  export interface RepoTreeEntry { path: string; type: RepoEntryType; size?: number }
  export type ViewerMode = 'tree' | 'blob'
  export function repoViewerPath(base: string, mode: ViewerMode, path: string, ref?: string | null, line?: number | null): string
  export function parseViewerSplat(splat: string): { mode: ViewerMode; path: string } | null
  export function parseLineHash(hash: string): number | null
  export function breadcrumbs(path: string): { name: string; path: string }[]
  export function entryName(path: string): string
  export function parentPath(path: string): string
  export function ancestorPaths(path: string): string[]
  export function sortEntries(entries: RepoTreeEntry[]): RepoTreeEntry[]
  export function findReadme(entries: RepoTreeEntry[]): RepoTreeEntry | undefined
  export function isMarkdownPath(path: string): boolean
  export type RepoLink = { kind: 'external'; href: string } | { kind: 'anchor'; href: string } | { kind: 'repo'; path: string; line: number | null }
  export function resolveRepoLink(href: string, fromDir: string): RepoLink
  ```
- Produces, from `web/src/utils/highlight.ts`. It imports only
  `highlight.js/lib/core` and its language modules.
  ```ts
  export const HIGHLIGHT_MAX_BYTES = 200 * 1024
  export const HIGHLIGHT_MAX_LINES = 5000
  /** A run of text; className is the space-joined hljs classes of every enclosing span, '' for plain. */
  export interface HlToken { text: string; className: string }
  export function languageForPath(path: string): string | null
  export function parseHighlightedHtml(html: string): HlToken[][]
  /** One token array per line; plain (one token, className '') above the limits or with no registered language. */
  export function highlightTokens(content: string, language: string | null): HlToken[][]
  ```

Behaviour the tests pin:
- **`repoViewerPath`:**
  - `('/p/ADEVT/repositories/R', 'tree', '')` returns
    `'/p/ADEVT/repositories/R'`; the root folder has no `/tree` segment.
  - `('/b', 'blob', 'src/a b%.go', 'feature/x', 7)` returns
    `'/b/blob/src/a%20b%25.go?ref=feature%2Fx#L7'`.
  - Each path segment goes through `encodeURIComponent` and the segments are
    joined with `/`.
  - A null, undefined or `''` ref omits `?ref`.
  - A `'#'` in a name becomes `%23`.
- **`parseViewerSplat`:**
  - Returns `{mode:'tree', path:''}` for `''`, `{mode:'tree', path:'src/x'}`
    for `'tree/src/x'`, and `{mode:'blob', path:'a.go'}` for `'blob/a.go'`.
  - Returns `null` for `'blob'` and `'blob/'`, since a blob needs a path, and
    for `'nonsense/x'`.
  - Its input is already decoded by react-router, and it strips one trailing
    `/`.
- **`parseLineHash`:** `'#L42'` returns `42`. `''`, `'#L0'`, `'#Lx'` and
  `'#foo'` return `null`.
- **`breadcrumbs`:** `breadcrumbs('a/b/c')` returns
  `[{name:'a',path:'a'},{name:'b',path:'a/b'},{name:'c',path:'a/b/c'}]`, and
  `''` returns `[]`.
- **`ancestorPaths`:** `ancestorPaths('a/b/c.go')` returns
  `['', 'a', 'a/b']`.
- **`sortEntries`:** directories first, then everything else. Each group is
  ordered by `entryName` using
  `localeCompare(…, undefined, {sensitivity: 'base'})`. So `['b.go', 'A'(dir),
  'a.go', 'z'(dir)]` sorts to `[A, z, a.go, b.go]`.
- **`findReadme`:**
  - It considers only `file` and `symlink` entries whose name matches
    `/^readme(\.(md|markdown))?$/i`. A directory named `README` is ignored.
  - It prefers `.md`, then `.markdown`, then the bare name, so
    `[README, readme.md]` gives `readme.md`.
- **`isMarkdownPath`:** true for `.md` and `.markdown`, case-insensitive.
- **`resolveRepoLink(href, fromDir)`:**
  - `https://x`, `mailto:a@b` and `//host/x` give `{kind:'external', href}`.
  - `#section` gives `{kind:'anchor', href}`.
  - Relative links resolve against `fromDir`:
    - `docs/a.md` from `'src'` gives `{kind:'repo', path:'src/docs/a.md', line:null}`.
    - `./a.md#L3` from `''` gives `{kind:'repo', path:'a.md', line:3}`.
  - A leading `/` is the repo root: `/top.md` from `'deep/er'` gives
    `{kind:'repo', path:'top.md', line:null}`.
  - Climbing stops at the root: `../../../x` from `'a'` gives
    `{kind:'repo', path:'x', line:null}`.
  - The query string is dropped, the path is percent-decoded (`a%20b.md`
    becomes `a b.md`), and a trailing `/` is dropped.
- **`languageForPath`:**
  - `'x/main.go'` gives `'go'`, `'a.TSX'` gives `'typescript'`,
    `'docker/Dockerfile.api'` gives `'dockerfile'`, `'Makefile'` gives
    `'makefile'`, `'flake.nix'` gives `'nix'`, `'Cargo.toml'` gives `'ini'`,
    and `'LICENSE'` gives `null`.
  - Register these languages:
    - go
    - typescript (`.ts .tsx .mts .cts`)
    - javascript (`.js .jsx .mjs .cjs`)
    - json
    - yaml (`.yml .yaml`)
    - markdown (`.md .markdown`)
    - bash (`.sh .bash .zsh`)
    - sql
    - python
    - rust
    - css
    - xml (`.html .htm .xml .svg`)
    - dockerfile (`Dockerfile`, `Dockerfile.*`, `*.dockerfile`)
    - makefile (`Makefile`, `GNUmakefile`, `*.mk`)
    - nix
    - ini (`.toml .ini .cfg`)
    - diff (`.diff .patch`)
  - Name matching is case-insensitive.
- **`parseHighlightedHtml`:**
  - `'<span class="hljs-comment">/* a\nb */</span>\nc &lt;d&gt; &amp;'` returns
    `[[{text:'/* a', className:'hljs-comment'}], [{text:'b */', className:'hljs-comment'}], [{text:'c <d> &', className:''}]]`.
    Entities are decoded into the token text.
  - Nested spans join their classes, outer first:
    `'<span class="hljs-a">x<span class="hljs-b">y</span></span>'` returns
    `[[{text:'x',className:'hljs-a'},{text:'y',className:'hljs-a hljs-b'}]]`.
  - A trailing newline adds no empty line.
- **`highlightTokens`:**
  - `('a\nb\n', null)` returns `[[{text:'a',className:''}],[{text:'b',className:''}]]`.
  - `('', null)` returns `[]`.
  - **`highlightTokens keeps markup as text`:** for
    `'<img src=x onerror=alert(1)>'`, with `null` and again with `'xml'`, the
    joined token text of line 0 equals the input exactly.
  - `('func a() {}\n', 'go')` returns one line where some token has
    `className` containing `'hljs-keyword'` and text `'func'`.
  - Content over `HIGHLIGHT_MAX_LINES` lines returns only `className: ''`
    tokens.
  - A language that isn't registered falls back to plain.

`parseHighlightedHtml` algorithm (the signature doesn't determine it):
- Scan the HTML left to right, keeping a stack of class strings.
- `<span class="X">` pushes `X`; `</span>` pops.
- Text runs between tags are entity-decoded and split on `\n`.
- Each piece becomes a token with `className = stack.join(' ')`.
- Each `\n` starts a new line, with the stack carried over.
- Drop empty-text tokens, but keep empty lines.
- hljs output contains only `<span class="…">`, `</span>` and the entities
  `&amp; &lt; &gt; &quot; &#x27;`, so no other tag handling is needed.

- [ ] **Step 1: Install highlight.js.** Run
  `cd web && nix develop -c npm install --save-exact highlight.js@11.12.0`.
  Expected: `"highlight.js": "11.12.0"` appears in `dependencies`, and the
  lockfile is updated.
- [ ] **Step 2: Write `repoCode.test.ts` and `highlight.test.ts`** with the
  cases above. Use Vitest `describe`/`it`/`expect`, in the style of
  `web/src/utils/sourceRepo.test.ts`. Include the named Review Focus tests
  under exactly these names:
  - `highlightTokens keeps markup as text`
  - `repoViewerPath encodes refs and path segments`
  - `resolveRepoLink handles absolute, anchor, rooted and climbing links`
- [ ] **Step 3: Run them and see them fail.**
  Run: `loom job run -d "vitest repoCode" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/repoCode.test.ts src/utils/highlight.test.ts'`
  Expected: FAIL (modules not found).
- [ ] **Step 4: Implement both modules.**
  - `highlight.ts` imports `hljs from 'highlight.js/lib/core'` and each
    language from `highlight.js/lib/languages/<name>`, registering each at
    module load.
  - It highlights with
    `hljs.highlight(content, { language, ignoreIllegals: true }).value`,
    then runs `parseHighlightedHtml`.
  - Plain mode splits the content on `\n`.
  - Measure size as `content.length`.
- [ ] **Step 5: Token colours.** Add `.hljs-*` colour rules to
  `web/src/index.css` for `keyword built_in type literal number string regexp comment doc meta title title.function_ attr attribute variable params symbol section name tag selector-* addition deletion`.
  - Give light and dark separate palettes. The dark one goes under
    `html:where(.dark)`, which follows the file's existing dark selector.
  - Use GitHub-like colours that meet contrast on `bg-white` and on
    `dark:bg-gray-900`.
- [ ] **Step 6: Run the tests (expect PASS), then lint and typecheck.**
  Run: `loom job run -d "web utils gate" -- nix develop -c sh -c 'cd web && npx vitest run src/utils && npm run lint && npm run typecheck'`
  Expected: all PASS.
- [ ] **Step 7: Commit**
  ```bash
  git add web/package.json web/package-lock.json web/src/utils/repoCode.ts web/src/utils/repoCode.test.ts web/src/utils/highlight.ts web/src/utils/highlight.test.ts web/src/index.css
  git commit -m "[ADEVT-25] Add viewer URL, path and highlighting helpers"
  ```

---

### Task 3: Data hooks, route and the page shell (header, states, root listing)

**Files:**
- Create: `web/src/api/repoCode.ts`, `web/src/hooks/useRepoCode.ts`
- Create: `web/src/pages/RepositoryPage.tsx`
- Create: `web/src/components/repositories/code/RepoHeader.tsx`, `RepoCodeState.tsx`, `FolderListing.tsx`
- Modify: `web/src/pages/ProjectDetailPage.tsx:96` (add the route)
- Modify: `web/src/pages/ProjectRepositoriesPage.tsx` (link the repo name to the page)
- Modify: `web/src/components/repositories/RepositorySummary.tsx` (an optional `to?: string` prop; when it is set, the name renders as a react-router `<Link>` instead of the external `<a>`)
- Modify: `web/src/i18n/*.json` (all nine)

**Interfaces:**
- Consumes: the Task 2 helpers in `repoCode.ts`, including `RepoTreeEntry`,
  and the Task 1 branches JSON.
- Produces, from `web/src/api/repoCode.ts`:
  ```ts
  export type { RepoEntryType, RepoTreeEntry } from '@/utils/repoCode'
  export interface RepoRef { name: string; commit: string }
  export interface RepoRefs { default_branch: string; branches: RepoRef[]; tags: RepoRef[]; truncated: boolean; synced_at: string | null }
  export interface RepoTree { ref: string; commit: string; path: string; entries: RepoTreeEntry[]; truncated: boolean; synced_at: string | null }
  export interface RepoFile { ref: string; commit: string; path: string; size: number; binary: boolean; content?: string; total_lines: number; start_line: number; end_line: number; truncated: boolean; synced_at: string | null }
  export function getRepoRefs(repoId: string): Promise<RepoRefs>                                         // GET /repositories/{id}/branches
  export function getRepoTree(repoId: string, ref: string | undefined, path: string): Promise<RepoTree>   // GET /repositories/{id}/tree
  export function getRepoFile(repoId: string, ref: string | undefined, path: string): Promise<RepoFile>   // GET /repositories/{id}/file
  ```
  The `api` client's baseURL is already `/api/v1`, and these routes take no
  namespace prefix. Omit empty `ref` and `path` params.
- Produces, from `web/src/hooks/useRepoCode.ts`:
  ```ts
  export const repoCodeKey: (repoId: string) => readonly unknown[]   // ['repoCode', repoId]
  export function useRepoRefs(repoId: string, enabled: boolean)
  export function useRepoTree(repoId: string, ref: string | undefined, path: string, enabled: boolean)
  export function useRepoFile(repoId: string, ref: string | undefined, path: string, enabled: boolean)
  ```
  - Query keys are `[...repoCodeKey(id), 'refs'|'tree'|'file', ref ?? '', path]`.
  - `retry` returns false on any 4xx and allows one retry otherwise.
  - `staleTime` is 60 s.
- Produces `RepoCodeState`, which every later task uses for failures:
  ```tsx
  export function RepoCodeState({ error, mirror, rootHref, defaultHref, onRetry }: { error?: unknown; mirror?: RepoMirror; rootHref?: string; defaultHref?: string; onRetry?: () => void })
  ```
  It maps the spec's States table. It reads the error key with `getErrorKey`
  and the HTTP status with axios `isAxiosError`.
  - **404 with no error key:** a "repository not found" panel linking back to
    the project's Repositories list.
  - **`repo_not_mirrored`, `mirror_not_ready`, `mirror_unavailable`:** the
    localized error.
  - **`mirror_busy`:** the localized error and a Retry button that calls
    `onRetry`.
  - **`ref_not_found`:** the localized error and a "Go to the default
    branch" link to `defaultHref`.
  - **`path_not_found`:** the localized error and a "Go to the repository
    root" link to `rootHref`.
  - **Mirror `pending` or `syncing`:** "Mirroring in progress", with
    `MirrorStatusBadge` and `Spinner`.
  - **Mirror `error`:** the translated mirror error and the last good sync.
- Produces `FolderListing`, which Task 5 extends with the README:
  ```tsx
  export function FolderListing({ tree, repoId, base, refParam }: { tree: RepoTree; repoId: string; base: string; refParam: string | undefined })
  ```
  - A `..` row appears when `tree.path !== ''`. Entries follow, ordered by
    `sortEntries`.
  - Directory rows link to `repoViewerPath(base, 'tree', e.path, refParam)`.
    File and symlink rows link to the `'blob'` path.
  - Submodule rows are plain text with a "submodule" badge.
  - Files show their size via `formatFileSize(size)` from `@/utils/fileSize`.
  - When `tree.truncated` is set, a note goes below the list:
    `repositories.code.treeTruncated`.
  - An empty folder shows `repositories.code.emptyFolder`.

**Page behaviour (`RepositoryPage`):**
- **Route:** add
  `<Route path="repositories/:repoId/*" element={<RepositoryPage />} />`
  beside the existing `repositories` route.
- **Base and URL parsing:**
  - `base = p(\`/projects/${projectKey}/repositories/${repoId}\`)`, from
    `useNamespacePath`.
  - Parse the splat with `parseViewerSplat`. A null result renders
    `<Navigate to={base} replace />`.
  - `refParam = searchParams.get('ref') || undefined`.
  - `line = parseLineHash(location.hash)`.
- **Finding the repo:** use `useProjectRepos(projectKey)` and find the entry
  with `id === repoId`. If it is missing once loading finishes, show the
  `RepoCodeState` not-found panel.
- **Readability:** the mirror is readable when `repo.mirror?.status` is
  `'ok'`, or is `'error'` with a non-null `last_synced_at`. Otherwise render
  `RepoCodeState` with `mirror` and fetch nothing.
- **Fetching:** when readable, call `useRepoRefs(repoId, true)`. In tree
  mode, also call `useRepoTree(repoId, refParam, path, true)`. A refs result
  with `branches.length === 0` shows `repositories.code.emptyRepo`.
- **Layout:**
  - The page spans the full width of the project content column (no
    `max-w-3xl`). `RepoHeader` sits on top and the main pane below it.
  - In tree mode the main pane is `FolderListing`.
  - Blob mode renders nothing beyond the header until Task 5.
- **`RepoHeader`** (`{ repo: SourceRepo; commit?: string }`) shows:
  - the repo name as an `h2`
  - an external link icon via `safeRepoHref`, with
    `aria-label={t('repositories.code.openUpstream', {name})}`
  - `MirrorStatusBadge`
  - the short commit, `commit.slice(0, 7)` in monospace, taken from the
    current tree or file response
- **Repositories list link:** `ProjectRepositoriesPage` passes
  `to={p(\`/projects/${projectKey}/repositories/${repo.id}\`)}` to
  `RepositorySummary`. Other callers don't change.

**i18n keys** (`repositories.code.*`):

| Key | English |
|---|---|
| `notFound` | Repository not found |
| `backToList` | Back to repositories |
| `notMirrored` | This repository isn't mirrored yet. It is mirrored once a project links it. |
| `mirroring` | Mirroring in progress. This page updates when the first sync finishes. |
| `retry` | Retry |
| `toDefaultBranch` | Go to the default branch |
| `toRoot` | Go to the repository root |
| `emptyRepo` | This repository is empty |
| `emptyFolder` | This folder is empty |
| `treeTruncated` | Only the first 10,000 entries are shown. |
| `submodule` | submodule |
| `parentDir` | Parent folder |
| `openUpstream` | Open {{name}} upstream |

Write real translations for the other eight locales.

- [ ] **Step 1: Write the code.** Write `api/repoCode.ts`,
  `hooks/useRepoCode.ts` and the three components. Then wire up the route, the
  list link and the `RepositorySummary` `to` prop.
- [ ] **Step 2: Add the i18n keys** to all nine locales.
- [ ] **Step 3: Gate**
  Run: `loom job run -d "web gate" -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`
  Expected: PASS, including `i18n completeness`.
- [ ] **Step 4: Commit**
  ```bash
  git add web/src/api/repoCode.ts web/src/hooks/useRepoCode.ts web/src/pages/RepositoryPage.tsx web/src/components/repositories/code/RepoHeader.tsx web/src/components/repositories/code/RepoCodeState.tsx web/src/components/repositories/code/FolderListing.tsx web/src/pages/ProjectDetailPage.tsx web/src/pages/ProjectRepositoriesPage.tsx web/src/components/repositories/RepositorySummary.tsx web/src/i18n/*.json
  git commit -m "[ADEVT-25] Add the repository page with mirror states and folder listing"
  ```

---

### Task 4: Sidebar tree, breadcrumbs and wrong-mode redirects

**Files:**
- Create: `web/src/components/repositories/code/RepoTreeSidebar.tsx`, `RepoBreadcrumbs.tsx`
- Modify: `web/src/pages/RepositoryPage.tsx`
- Modify: `web/src/i18n/*.json`

**Interfaces:**
- Consumes `useRepoTree`, `sortEntries`, `ancestorPaths`, `entryName`,
  `breadcrumbs`, `repoViewerPath` and `RepoCodeState` from Tasks 2 and 3.
- Produces:
  ```tsx
  export function RepoTreeSidebar({ repoId, base, refParam, currentPath, mode }: { repoId: string; base: string; refParam: string | undefined; currentPath: string; mode: ViewerMode })
  export function RepoBreadcrumbs({ repoName, base, refParam, path }: { repoName: string; base: string; refParam: string | undefined; path: string })
  ```

**Behaviour:**
- **Expansion state:** `RepoTreeSidebar` keeps a `Set<string>` of expanded
  folder paths.
  - It is seeded with `ancestorPaths(currentPath)`, plus `currentPath`
    itself in tree mode, so a deep link opens down to the item.
  - When `currentPath` or `refParam` changes, it re-seeds, adding paths to
    the set rather than collapsing what the user opened.
  - The root `''` is always loaded.
- **Lazy loading:** each expanded folder renders a `TreeNode` that calls
  `useRepoTree(repoId, refParam, path, true)`. This is what makes the tree
  load one folder at a time, and the query cache is shared with the main
  pane.
- **Rows:**
  - Folder rows have a chevron button that toggles expansion. Clicking the
    folder's name navigates to its tree URL and expands it.
  - File rows link to their blob URL.
  - The row whose path equals `currentPath` gets `aria-current="page"` and a
    highlight.
  - Rows are indented by depth.
  - A folder that is loading shows a small spinner row.
  - A truncated folder ends with the `treeTruncated` note in small text.
  - A folder that fails to load shows its `getLocalizedError` text inline,
    and the rest of the tree stays usable.
- **Responsive:**
  - At `md` and up, the tree is a fixed-width column (about `w-64`) to the
    left of the main pane, scrolling independently.
  - Below `md` it is hidden. A toolbar button (`showTree` / `hideTree`)
    toggles it above the main pane.
- **`RepoBreadcrumbs`:**
  - The repo name links to the root at the current ref.
  - Each segment from `breadcrumbs(path)` links to its folder.
  - The last segment is plain text.
- **Wrong-mode redirects:** put both halves in a hook,
  `useWrongModeRedirect(repoId, refParam, mode, path, error)` inside
  `RepositoryPage.tsx`. It returns a target URL or `null`, and the page
  renders `<Navigate replace>` to it.
  - **Tree mode:** if the tree for `path` succeeds with exactly one entry
    whose `path === requested` and whose type isn't `dir`, the target is that
    entry's blob URL.
  - **Blob mode:** when the file read fails with `path_not_found`, query the
    tree for `path`, enabled only in that case. If it succeeds and no entry
    has `path === requested`, the target is the tree URL. Task 5 passes the
    file error in.
  - When neither applies, return `null`, and the page shows `RepoCodeState`
    with the original error.

**i18n keys:**

| Key | English | Note |
|---|---|---|
| `repositories.code.showTree` | Show files | |
| `repositories.code.hideTree` | Hide files | |
| `repositories.code.fileTree` | Files | the sidebar's `aria-label` |

- [ ] **Step 1: Implement the components.** Write both components, the
  tree-mode half of `useWrongModeRedirect`, and the blob-mode branch (its
  error stays `undefined` until Task 5). Wire them into the page:
  - the toolbar row holds the breadcrumbs; Task 6 adds the switcher slot
  - the sidebar sits left of the main pane
- [ ] **Step 2: Add the i18n keys** to all nine locales.
- [ ] **Step 3: Gate** (the Task 3 command). Expected: PASS.
- [ ] **Step 4: Commit**
  ```bash
  git add web/src/components/repositories/code/RepoTreeSidebar.tsx web/src/components/repositories/code/RepoBreadcrumbs.tsx web/src/pages/RepositoryPage.tsx web/src/i18n/*.json
  git commit -m "[ADEVT-25] Add the lazy folder tree and breadcrumbs"
  ```

---

### Task 5: File view, line anchors, markdown preview and READMEs

**Files:**
- Create: `web/src/components/repositories/code/FileView.tsx`, `CodeLines.tsx`, `RepoMarkdown.tsx`
- Modify: `web/src/components/repositories/code/FolderListing.tsx` (the README below the listing)
- Modify: `web/src/pages/RepositoryPage.tsx` (blob mode, and passing the file error to `useWrongModeRedirect`)
- Modify: `web/src/i18n/*.json`

**Interfaces:**
- Consumes `useRepoFile`, `highlightTokens`, `HlToken`, `languageForPath`,
  `isMarkdownPath`, `findReadme`, `resolveRepoLink`, `repoViewerPath`,
  `entryName`, `RepoCodeState`, `CopyButton` (`@/components/ui/CopyButton`)
  and `formatFileSize`.
- Produces:
  ```tsx
  export function CodeLines({ lines, startLine, selectedLine, onSelectLine }: { lines: HlToken[][]; startLine: number; selectedLine: number | null; onSelectLine?: (n: number) => void })
  export function RepoMarkdown({ content, dir, base, refParam }: { content: string; dir: string; base: string; refParam: string | undefined })
  export function FileView({ repoId, base, refParam, path, line, onError }: { repoId: string; base: string; refParam: string | undefined; path: string; line: number | null; onError?: (err: unknown) => void })
  ```

**Behaviour:**
- **`CodeLines`:**
  - **Rendering:**
    - A monospace `<table>`. Each row has a line-number cell and a code cell.
    - The code cell maps each token to
      `<span className={token.className}>{token.text}</span>`, or a bare text
      node when `className` is `''`. All file text becomes React text.
    - An empty line renders a single ` ` so its row keeps its height.
  - **Line numbers and selection:**
    - Every row has `id="L<n>"`.
    - The number cell is a button whose accessible name is the number. When
      `onSelectLine` is given, clicking it calls that function.
    - The row whose number equals `selectedLine` gets `aria-selected="true"`
      and a yellow highlight. It is scrolled into view once after the content
      renders (`scrollIntoView({ block: 'center' })`).
  - **Overflow:** long lines scroll horizontally inside the container and
    don't wrap.
- **`FileView`:** uses `useRepoFile(repoId, refParam, path, true)`.
  - **Header:**
    - `entryName(path)`
    - the line count, with `repositories.code.lines` plurals (`{{count}}`)
    - the size
    - a `CopyButton` with the content, hidden for binary files
    - for markdown files, a Preview/Code segmented toggle
  - **Markdown:** opens in Preview by default, or in Code when `line` is set.
  - **Line selection:** `onSelectLine(n)` calls
    `navigate({ search: location.search, hash: \`L${n}\` }, { replace: true })`.
  - **Special cases:**
    - **`binary`:** shows `repositories.code.binary` and the size.
    - **`total_lines === 0`:** shows `repositories.code.emptyFile`.
    - **`truncated`:** shows a yellow banner, `repositories.code.truncated`,
      with `start`, `end` and `total`.
    - **Above the limits** (`content.length > HIGHLIGHT_MAX_BYTES`, or more
      than `HIGHLIGHT_MAX_LINES` lines): a grey note,
      `repositories.code.plainLarge`.
  - **Code:** `CodeLines` gets the result of
    `highlightTokens(content, languageForPath(path))`, memoized on content
    and path, with `startLine = file.start_line || 1`.
  - **Errors:** an error goes to `onError` for the wrong-mode redirect, then
    renders as `RepoCodeState`. The "root" link goes to
    `repoViewerPath(base, 'tree', '', refParam)` and the "default" link to
    `base`. `file_too_large` shows `errors.file_too_large`.
- **`RepoMarkdown`:**
  - **Rendering:** `<ReactMarkdown remarkPlugins={[remarkGfm]}>` inside the
    same `prose prose-sm dark:prose-invert max-w-none` wrapper that
    `ProjectOverviewPage` uses.
  - **Links:** a custom `a` resolves `resolveRepoLink(href, dir)`:
    - `external`: `<a target="_blank" rel="noopener noreferrer">`
    - `anchor`: a plain `<a href>`
    - `repo`: a react-router `<Link>` to
      `repoViewerPath(base, 'blob', path, refParam, line)`. The wrong-mode
      redirect turns a folder link into its tree view.
  - **Images:** a custom `img` shows the alt text in an italic grey `<span>`
    when the src is relative, and a normal `<img>` when it is an absolute
    `https:` URL.
  - **Mermaid:** a custom `code` renderer handles `language-mermaid` with
    `Mermaid` from `@/components/ui/Mermaid`.
  - **No `markdownComponents.tsx`:** don't import it; its attachment
    handling doesn't apply here.
- **`FolderListing`:** when `findReadme(tree.entries)` finds a README:
  - Render a bordered panel below the list, headed by the README's file name.
  - Load its body with `useRepoFile(repoId, refParam, readme.path, true)`
    and render it through `RepoMarkdown` with `dir = tree.path`.
  - A bare `README` that isn't markdown renders through `CodeLines` with
    plain tokens.
  - A failure shows the localized error inside the panel only.
- **`RepositoryPage`:**
  - Blob mode renders `FileView`.
  - The header's commit comes from the response currently shown (tree or
    file). Lift it with a callback or read the query cache; the builder
    chooses.

**i18n keys** (`repositories.code.*`):

| Key | English |
|---|---|
| `lines_one` | {{count}} line |
| `lines_other` | {{count}} lines |
| `binary` | Binary file not shown |
| `emptyFile` | This file is empty |
| `truncated` | Showing lines {{start}}–{{end}} of {{total}}. File content is capped at 512 KiB. |
| `plainLarge` | Large file: shown without highlighting |
| `preview` | Preview |
| `code` | Code |
| `copy` | Copy file contents |

Plural keys follow each locale file's existing plural pattern.

- [ ] **Step 1: Implement the file view.** Write `CodeLines`, `RepoMarkdown`
  and `FileView`, the README panel, blob mode, and the redirect wiring.
- [ ] **Step 2: Add the i18n keys** to all nine locales.
- [ ] **Step 3: Gate** with the Task 3 command, then `grep -rn dangerouslySetInnerHTML web/src/components/repositories`.
  Expected: PASS, and the grep returns nothing.
- [ ] **Step 4: Commit**
  ```bash
  git add web/src/components/repositories/code/FileView.tsx web/src/components/repositories/code/CodeLines.tsx web/src/components/repositories/code/RepoMarkdown.tsx web/src/components/repositories/code/FolderListing.tsx web/src/pages/RepositoryPage.tsx web/src/i18n/*.json
  git commit -m "[ADEVT-25] Add the highlighted file view, line anchors and READMEs"
  ```

---

### Task 6: Branch and tag switcher

**Files:**
- Create: `web/src/components/repositories/code/RefSwitcher.tsx`
- Modify: `web/src/pages/RepositoryPage.tsx` (toolbar slot)
- Modify: `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `useRepoRefs` → `RepoRefs` (Task 3 types, from the Task 1 JSON),
  and `repoViewerPath`.
- Produces:
  ```tsx
  export function RefSwitcher({ refs, currentRef, onSelect }: { refs: RepoRefs; currentRef: string; onSelect: (ref: string) => void })
  ```

**Behaviour:**
- **Button:**
  - Shows `currentRef`, which is `refParam ?? refs.default_branch`.
  - Its icon is `GitBranch`, or `Tag` when `currentRef` is a tag name and
    not a branch name.
  - Carries `aria-haspopup="listbox"`, `aria-expanded`, and
    `aria-label={t('repositories.code.switchRef')}`.
- **Popover contents:**
  - A filter `<input>` with placeholder `repositories.code.findRef`,
    autofocused.
  - Tabs for `repositories.code.branches` and `repositories.code.tags`. The
    Tags tab opens first when the current ref is a tag.
  - The filter is a case-insensitive substring match.
- **Rows:**
  - The default branch is pinned first with a `repositories.code.default`
    badge.
  - The current ref shows a check icon.
  - If nothing matches, show `repositories.code.noRefs`.
  - When `refs.truncated` is set, show `repositories.code.refsTruncated` at
    the bottom.
- **Keyboard and closing:** Escape and an outside click close the popover.
  Enter picks the first filtered row.
- **The page's `onSelect(ref)`:**
  - Navigates to
    `repoViewerPath(base, mode, path, ref === refs.default_branch ? undefined : ref)`.
  - Keeps the mode and path, and drops the line hash.
  - If the path doesn't exist on the new ref, it shows up as
    `path_not_found`, which the Task 3 and Task 5 states already handle.
- **`ref_not_found`** (for example, a URL naming a deleted branch) shows
  `RepoCodeState` with the default-branch link.

**i18n keys** (`repositories.code.*`):

| Key | English |
|---|---|
| `switchRef` | Switch branch or tag |
| `findRef` | Find a branch or tag… |
| `branches` | Branches |
| `tags` | Tags |
| `default` | default |
| `noRefs` | Nothing to show |
| `refsTruncated` | List cut short. Type a full name in the URL to open others. |

- [ ] **Step 1: Implement `RefSwitcher`** and place it first in the toolbar
  row, before the breadcrumbs.
- [ ] **Step 2: Add the i18n keys** to all nine locales.
- [ ] **Step 3: Gate** (Task 3 command). Expected: PASS.
- [ ] **Step 4: Commit**
  ```bash
  git add web/src/components/repositories/code/RefSwitcher.tsx web/src/pages/RepositoryPage.tsx web/src/i18n/*.json
  git commit -m "[ADEVT-25] Add the branch and tag switcher"
  ```

---

### Task 7: E2E coverage, fixture, release notes

**Files:**
- Modify: `test/e2e/fixtures/git/make-fixture.sh`
- Modify: `test/e2e/tests/projects/repo-code.spec.ts`
- Create: `test/e2e/tests/projects/repo-viewer.spec.ts`
- Modify: `RELEASE_NOTES.md` (Unreleased → New Features)

**Interfaces:**
- Consumes:
  - the whole UI
  - `test`, `expect` and `getAdminToken` from `test/e2e/lib/fixtures`
    (fixtures `testUser`, `testProject`, `page`, `request`)
  - `api.createNamespaceRepository`, `api.assignProjectRepository` and
    `api.deleteNamespaceRepository` from `test/e2e/lib/api`
  - `repo-code.spec.ts` as the model for setup, the mirror `ok` poll and
    teardown

**Fixture change.** In `make-fixture.sh`, the second commit on `main` (the
one that adds README.md) gains these files:
- `src/hello.go`, exactly `package main\n\nfunc main() {}\n`
- `docs/guide.md`, exactly `# Guide\n`
- `README.md`, now `mirrored by Weaver\n\nSee [the source](src).\n`

**Effect on `repo-code.spec.ts`:**
- Only README.md contains "mirrored", so the search assertion (exactly 1
  match) still holds.
- Change the file assertion to the new README text.
- Update the comment above `test.describe` to list the new files.
- Add `expect(branchesBody.tags.map((t: { name: string }) => t.name)).toEqual(['v1'])`.

**Login.** Log in as `testUser` the way existing UI specs do. Check
`test/e2e/CLAUDE.md` for the page-auth fixture.

- [ ] **Step 1: Change the fixture and update `repo-code.spec.ts`.**
- [ ] **Step 2: Write `repo-viewer.spec.ts`.** Use one setup: a repo assigned
  to `testProject`, with the mirror polled until it is `ok`. Delete the repo
  in `finally`. The tests:
  1. **`opens from the Repositories list`:**
     - Go to the project's `/repositories` page and click the repo name.
     - Expect the URL to match `/repositories/<id>$`.
     - Expect a heading with the repo name.
     - Expect README text "mirrored by Weaver".
     - Expect listing rows `src` and `docs`.
  2. **`README link to a folder opens the folder`:**
     - Click "the source" in the README.
     - Expect the URL to end with `/tree/src`.
     - Expect a `hello.go` row (Review Focus 5).
  3. **`highlighted file with line anchors`:**
     - Expand `src` in the sidebar tree and click `hello.go`.
     - Expect the URL to end with `/blob/src/hello.go`.
     - Expect a `.hljs-keyword` with text `package`, and the text `3 lines`.
     - Click line-number button `3`.
     - Expect the URL hash `#L3` and `#L3` to have `aria-selected="true"`.
     - Reload and expect it still selected.
  4. **`switches branch and tag`:**
     - On the root, open the switcher and pick `feature`.
     - Expect `?ref=feature` and "This folder is empty". The `feature` branch
       is the empty first commit.
     - Open the switcher, go to the Tags tab and pick `v1`.
     - Expect `?ref=v1` and the empty-folder text.
     - Pick `main`.
     - Expect no `ref` param, and that `src` is listed.
  5. **`missing path on a ref`:**
     - Visit `…/blob/src/hello.go?ref=feature` directly.
     - Expect the text of `errors.path_not_found`, "That path was not found
       in this branch or tag". Copy the exact English from `en.json`.
     - Expect a "Go to the repository root" link whose href contains
       `ref=feature`.
  6. **`markdown preview and code`:**
     - Open `docs/guide.md`.
     - Expect an `h1` "Guide".
     - Click "Code".
     - Expect the table to contain `# Guide`.
- [ ] **Step 3: Run the two specs.** Read `docs/claude/e2e-dev-server.md`
  first and run the targeted specs as it says. If the dev stack can't serve
  the git fixture, run the full suite with
  `loom job submit -d "e2e full" -- make test-e2e`.
  Expected: `repo-code.spec.ts` and `repo-viewer.spec.ts` PASS.
- [ ] **Step 4: Release notes.** Add a bullet under `# Unreleased` →
  `## New Features`:
  > **Repository code viewer**: each repository on a project's Repositories
  > page now opens on its own page. The page browses the mirror's files in a
  > folder tree, highlights code, links to individual lines, renders READMEs
  > and markdown, and switches between branches and tags. The branches
  > endpoint (`GET /api/v1/repositories/{repoId}/branches`) also returns
  > `tags` and `truncated`.
- [ ] **Step 5: Final gate.**
  Run: `loom job run -d "make test" -- nix develop -c make test`
  Expected: PASS.
- [ ] **Step 6: Commit**
  ```bash
  git add test/e2e/fixtures/git/make-fixture.sh test/e2e/tests/projects/repo-code.spec.ts test/e2e/tests/projects/repo-viewer.spec.ts RELEASE_NOTES.md
  git commit -m "[ADEVT-25] Cover the repository viewer end to end"
  ```
