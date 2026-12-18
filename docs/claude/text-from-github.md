# Text from GitHub: issues and CI

**Symptom:** a GitHub issue or a CI run, shown in Weaver, makes a request with the reader's login, loads an image from a host the issue's author picked, or runs script. Nothing on the page looks wrong.

**Cause:** the text is written by third parties: on a public repository, by anyone. An issue's title, body, comments and labels, a commit's author, a run's title (a commit message or a pull request's title), a branch name, job and step names and every line of a log are theirs to choose. The shared Markdown components (`markdownComponents`, `getMarkdownComponents` in `web/src/components/ui/markdownComponents.tsx`) are built for Weaver's own text: they fetch any `/api/v1/…` image or link with the reader's login token, and render `mermaid` blocks.

**Rule:** draw an issue's body and comments only through `IssueMarkdown` (`web/src/components/issues/IssueMarkdown.tsx`), and every other string from GitHub as a plain React text child: no Markdown, no HTML, no link made from its content.

## Where it applies

- **Issues** (`web/src/pages/GitHubIssuePage.tsx`, `web/src/pages/GitHubIssuesPage.tsx`, `web/src/components/issues/`): the body and comments go through `IssueMarkdown`, which allows no raw HTML, sends links through `safeLinkHref` and images through `safeImageSrc` (`web/src/utils/githubIssues.ts`) with `referrerPolicy="no-referrer"`. The title, labels and logins are text.
- **CI** (`web/src/components/ci/`): a run's name and title, the branch, the commit, the actor's login, job and step names and the log excerpt are text. The excerpt is one `<pre>` with the excerpt as its only child, `whitespace-pre-wrap break-words`; a URL in a log line stays text. The actor's avatar loads only when `safeImageSrc` accepts it (an absolute `https` URL), with `referrerPolicy="no-referrer"` (`CIActor` in `web/src/components/ci/CIBits.tsx`). "Open on GitHub" takes the run's or job's `html_url` through `safeLinkHref`, with `rel="noopener noreferrer"`.

- **Pull requests** (`web/src/components/pullRequests/PullRequestGitHubNotice.tsx`, `web/src/components/pullRequests/PullRequestHeader.tsx`): a failed GitHub step's `github.detail` is GitHub's own words and is a plain text child after the localized error (`githubFailureText` in `web/src/utils/pullRequests.ts` decides where it goes); the link to the pull request on GitHub takes `github.url` through `safeLinkHref`, with `rel="noopener noreferrer"`, and its text is Weaver's (`pullRequests.github.link`), never GitHub's.

## Traps

- **`Avatar` (`web/src/components/ui/Avatar.tsx`) sends a referrer.** It is built for Weaver's own users; a GitHub avatar drawn through it tells GitHub's image host which Weaver page the reader is on. The CI pages draw their own `<img>` for that reason.
- **A string interpolated into `t()` is still text** (`escapeValue` is off in `web/src/i18n/index.ts` because React escapes children), but a `<Trans>` component map would turn tags inside a GitHub string into elements. Never pass GitHub text through `<Trans>`.
- **Linkifying a log** (turning `https://…` in a line into an anchor) makes a link from a stranger's content. Keep it text, and let the reader copy it.

## What the gates won't tell you

Lint, typecheck and Vitest pass whatever a component does with the string: Vitest has no DOM. `issue text can't use the reader's login or run script` in `test/e2e/tests/projects/github-issues-page.spec.ts` covers the issue page. `CI text can't run script or draw HTML` in `test/e2e/tests/projects/github-ci-page.spec.ts` covers the CI list and the run page: the GitHub stub's run title carries `<b>` and `<script>`, and its failed job's log an `<img onerror>`, and the test checks that none ran or became an element. It covers the run's title and the log excerpt only: a component that draws another field (a branch, a job or step name, the actor) as HTML passes it, and so does a new place that shows GitHub text.
