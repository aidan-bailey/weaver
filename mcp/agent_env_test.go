package main

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const envRoute = "GET /api/v1/user/agent-env"

// serveAgentEnv makes the fake answer the session route as the API does
// (agentEnvResponse in api/internal/handler/agent_env_session.go).
func serveAgentEnv(f *fakeAPI, vars []map[string]string, missing []string) {
	if vars == nil {
		vars = []map[string]string{}
	}
	if missing == nil {
		missing = []string{}
	}
	f.data(envRoute, map[string]any{"variables": vars, "missing": missing})
}

func vars(pairs ...string) []map[string]string {
	var out []map[string]string
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, map[string]string{"name": pairs[i], "value": pairs[i+1]})
	}
	return out
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(b)
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// git runs git in dir with a committer identity and returns its output.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)
	out, err := exec.Command("git", full...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// gitRepo makes a repository with one commit.
func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	writeFile(t, filepath.Join(dir, "README"), "hi\n", 0o644)
	git(t, dir, "add", "README")
	git(t, dir, "commit", "-q", "-m", "init")
	return dir
}

// plainDir is a temp directory that git cannot see a repository above.
func plainDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	return dir
}

func TestQuoteEnvValue(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"sk-ant-abc_1.2/3:4@5%6+7,8=9", "sk-ant-abc_1.2/3:4@5%6+7,8=9"},
		{"https://x.test/y?a=1&b=2", "'https://x.test/y?a=1&b=2'"},
		{" a#b ", "' a#b '"},
		{"it's $HOME", `"it's \$HOME"`},
		{"a\"b'c\\d`e", "\"a\\\"b'c\\\\d\\`e\""},
	}
	for _, c := range cases {
		if got := quoteEnvValue(c.in); got != c.want {
			t.Errorf("quoteEnvValue(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRenderEnvBlock(t *testing.T) {
	got := renderEnvBlock([]AgentEnvVariable{{"A", "1"}, {"B", "x y"}})
	want := envBlockStart + "\nA=1\nB='x y'\n" + envBlockEnd + "\n"
	if got != want {
		t.Errorf("block = %q, want %q", got, want)
	}
	if got := renderEnvBlock(nil); got != "" {
		t.Errorf("no variables rendered %q, want nothing", got)
	}
}

func TestMergeEnvBlock(t *testing.T) {
	block := renderEnvBlock([]AgentEnvVariable{{"A", "new"}})
	old := envBlockStart + "\nA=old\n" + envBlockEnd + "\n"

	t.Run("appends after a final line with no newline", func(t *testing.T) {
		got, err := mergeEnvBlock("X=1", block)
		if err != nil || got != "X=1\n"+block {
			t.Errorf("got %q, %v", got, err)
		}
	})
	t.Run("appends to an empty file", func(t *testing.T) {
		got, err := mergeEnvBlock("", block)
		if err != nil || got != block {
			t.Errorf("got %q, %v", got, err)
		}
	})
	t.Run("keeps CRLF lines outside the block byte for byte", func(t *testing.T) {
		existing := "A=1\r\n" + strings.ReplaceAll(old, "\n", "\r\n") + "B=2\r\n"
		got, err := mergeEnvBlock(existing, block)
		if err != nil {
			t.Fatal(err)
		}
		if want := "A=1\r\n" + block + "B=2\r\n"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	t.Run("an empty block removes only the block", func(t *testing.T) {
		got, err := mergeEnvBlock("A=1\n"+old+"B=2\n", "")
		if err != nil || got != "A=1\nB=2\n" {
			t.Errorf("got %q, %v", got, err)
		}
	})
	t.Run("an empty block with no block changes nothing", func(t *testing.T) {
		got, err := mergeEnvBlock("A=1", "")
		if err != nil || got != "A=1" {
			t.Errorf("got %q, %v", got, err)
		}
	})
	for name, existing := range map[string]string{
		"a start with no end":   "A=1\n" + envBlockStart + "\nA=old\n",
		"an end alone":          "A=1\n" + envBlockEnd + "\n",
		"two blocks":            old + "X=1\n" + old,
		"an end before a start": envBlockEnd + "\n" + envBlockStart + "\n",
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			got, err := mergeEnvBlock(existing, block)
			if err == nil {
				t.Fatal("no error")
			}
			if got != existing {
				t.Errorf("returned %q, want the input back", got)
			}
		})
	}
}

func TestSyncEnvFile_FileCases(t *testing.T) {
	ctx := context.Background()
	block := renderEnvBlock([]AgentEnvVariable{{"A", "a"}, {"B", "b b"}})

	sync := func(t *testing.T, dir string, v []map[string]string, missing []string) (envSyncResult, error) {
		t.Helper()
		f := newFakeAPI(t)
		serveAgentEnv(f, v, missing)
		c, err := apiClient()
		if err != nil {
			t.Fatal(err)
		}
		return syncEnvFile(ctx, c, dir, ".env")
	}
	two := vars("A", "a", "B", "b b")

	t.Run("creates the file with mode 0600", func(t *testing.T) {
		dir := plainDir(t)
		res, err := sync(t, dir, two, []string{"GONE"})
		if err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(dir, ".env")); got != block {
			t.Errorf("file = %q, want %q", got, block)
		}
		info, _ := os.Stat(filepath.Join(dir, ".env"))
		if info.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v, want 0600", info.Mode().Perm())
		}
		if strings.Join(res.Written, ",") != "A,B" || strings.Join(res.Missing, ",") != "GONE" {
			t.Errorf("result = %+v", res)
		}
	})
	t.Run("replaces a block and tightens the mode", func(t *testing.T) {
		dir := plainDir(t)
		path := filepath.Join(dir, ".env")
		writeFile(t, path, "X=1\n"+envBlockStart+"\nA=old\n"+envBlockEnd+"\nY=2\n", 0o644)
		if _, err := sync(t, dir, two, nil); err != nil {
			t.Fatal(err)
		}
		if got, want := readFile(t, path), "X=1\n"+block+"Y=2\n"; got != want {
			t.Errorf("file = %q, want %q", got, want)
		}
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v, want 0600", info.Mode().Perm())
		}
	})
	t.Run("appends to a file without a block", func(t *testing.T) {
		dir := plainDir(t)
		path := filepath.Join(dir, ".env")
		writeFile(t, path, "X=1\n", 0o600)
		if _, err := sync(t, dir, two, nil); err != nil {
			t.Fatal(err)
		}
		if got, want := readFile(t, path), "X=1\n"+block; got != want {
			t.Errorf("file = %q, want %q", got, want)
		}
	})
	t.Run("no variables removes the block and keeps the rest", func(t *testing.T) {
		dir := plainDir(t)
		path := filepath.Join(dir, ".env")
		writeFile(t, path, "X=1\n"+block, 0o600)
		if _, err := sync(t, dir, nil, nil); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, path); got != "X=1\n" {
			t.Errorf("file = %q", got)
		}
	})
	t.Run("no variables deletes a file left with only whitespace", func(t *testing.T) {
		dir := plainDir(t)
		path := filepath.Join(dir, ".env")
		writeFile(t, path, "\n"+block+"\n", 0o600)
		if _, err := sync(t, dir, nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("file still there: %v", err)
		}
	})
	t.Run("no variables and no file creates nothing", func(t *testing.T) {
		dir := plainDir(t)
		if _, err := sync(t, dir, nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(dir, ".env")); !os.IsNotExist(err) {
			t.Errorf("a file was created: %v", err)
		}
	})
	t.Run("refuses a symlink and leaves its target alone", func(t *testing.T) {
		dir := plainDir(t)
		target := filepath.Join(dir, "other")
		writeFile(t, target, "SECRET=1\n", 0o600)
		if err := os.Symlink(target, filepath.Join(dir, ".env")); err != nil {
			t.Fatal(err)
		}
		_, err := sync(t, dir, two, nil)
		if err == nil || !strings.Contains(err.Error(), ".env") {
			t.Errorf("error = %v, want a refusal naming .env", err)
		}
		if got := readFile(t, target); got != "SECRET=1\n" {
			t.Errorf("target changed: %q", got)
		}
	})
	t.Run("refuses a directory", func(t *testing.T) {
		dir := plainDir(t)
		if err := os.Mkdir(filepath.Join(dir, ".env"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := sync(t, dir, two, nil); err == nil {
			t.Error("no error")
		}
	})
	t.Run("refuses a path that leaves the directory", func(t *testing.T) {
		dir := plainDir(t)
		f := newFakeAPI(t)
		serveAgentEnv(f, two, nil)
		c, _ := apiClient()
		if _, err := syncEnvFile(ctx, c, dir, "../.env"); err == nil {
			t.Error("no error")
		}
		if len(f.requests()) != 0 {
			t.Errorf("sent %v before refusing the path", f.requests())
		}
	})
	t.Run("refuses a name that is not a variable name, writing nothing", func(t *testing.T) {
		dir := plainDir(t)
		path := filepath.Join(dir, ".env")
		writeFile(t, path, "X=1\n", 0o600)
		_, err := sync(t, dir, vars("OK", "1", "BAD NAME", "2"), nil)
		if err == nil || !strings.Contains(err.Error(), "BAD NAME") {
			t.Errorf("error = %v, want one naming the variable", err)
		}
		if got := readFile(t, path); got != "X=1\n" {
			t.Errorf("file changed: %q", got)
		}
	})
	t.Run("refuses a value with a control character, without printing it", func(t *testing.T) {
		dir := plainDir(t)
		path := filepath.Join(dir, ".env")
		writeFile(t, path, "X=1\n", 0o600)
		_, err := sync(t, dir, vars("A", "line1\nINJECTED=1"), nil)
		if err == nil || !strings.Contains(err.Error(), "A") || strings.Contains(err.Error(), "line1") {
			t.Errorf("error = %v, want one naming A and not its value", err)
		}
		if got := readFile(t, path); got != "X=1\n" {
			t.Errorf("file changed: %q", got)
		}
	})
}

func TestSyncEnvFile_GitCases(t *testing.T) {
	ctx := context.Background()
	two := vars("A", "a", "B", "b b")
	block := renderEnvBlock([]AgentEnvVariable{{"A", "a"}, {"B", "b b"}})

	sync := func(t *testing.T, dir string) error {
		t.Helper()
		f := newFakeAPI(t)
		serveAgentEnv(f, two, nil)
		c, err := apiClient()
		if err != nil {
			t.Fatal(err)
		}
		_, err = syncEnvFile(ctx, c, dir, ".env")
		return err
	}
	exclude := func(dir string) string { return filepath.Join(dir, ".git", "info", "exclude") }

	t.Run("an unignored file and its temp name are excluded once", func(t *testing.T) {
		dir := gitRepo(t)
		for i := 0; i < 2; i++ {
			if err := sync(t, dir); err != nil {
				t.Fatal(err)
			}
		}
		if got := readFile(t, filepath.Join(dir, ".env")); got != block {
			t.Errorf("file = %q", got)
		}
		got := readFile(t, exclude(dir))
		for _, line := range []string{"/.env\n", "/.env.weaver-*.tmp\n"} {
			if n := strings.Count(got, line); n != 1 {
				t.Errorf("exclude holds %q %d times:\n%s", line, n, got)
			}
		}
		// A temp file a killed write left behind is ignored too.
		writeFile(t, filepath.Join(dir, ".env.weaver-123.tmp"), "A=a\n", 0o600)
		if out := git(t, dir, "status", "--porcelain"); strings.Contains(out, ".env") {
			t.Errorf("status lists .env or a temp file: %s", out)
		}
	})
	t.Run("an exclude file with no final newline gets its own line", func(t *testing.T) {
		dir := gitRepo(t)
		writeFile(t, exclude(dir), "*.log", 0o644)
		if err := sync(t, dir); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, exclude(dir)); got != "*.log\n/.env\n/.env.weaver-*.tmp\n" {
			t.Errorf("exclude = %q", got)
		}
	})
	t.Run("a missing info directory is made", func(t *testing.T) {
		dir := gitRepo(t)
		if err := os.RemoveAll(filepath.Join(dir, ".git", "info")); err != nil {
			t.Fatal(err)
		}
		if err := sync(t, dir); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, exclude(dir)); !strings.Contains(got, "/.env\n") {
			t.Errorf("exclude = %q", got)
		}
	})
	t.Run("an ignored file gets only the temp name's line", func(t *testing.T) {
		dir := gitRepo(t)
		writeFile(t, filepath.Join(dir, ".gitignore"), ".env\n", 0o644)
		before, _ := os.ReadFile(exclude(dir))
		if err := sync(t, dir); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(dir, ".env")); got != block {
			t.Errorf("file = %q", got)
		}
		if got, want := readFile(t, exclude(dir)), string(before)+"/.env.weaver-*.tmp\n"; got != want {
			t.Errorf("exclude = %q, want %q", got, want)
		}
	})
	t.Run("an ignored file and temp name leave the exclude file alone", func(t *testing.T) {
		dir := gitRepo(t)
		writeFile(t, filepath.Join(dir, ".gitignore"), ".env\n.env.*\n", 0o644)
		before, _ := os.ReadFile(exclude(dir))
		if err := sync(t, dir); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(dir, ".env")); got != block {
			t.Errorf("file = %q", got)
		}
		after, _ := os.ReadFile(exclude(dir))
		if !bytes.Equal(before, after) {
			t.Errorf("exclude changed to %q", after)
		}
	})
	t.Run("from a subdirectory the lines name the subdirectory", func(t *testing.T) {
		repo := gitRepo(t)
		dir := filepath.Join(repo, "sub")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := sync(t, dir); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(dir, ".env")); got != block {
			t.Errorf("file = %q", got)
		}
		got := readFile(t, exclude(repo))
		if !strings.Contains(got, "/sub/.env\n") || !strings.Contains(got, "/sub/.env.weaver-*.tmp\n") || strings.Contains(got, "\n/.env\n") {
			t.Errorf("exclude = %q", got)
		}
		writeFile(t, filepath.Join(dir, ".env.weaver-123.tmp"), "A=a\n", 0o600)
		if out := git(t, repo, "status", "--porcelain", "--untracked-files=all"); strings.Contains(out, ".env") {
			t.Errorf("status lists .env or a temp file: %s", out)
		}
	})
	t.Run("a path the exclude line can't hide is refused", func(t *testing.T) {
		dir := gitRepo(t)
		// A .gitignore negation outranks the exclude file.
		writeFile(t, filepath.Join(dir, ".gitignore"), "!.env\n", 0o644)
		err := sync(t, dir)
		if err == nil || !strings.Contains(err.Error(), "still does not ignore .env") {
			t.Errorf("error = %v, want a refusal saying git still does not ignore .env", err)
		}
		if _, statErr := os.Lstat(filepath.Join(dir, ".env")); !os.IsNotExist(statErr) {
			t.Errorf("a file was written: %v", statErr)
		}
	})
	t.Run("a tracked file is refused and left alone", func(t *testing.T) {
		dir := gitRepo(t)
		path := filepath.Join(dir, ".env")
		writeFile(t, path, "TRACKED=1\n", 0o644)
		git(t, dir, "add", ".env")
		git(t, dir, "commit", "-q", "-m", "env")
		err := sync(t, dir)
		if err == nil || !strings.Contains(err.Error(), "tracked") {
			t.Errorf("error = %v, want one saying the file is tracked", err)
		}
		if got := readFile(t, path); got != "TRACKED=1\n" {
			t.Errorf("file changed: %q", got)
		}
	})
	t.Run("a linked worktree shares the main repository's exclude file", func(t *testing.T) {
		main := gitRepo(t)
		wt := filepath.Join(t.TempDir(), "wt")
		git(t, main, "worktree", "add", "-q", wt)
		if err := sync(t, wt); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, exclude(main)); !strings.Contains(got, "/.env\n") || !strings.Contains(got, "/.env.weaver-*.tmp\n") {
			t.Errorf("main exclude = %q", got)
		}
		writeFile(t, filepath.Join(wt, ".env.weaver-123.tmp"), "A=a\n", 0o600)
		if out := git(t, wt, "status", "--porcelain"); strings.Contains(out, ".env") {
			t.Errorf("status in the worktree lists .env or a temp file: %s", out)
		}
	})
	t.Run("outside a work tree it writes", func(t *testing.T) {
		dir := plainDir(t)
		if err := sync(t, dir); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(dir, ".env")); got != block {
			t.Errorf("file = %q", got)
		}
	})
	t.Run("outside a work tree it writes whatever the locale", func(t *testing.T) {
		dir := plainDir(t)
		t.Setenv("LC_ALL", "de_DE.UTF-8")
		t.Setenv("LANG", "de_DE.UTF-8")
		t.Setenv("LANGUAGE", "de")
		if err := sync(t, dir); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(dir, ".env")); got != block {
			t.Errorf("file = %q", got)
		}
	})
	t.Run("without git it refuses", func(t *testing.T) {
		dir := gitRepo(t)
		f := newFakeAPI(t)
		serveAgentEnv(f, two, nil)
		c, _ := apiClient()
		t.Setenv("PATH", "")
		_, err := syncEnvFile(ctx, c, dir, ".env")
		if err == nil || !strings.Contains(err.Error(), "git") {
			t.Errorf("error = %v, want a refusal naming git", err)
		}
		if _, statErr := os.Lstat(filepath.Join(dir, ".env")); !os.IsNotExist(statErr) {
			t.Errorf("a file was written: %v", statErr)
		}
	})
}

func TestSyncEnvFile_FailureLeavesFileAlone(t *testing.T) {
	dir := plainDir(t)
	path := filepath.Join(dir, ".env")
	writeFile(t, path, "X=1\n", 0o600)
	f := newFakeAPI(t)
	var calls atomic.Int32
	f.on(envRoute, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			writeAPIError(w, http.StatusNotFound, "not a live session")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "decrypt failed")
	})
	c, _ := apiClient()
	for _, status := range []string{"HTTP 404", "HTTP 500"} {
		_, err := syncEnvFile(context.Background(), c, dir, ".env")
		if err == nil || !strings.Contains(err.Error(), status) {
			t.Errorf("error = %v, want one naming %s", err, status)
		}
		if got := readFile(t, path); got != "X=1\n" {
			t.Errorf("file changed: %q", got)
		}
	}
}

func TestWriteEnvAtStartup(t *testing.T) {
	t.Run("without WEAVER_ENV_FILE it sends nothing", func(t *testing.T) {
		f := newFakeAPI(t)
		var stderr bytes.Buffer
		writeEnvAtStartup(context.Background(), func(string) string { return "" }, &stderr)
		if len(f.requests()) != 0 || stderr.Len() != 0 {
			t.Errorf("requests %v, stderr %q", f.requests(), stderr.String())
		}
	})
	t.Run("writes the file before it returns", func(t *testing.T) {
		dir := plainDir(t)
		t.Chdir(dir)
		f := newFakeAPI(t)
		serveAgentEnv(f, vars("A", "secret-value"), []string{"GONE"})
		var stderr bytes.Buffer
		writeEnvAtStartup(context.Background(), mapEnv(map[string]string{
			"WEAVER_ENV_FILE": ".env", "WEAVER_URL": os.Getenv("WEAVER_URL"), "WEAVER_API_KEY": "wvk_test",
		}), &stderr)
		if got := readFile(t, filepath.Join(dir, ".env")); !strings.Contains(got, "A=") {
			t.Errorf("file = %q", got)
		}
		if strings.Contains(stderr.String(), "secret-value") || strings.Count(stderr.String(), "weaver-mcp:") != 1 {
			t.Errorf("stderr = %q", stderr.String())
		}
	})
	t.Run("a stuck API ends at the context and prints one line", func(t *testing.T) {
		dir := plainDir(t)
		t.Chdir(dir)
		f := newFakeAPI(t)
		f.on(envRoute, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		var stderr bytes.Buffer
		start := time.Now()
		writeEnvAtStartup(ctx, mapEnv(map[string]string{
			"WEAVER_ENV_FILE": ".env", "WEAVER_URL": os.Getenv("WEAVER_URL"), "WEAVER_API_KEY": "wvk_test",
		}), &stderr)
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("took %v", d)
		}
		if n := strings.Count(stderr.String(), "weaver-mcp:"); n != 1 {
			t.Errorf("stderr has %d weaver-mcp lines: %q", n, stderr.String())
		}
		if _, err := os.Lstat(filepath.Join(dir, ".env")); !os.IsNotExist(err) {
			t.Errorf("a file was written: %v", err)
		}
	})
	t.Run("missing URL or key prints one line and sends nothing", func(t *testing.T) {
		f := newFakeAPI(t)
		var stderr bytes.Buffer
		writeEnvAtStartup(context.Background(), mapEnv(map[string]string{"WEAVER_ENV_FILE": ".env"}), &stderr)
		if len(f.requests()) != 0 || strings.Count(stderr.String(), "weaver-mcp:") != 1 {
			t.Errorf("requests %v, stderr %q", f.requests(), stderr.String())
		}
	})
}

func mapEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}
