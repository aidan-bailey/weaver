---
status: draft
item: ADEVT-25
---

# Repository page with code viewer (ADEVT-25)

## Intent

A GitHub-style page for one repository, reached from a project's Repositories page.
You browse its files in a folder tree, open a file with syntax highlighting, and
switch between branches and tags. Everything is read from Weaver's own mirror
(ADEVT-24) through the code read API (ADEVT-26), never from GitHub.

The owner chose to make this page **the start of the repository details page**
(ADEVT-20, "a sophisticated repository details page, like one finds on GitHub").
The landing view is therefore the repo's home: a header with the repo's identity
and mirror state, the root file listing, and the README rendered below it.
ADEVT-20 later adds more sections (tabs) to the same page. This item builds the
"Code" part and a page shell that has room for them.

## Goals

- A repository page at a project-scoped URL, linked from the project's
  Repositories page.
- A header showing the repo name, a link out to its upstream, the mirror status
  badge, the last sync time, and the resolved commit (short SHA).
- A branch and tag switcher. It lists both from the mirror, with Branches and
  Tags tabs and a filter box.
- A collapsible folder tree on the left that loads each folder when it is
  expanded. The main pane shows either a folder listing or a file.
- A folder listing shows `README.md` (case-insensitive, also `README`,
  `readme.markdown`) rendered as markdown below it, at the root and in any
  subfolder.
- A file view with line numbers and syntax highlighting. Clicking a line number
  sets a `#L<n>` anchor, and loading a URL with `#L<n>` scrolls to that line and
  highlights it. Markdown files get a Preview/Code toggle, defaulting to Preview.
- Clear states for every limit and failure the API reports (see "States").
- URLs that capture the branch, the path and the line, so you can share a link.

## Non-goals

- Code search UI. The `search` endpoint exists, but search is left for ADEVT-20
  or a follow-up.
- Commit history, blame, diffs, the last commit per file, pull requests, issues
  (later ADEVT-20 tabs).
- Rendering images or other binary files. The API sends no content for binary
  files, and there is no raw-bytes endpoint. Adding one is out of scope.
- A "Sync now" button. Syncing stays on the namespace catalog for managers.
- Exposing tags through the MCP server's `list_repository_branches` tool. The
  field is additive, so the MCP tool keeps working unchanged.
- A command palette entry per repository. Repository pages are entity pages,
  like work items, not fixed navigation.
- Editing anything. The mirror is read-only.

## Anti-goals

- Reading from GitHub, even as a fallback. If the mirror isn't ready, the page
  says so.
- A page that loads the whole tree up front and breaks or stalls on large repos.
- A breaking change to the branches response. Existing fields keep their names
  and meaning.

## Constraints

- **API limits:** a tree response holds at most 10,000 entries (`truncated: true`
  past that). Files over 10 MiB are refused (`400 file_too_large`). File content
  is capped at 512 KiB (`truncated: true`, with `total_lines`, `start_line` and
  `end_line`). Binary files come back with `binary: true` and no `content`. The
  branch list is cut short past 4 MiB of output.
- **Access:** the read API answers 404 to anyone who may not read the repo. The
  page shows "not found" for a 404 and for a repo ID that isn't among the
  project's repositories.
- **Error keys** the API already sends, and that `en.json` already translates as
  `errors.<key>`: `repo_not_mirrored`, `mirror_not_ready`, `mirror_unavailable`,
  `mirror_busy`, `ref_not_found`, `path_not_found`, `invalid_ref`, `invalid_path`
  and `file_too_large`. Show them with `getLocalizedError`.
- **web rules** (`web/CLAUDE.md`):
  - Every string goes in `en.json` and all other locale files.
  - No native `title` tooltips.
  - Unit tests cover only pure modules, which must not import `@/api/client`.
  - UI flows are covered by E2E.
  - `npm run lint` passes.
- **Times:** the API sends UTC, and the frontend converts to the user's timezone.
- **Breaking-change rule** (root `CLAUDE.md`): additive response fields only.

## Approaches considered

1. **Sidebar tree + content pane, loading each folder on expand (chosen).**
   This is GitHub's current code view. Calling `tree?path=<dir>`
   (non-recursive) per expanded folder means the 10,000 cap applies to a single
   folder, not the repo. You keep your place while jumping between files. It
   costs more code than option 2: tree state, expanding to the current path on
   a deep link, and a responsive collapse.
2. **Folder listing pages only.** This is GitHub's classic view: each folder is
   a page, and you navigate with breadcrumbs. It is simpler, but switching
   between files in different folders means going back up. The owner chose 1.
3. **One recursive tree fetch, built client-side.** This is the simplest tree
   code, but it hits the 10,000-entry cap on real repos and loads everything up
   front. Rejected because it works against the anti-goal above.

**Tags.** The owner chose to list tags, which needs a small backend change (see
"Backend"). The alternative was branches only, with tags reachable only by
typing the URL.

## Design

### URLs and routing (my call)

All routes sit under the project route in `ProjectDetailPage.tsx`:

- `/projects/:key/repositories/:repoId`: the repo root at the default branch
- `/projects/:key/repositories/:repoId/tree/*`: a folder
- `/projects/:key/repositories/:repoId/blob/*`: a file

The ref goes in a query parameter, `?ref=<name>`, which is omitted for the
default branch. A line goes in the hash, `#L42`.

The ref is a query parameter, not a path segment as on GitHub, because branch
names can contain `/` (`feature/x`). A path segment would then be ambiguous
without matching against the ref list. The query parameter also mirrors the
API's own `ref` parameter.

The project's Repositories list (`ProjectRepositoriesPage.tsx`) links each repo
name to this page. The external GitHub icon stays as it is. `RepositorySummary`
gets an optional internal link target, so the catalog and settings views keep
their external link.

### Data

- **Repo metadata** (name, URL, mirror state) comes from the existing
  `useProjectRepos(projectKey)`, finding the repo by ID. That query already
  polls while a sync is pending, so the page leaves the "not ready" state on its
  own once the mirror finishes.
- **New API functions and hooks** call the read API: `getRepoBranches`,
  `getRepoTree(ref, path)` and `getRepoFile(ref, path)`. They go in a new
  `web/src/api/repoCode.ts` and `web/src/hooks/useRepoCode.ts`, keyed by
  repo ID, ref and path.
- **The current commit** shown in the header is the `commit` from the latest
  tree or file response, which is the resolved ref, not the mirror's head.

### Layout

```
┌ repo-name  ↗  [mirror ok] synced 5 min ago · a1b2c3d ───────────────┐
│ [⎇ main ▾]   weaver / api / internal / handler.go                    │
├──────────────┬───────────────────────────────────────────────────────┤
│ ▾ api        │  handler.go · 214 lines · 6.1 KB                      │
│   ▾ internal │   1  package handler                                  │
│     handler… │   2                                                   │
│ ▸ web        │   3  import (                                         │
│ README.md    │  …                                                    │
└──────────────┴───────────────────────────────────────────────────────┘
```

- **Header:** the repo name, an external link, `MirrorStatusBadge` (which
  already shows the status and the last sync time), and the short commit.
- **Toolbar:** the branch and tag switcher, then breadcrumbs. Each breadcrumb
  segment links to its folder at the current ref.
- **Sidebar tree:**
  - Folders sort before files, then by name, case-insensitively.
  - On a deep link, every ancestor of the current path is expanded and loaded.
  - The current file or folder is highlighted.
  - On a narrow screen (below `md`), the tree is hidden behind a toggle button
    and the main pane's folder listing is enough to navigate.
  - Submodule entries (`type: "commit"`) show as non-navigable rows.
  - Symlinks (if the API reports them) show as plain files.
- **Folder listing:** a `..` row, then the entries with their sizes. A README,
  if present, renders below the listing.
- **File view:** a header line with the line count and size, a copy button, a
  Preview/Code toggle for markdown, and the content. A `#L<n>` hash on a
  markdown file opens it in Code view, so the line can be shown (my call).
- **Width and navigation (my call):** the viewer uses the full content width,
  not the list page's `max-w-3xl`. The project sidebar's Repositories item stays
  active on every `repositories/*` sub-route.

### Branch and tag switcher

- **A dropdown button** shows the current ref. It opens a popover with a filter
  input and Branches and Tags tabs.
- **The default branch** is pinned first and marked "default".
- **Switching** keeps the current path. If the path doesn't exist on the new
  ref (`path_not_found`), the page shows that state with a link to the ref's
  root.
- **A cut-short list** (`truncated: true` from the API) gets a note at the
  bottom: "List cut short. Type a full name in the URL to open others."
- **A tag that shares a branch's name** can't be opened: the API resolves the
  branch first. This is accepted as rare and not handled (my call).

### Syntax highlighting (my call)

- **Use highlight.js**, imported as `highlight.js/lib/core`, registering a
  curated set of languages. A starting set: Go, TypeScript, JavaScript, JSON,
  YAML, Markdown, Bash/Shell, SQL, Python, Rust, CSS, HTML/XML, Dockerfile,
  Makefile, Nix, TOML/INI, Diff.
- **Highlighting is synchronous**, with the language chosen from the file's
  extension or exact name (`Dockerfile`, `Makefile`). There is no
  auto-detection, so files never get flagged with the wrong language.
- **Above about 200 KiB or 5,000 lines** the content renders plain, so a large
  file doesn't block the tab. The builder may tune the threshold.
- **Theme:** a light and a dark highlight.js theme, scoped so it follows the
  app's dark mode class. Use theme CSS or Tailwind-mapped token classes.
- **Why not Shiki:** it gives nicer output, but it is several MB of
  grammars and WASM, and it is asynchronous. **Why not Prism:** it is weaker
  for Go and Nix and less maintained.
- **Line rendering:** highlight once, then parse the highlight.js output into
  lines of tokens (text plus CSS class). React renders each token as a text
  node, so file content is never inserted as HTML (no
  `dangerouslySetInnerHTML`). The result is a two-column table (line number,
  code).

### Markdown rendering (README and `.md` preview)

- **Reuse** the existing `react-markdown` + `remark-gfm` setup and the shared
  `markdownComponents.tsx`.
- **Relative links** to other files resolve to viewer URLs at the current ref.
- **Relative images** can't be loaded (the API sends no binary content), so they
  render as their alt text.
- **Absolute links** open externally, as they do elsewhere in the app.
- **Raw HTML** in markdown is not rendered: no `rehype-raw`, the same as the
  rest of the app.
- **Mermaid** diagrams in repository markdown render as code, because repo
  content is untrusted and the app's Mermaid component inserts SVG as raw HTML.

### States

| Condition | What the page shows |
|---|---|
| Repo not among the project's repos, or the API returns 404 | A "repository not found" panel with a link back to Repositories |
| `repo_not_mirrored`, mirror status `none` | An explanation that the repo isn't mirrored yet; it mirrors once a project links it |
| Mirror `pending` / `syncing`, or `mirror_not_ready` | "Mirroring in progress", the badge, and a spinner; the page updates when the poll sees `ok` |
| Mirror `error` | The translated mirror error and the last successful sync, if any. If an old mirror exists, its content still loads; a not-ready error falls back to this panel |
| `mirror_unavailable` (mirroring off on this install) | The translated error |
| `mirror_busy` (503) | The translated error and a Retry button |
| `ref_not_found` | The error and a link to the default branch |
| `path_not_found` | The error and a link to the ref's root |
| Tree `truncated` | A note under the listing or tree node: only the first 10,000 entries are shown |
| File `binary` | "Binary file not shown" and the size |
| `file_too_large` | The translated error and the file size, if known from the tree entry |
| File `truncated` | A banner: "Showing lines 1–N of M (file content is capped at 512 KiB)" |
| Empty repo (no commits), detected by an empty branch list (my call) | "This repository is empty" |
| Empty folder, or an empty root at a ref (the fixture's tag `v1` is an empty commit) | "This folder is empty" (my call) |
| Empty file | "This file is empty" |

### Backend: tags on the branches response

- **Response shape:** `GET /api/v1/repositories/{id}/branches` gains, additively:
  - `tags: [{ "name": string, "commit": string }]`, sorted by name. `commit` is
    the commit the tag points at: an annotated tag is peeled with
    `%(*objectname)`, falling back to `%(objectname)` for a lightweight tag.
  - `truncated: bool`, true when the branch list or the tag list was cut short
    at its output cap.
- **Reader:** `gitmirror.Reader.Branches` (`api/internal/vcs/gitmirror/reader.go`)
  also lists `refs/tags` with the same 4 MiB cap and half-line trimming, and
  reports truncation. It may become a new method (for example `Refs`) that
  returns both lists. The builder chooses the exact signature; the
  `RepoCodeService` interface and handler follow it.
- **Service:** `service.RepoCodeBranches` gains `Tags` and `Truncated`.
- **No new route, no new parameter.** The MCP server and other clients ignore
  the new fields.
- **Tests:**
  - A reader test against a real temporary bare repo, covering a lightweight
    tag, an annotated tag peeled to its commit, and truncation.
  - A service test.
  - A handler test that asserts the JSON shape through the chi route.

### Tests

- **Vitest (pure modules, no `@/api/client` import):**
  - picking a language from a file name
  - splitting highlighted HTML into lines with balanced spans
  - building viewer URLs (path + ref + line) and parsing them back
  - breadcrumb segments
  - tree entry sorting
  - resolving relative markdown links
  - picking the README in a listing
- **Go:** the backend tests above.
- **E2E** (`test/e2e/tests/projects/`), against the existing GitHub-stub fixture
  built by `test/e2e/fixtures/git/make-fixture.sh`:
  - Today the fixture has branches `main` and `feature`, tag `v1`, and
    `README.md` only on `main`.
  - Extend the fixture on `main` with a nested source file, for example
    `src/hello.go`. Then check that `repo-code.spec.ts`'s assertions still hold.
  - The spec opens the project's Repositories page and clicks into the repo. It
    sees the rendered README, then expands `src` in the tree and opens
    `hello.go`.
  - It asserts that highlighted token spans exist and that line anchors work
    (`#L1`).
  - It switches to `feature` (no README, no `src`), then to tag `v1`.
  - It opens a path missing on the current ref and sees `path_not_found`.
  - The not-yet-mirrored state isn't E2E-tested: the stub mirrors within
    seconds, so the pending window can't be caught reliably.

### Docs

- `docs/ARCHITECTURE.md`: add one line on the viewer page and the tags field
  where the read API is described.
- `RELEASE_NOTES.md`: add an entry.

## Left to the builder

- Component breakdown and file names under `web/src/components/repositories/`
  (for example a `code/` subfolder) and the page file name.
- The exact highlight.js language list and the plain-render threshold.
- The reader method's signature for tags.
- The visual styling details, within the existing Tailwind patterns.
- Whether `RepositorySummary` takes an `href` prop or the list page wraps the
  name itself.
