package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode"
)

// A loom agent session gets the variables its starter picked in one delimited
// block of its .env file. This file fetches them from the API (GET
// /api/v1/user/agent-env, answered to the session's own key) and writes the
// block; Weaver owns the block and nothing else in the file.

const (
	envBlockStart = "# >>> weaver agent env: managed by Weaver, edits inside are overwritten >>>"
	envBlockEnd   = "# <<< weaver agent env <<<"
)

// AgentEnvVariable is one variable the session may use.
type AgentEnvVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// AgentEnv is the session route's answer: the picked variables as they resolve
// now, and the picked names nothing defines any more.
type AgentEnv struct {
	Variables []AgentEnvVariable `json:"variables"`
	Missing   []string           `json:"missing"`
}

// GetAgentEnv reads the variables of the session the client's key belongs to.
func (c *Client) GetAgentEnv(ctx context.Context) (*AgentEnv, error) {
	data, err := c.doRequestContext(ctx, "GET", "/api/v1/user/agent-env", nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var env AgentEnv
	if err := json.Unmarshal(resp.Data, &env); err != nil {
		return nil, fmt.Errorf("decode agent env: %w", err)
	}
	return &env, nil
}

// bareEnvValue matches a value every dotenv parser reads unquoted.
var bareEnvValue = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,=-]*$`)

// envNamePattern is what the API accepts as a variable name.
var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// quoteEnvValue writes v so that every parser reads the same thing: bare when
// it holds only safe characters, else in single quotes, else (it holds a
// single quote) in double quotes with \, ", $ and ` escaped. Values hold no
// newline.
func quoteEnvValue(v string) string {
	if bareEnvValue.MatchString(v) {
		return v
	}
	if !strings.Contains(v, "'") {
		return "'" + v + "'"
	}
	var sb strings.Builder
	sb.WriteByte('"')
	for _, r := range v {
		if r == '\\' || r == '"' || r == '$' || r == '`' {
			sb.WriteByte('\\')
		}
		sb.WriteRune(r)
	}
	sb.WriteByte('"')
	return sb.String()
}

// renderEnvBlock is the block for vars, or "" for none. Every line ends in \n.
func renderEnvBlock(vars []AgentEnvVariable) string {
	if len(vars) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(envBlockStart + "\n")
	for _, v := range vars {
		sb.WriteString(v.Name + "=" + quoteEnvValue(v.Value) + "\n")
	}
	sb.WriteString(envBlockEnd + "\n")
	return sb.String()
}

// mergeEnvBlock puts block (possibly empty) into existing: it replaces the
// block there, or goes at the end when there is none, so its values win in the
// parsers that take the last definition. Bytes outside the block, line endings
// included, are kept exactly. A half block or two blocks is an error, and
// existing comes back unchanged.
func mergeEnvBlock(existing, block string) (string, error) {
	var starts, ends []int // byte offsets: a start line's first byte, an end line's end
	for off := 0; off < len(existing); {
		end := len(existing)
		if i := strings.IndexByte(existing[off:], '\n'); i >= 0 {
			end = off + i + 1
		}
		switch strings.TrimRight(existing[off:end], "\r\n") {
		case envBlockStart:
			starts = append(starts, off)
		case envBlockEnd:
			ends = append(ends, end)
		}
		off = end
	}
	switch {
	case len(starts) == 0 && len(ends) == 0:
		if block == "" {
			return existing, nil
		}
		if existing != "" && !strings.HasSuffix(existing, "\n") {
			existing += "\n"
		}
		return existing + block, nil
	case len(starts) == 1 && len(ends) == 1 && starts[0] < ends[0]:
		return existing[:starts[0]] + block + existing[ends[0]:], nil
	default:
		return existing, errors.New("the file's Weaver block is damaged (a start or end marker is missing, misplaced or repeated)")
	}
}

// gitOutput runs git in dir and returns its stdout and stderr.
func gitOutput(ctx context.Context, dir string, args ...string) (stdout, stderr string, err error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err = cmd.Run()
	return strings.TrimSpace(o.String()), e.String(), err
}

// exitCode is err's process exit status, or -1 when it is not an exit.
func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// guardEnvPath decides whether rel, in dir, may be written without its values
// reaching a commit. Outside a git work tree it may. A tracked path is refused.
// An ignored one may. Otherwise it is added to the repository's exclude file.
// Git missing or failing in a way that leaves the answer unknown is a refusal.
func guardEnvPath(ctx context.Context, dir, rel string) error {
	out, stderr, err := gitOutput(ctx, dir, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		if exitCode(err) == 128 && strings.Contains(stderr, "not a git repository") {
			return nil
		}
		return fmt.Errorf("refusing to write %s: git could not say whether it is in a repository (%s)", rel, gitFailure(err, stderr))
	}
	if out != "true" {
		return fmt.Errorf("refusing to write %s: the directory is inside a git directory, not a work tree", rel)
	}

	_, stderr, err = gitOutput(ctx, dir, "ls-files", "--error-unmatch", "--", rel)
	switch {
	case err == nil:
		return fmt.Errorf("refusing to write %s: the file is tracked by git, so the values would reach the next commit; untrack it (git rm --cached %s) and run write_env_file again", rel, rel)
	case exitCode(err) != 1:
		return fmt.Errorf("refusing to write %s: git ls-files failed (%s)", rel, gitFailure(err, stderr))
	}

	_, stderr, err = gitOutput(ctx, dir, "check-ignore", "-q", "--", rel)
	switch {
	case err == nil:
		return nil
	case exitCode(err) != 1:
		return fmt.Errorf("refusing to write %s: git check-ignore failed (%s)", rel, gitFailure(err, stderr))
	}

	excludePath, stderr, err := gitOutput(ctx, dir, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return fmt.Errorf("refusing to write %s: git could not name its exclude file (%s)", rel, gitFailure(err, stderr))
	}
	if !filepath.IsAbs(excludePath) {
		excludePath = filepath.Join(dir, excludePath)
	}
	if err := excludeLine(excludePath, "/"+filepath.ToSlash(rel)); err != nil {
		return fmt.Errorf("refusing to write %s: could not add it to %s: %w", rel, excludePath, err)
	}
	return nil
}

// gitFailure is a short reason for a failed git call.
func gitFailure(err error, stderr string) string {
	if msg := strings.TrimSpace(stderr); msg != "" {
		return msg
	}
	return err.Error()
}

// excludeLine appends line to the exclude file at path unless a line of it
// already equals line. It never removes one.
func excludeLine(path, line string) error {
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, l := range strings.Split(string(existing), "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	add := line + "\n"
	if len(existing) > 0 && !bytes.HasSuffix(existing, []byte("\n")) {
		add = "\n" + add
	}
	if _, err := f.WriteString(add); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// envSyncResult names what a sync wrote and what the session lacks. Never a
// value.
type envSyncResult struct {
	Written, Missing []string
}

// summary is the sync's outcome in words for rel: names only.
func (r envSyncResult) summary(rel string) string {
	var sb strings.Builder
	if len(r.Written) == 0 {
		fmt.Fprintf(&sb, "No variables to write: the Weaver block was removed from %s, or there was none.", rel)
	} else {
		fmt.Fprintf(&sb, "Wrote %d variable%s to %s: %s.", len(r.Written), plural(len(r.Written)), rel, strings.Join(r.Written, ", "))
	}
	if len(r.Missing) > 0 {
		fmt.Fprintf(&sb, " Not available (removed or out of reach): %s.", strings.Join(r.Missing, ", "))
	}
	return sb.String()
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// envSyncMu serializes syncs: the startup write and a tool call must not
// interleave their read-merge-rename.
var envSyncMu sync.Mutex

// checkAgentEnv refuses fetched data that could break the file: a name that is
// no variable name, or a value with a control character (a newline would start
// a line of the file's own). The API rejects both; this keeps .env safe if it
// ever does not. The error names the variable, never the value.
func checkAgentEnv(env *AgentEnv) error {
	for _, v := range env.Variables {
		if !envNamePattern.MatchString(v.Name) {
			return fmt.Errorf("refusing to write: %q is not a valid variable name", v.Name)
		}
		if strings.IndexFunc(v.Value, unicode.IsControl) >= 0 {
			return fmt.Errorf("refusing to write: the value of %s holds a control character", v.Name)
		}
	}
	return nil
}

// syncEnvFile fetches the session's variables and writes them as the block of
// the file rel in dir, leaving the file as it was on any failure. See the
// design: no file creates one (0600), a block is replaced in place, none is
// appended, no variables removes it, and anything but an absent or regular
// file is refused.
func syncEnvFile(ctx context.Context, c *Client, dir, rel string) (envSyncResult, error) {
	envSyncMu.Lock()
	defer envSyncMu.Unlock()

	var res envSyncResult
	if !filepath.IsLocal(rel) {
		return res, fmt.Errorf("refusing to write %s: the path must stay inside the working directory", rel)
	}
	env, err := c.GetAgentEnv(ctx)
	if err != nil {
		return res, fmt.Errorf("could not fetch the session's variables: %w", err)
	}
	if err := checkAgentEnv(env); err != nil {
		return res, err
	}
	for _, v := range env.Variables {
		res.Written = append(res.Written, v.Name)
	}
	res.Missing = env.Missing

	target := filepath.Join(dir, rel)
	var existing string
	info, err := os.Lstat(target)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		return envSyncResult{}, fmt.Errorf("could not inspect %s: %w", rel, err)
	case !info.Mode().IsRegular():
		return envSyncResult{}, fmt.Errorf("refusing to write %s: it is not a regular file (a symlink or a directory)", rel)
	default:
		b, err := os.ReadFile(target)
		if err != nil {
			return envSyncResult{}, fmt.Errorf("could not read %s: %w", rel, err)
		}
		existing = string(b)
	}

	merged, err := mergeEnvBlock(existing, renderEnvBlock(env.Variables))
	if err != nil {
		return envSyncResult{}, fmt.Errorf("refusing to write %s: %w", rel, err)
	}
	if len(env.Variables) == 0 && merged == existing {
		return res, nil // no block to remove, nothing to create
	}
	if err := guardEnvPath(ctx, dir, rel); err != nil {
		return envSyncResult{}, err
	}

	if len(env.Variables) == 0 && strings.TrimSpace(merged) == "" {
		if err := os.Remove(target); err != nil {
			return envSyncResult{}, fmt.Errorf("could not remove %s: %w", rel, err)
		}
		return res, nil
	}
	if err := replaceFile(target, merged); err != nil {
		return envSyncResult{}, fmt.Errorf("could not write %s: %w", rel, err)
	}
	return res, nil
}

// replaceFile writes content to a temporary file beside path, mode 0600, and
// renames it over path.
func replaceFile(path, content string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".env-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.WriteString(content); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// writeEnvAtStartup writes the session's .env block when WEAVER_ENV_FILE names
// one, bounded by ctx. It never stops the server: it prints at most one
// "weaver-mcp:" line to stderr, with counts or the failure's reason and no
// value.
func writeEnvAtStartup(ctx context.Context, getenv func(string) string, stderr io.Writer) {
	rel := getenv("WEAVER_ENV_FILE")
	if rel == "" {
		return
	}
	baseURL, apiKey := getenv("WEAVER_URL"), getenv("WEAVER_API_KEY")
	switch {
	case baseURL == "" && apiKey == "":
		fmt.Fprintf(stderr, "weaver-mcp: %s not written: WEAVER_URL and WEAVER_API_KEY are not set\n", rel)
		return
	case baseURL == "":
		fmt.Fprintf(stderr, "weaver-mcp: %s not written: WEAVER_URL is not set\n", rel)
		return
	case apiKey == "":
		fmt.Fprintf(stderr, "weaver-mcp: %s not written: WEAVER_API_KEY is not set\n", rel)
		return
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "weaver-mcp: %s not written: no working directory: %v\n", rel, err)
		return
	}
	res, err := syncEnvFile(ctx, NewClient(baseURL, apiKey, ""), dir, rel)
	if err != nil {
		fmt.Fprintf(stderr, "weaver-mcp: %s not written: %v\n", rel, err)
		return
	}
	fmt.Fprintf(stderr, "weaver-mcp: wrote %d variable%s to %s (%d not available)\n",
		len(res.Written), plural(len(res.Written)), rel, len(res.Missing))
}
