package codeintel

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

const (
	pyrightConfigFile = "pyrightconfig.json"
	// pyrightConfigContent is the whole file: it names the checkout's root
	// virtual environment and nothing else.
	pyrightConfigContent = `{"venvPath": ".", "venv": ".venv"}` + "\n"
	// maxPyproject bounds the pyproject.toml read for its pyright table.
	maxPyproject = 4 << 20
)

// WritePyrightConfig gives Pyright the checkout's root virtual environment.
// Pyright is started by uvx, so the interpreter it asks for its search paths
// is uv's own, not the one the installer filled: without a pyrightconfig.json
// naming the venv, every third-party import is Unknown. tracked is the
// checkout's tracked files, python whether Pyright will run.
//
// The file is written only when the installer made a root `.venv` and the
// repository configures Pyright itself in neither a tracked pyrightconfig.json
// nor a `[tool.pyright]` table of its root pyproject.toml: a repository's own
// settings are never replaced. A repository whose virtual environments are all
// in subdirectories gets nothing. The file is the supervisor's and is made
// afresh every time: whatever else is at that path and is not tracked (an
// earlier run's file, a symlink or directory the repository left) is removed
// first, and the new file is created exclusively without following links, so
// it is never written through one. A tracked file is the repository's and is
// left alone.
func WritePyrightConfig(checkout string, tracked []string, python bool) error {
	if trackedPath(tracked, pyrightConfigFile) {
		return nil
	}
	path := filepath.Join(checkout, pyrightConfigFile)
	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("removing an untracked %s: %w", pyrightConfigFile, err)
	}
	if !python || !hasInstalledRootVenv(checkout, tracked) || configuresPyright(checkout, tracked) {
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return fmt.Errorf("creating %s: %w", pyrightConfigFile, err)
	}
	if _, err := f.WriteString(pyrightConfigContent); err != nil {
		_ = f.Close()
		return fmt.Errorf("writing %s: %w", pyrightConfigFile, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", pyrightConfigFile, err)
	}
	return nil
}

// hasInstalledRootVenv reports whether the root python step ran and made
// .venv: a root manifest the installer reads, and a real directory (not a
// link) holding a pyvenv.cfg that the repository does not track.
func hasInstalledRootVenv(checkout string, tracked []string) bool {
	if !slices.Contains(tracked, "pyproject.toml") && !slices.Contains(tracked, "requirements.txt") {
		return false
	}
	// Whatever the repository tracks in .venv (a .pth file or a link that
	// names a path outside the checkout) is read by Pyright once it reads the
	// directory, so such a repository gets no config; checkout --force writes
	// tracked files into the installer's venv without any reinstall.
	if trackedPath(tracked, ".venv") {
		return false
	}
	if fi, err := os.Lstat(filepath.Join(checkout, ".venv")); err != nil || !fi.IsDir() {
		return false
	}
	fi, err := os.Lstat(filepath.Join(checkout, ".venv", "pyvenv.cfg"))
	return err == nil && fi.Mode().IsRegular()
}

// trackedPath reports whether the repository tracks the path or anything
// below it (the path may be a directory in the repository).
func trackedPath(tracked []string, path string) bool {
	return slices.ContainsFunc(tracked, func(t string) bool {
		return t == path || strings.HasPrefix(t, path+"/")
	})
}

// configuresPyright reports whether the root pyproject.toml has Pyright
// settings. A pyproject.toml that cannot be read as a plain file counts as
// having them, so that nothing is written on a doubt.
func configuresPyright(checkout string, tracked []string) bool {
	if !slices.Contains(tracked, "pyproject.toml") {
		return false
	}
	path := filepath.Join(checkout, "pyproject.toml")
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		return !errors.Is(err, os.ErrNotExist)
	}
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxPyproject))
	if err != nil {
		return true
	}
	return pyprojectConfiguresPyright(string(b))
}

// toolPyrightText catches `tool.pyright` written anywhere on a line, however
// spaced or quoted; it errs toward "has settings".
var toolPyrightText = regexp.MustCompile(`\btool["']?[ \t]*\.[ \t]*["']?pyright["']?[ \t]*[.\]=\s]`)

// pyprojectConfiguresPyright is a conservative scan of a pyproject.toml, not
// a parser (go.mod has none): any key or table path that starts with
// tool.pyright counts, in a table header (also `[[...]]` and quoted or spaced
// ones), as a dotted key under the root or under [tool], and as a key of an
// inline `tool = {...}`; so does the text `tool.pyright` on any line that is not a
// comment. A dependency named pyright, or a pyright key of another table
// (poetry's dependencies), does not. A line inside a value that spans lines,
// such as an element of a multi-line array, is neither a header nor a key, and
// brackets left open at the end count as settings.
func pyprojectConfiguresPyright(text string) bool {
	table := ""
	depth := 0
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if toolPyrightText.MatchString(line) {
			return true
		}
		if depth > 0 {
			depth = valueDepth(depth, line)
			continue
		}
		if strings.HasPrefix(line, "[") {
			header := strings.TrimSpace(line)
			header = strings.TrimLeft(header, "[")
			if i := strings.Index(header, "]"); i >= 0 {
				header = header[:i]
			}
			table = normalizeKey(header)
			if underPyright(table) {
				return true
			}
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		depth = valueDepth(0, value)
		full := normalizeKey(key)
		if table != "" {
			full = table + "." + full
		}
		if underPyright(full) {
			return true
		}
		if full == "tool" && strings.Contains(value, "pyright") {
			return true
		}
	}
	return depth > 0
}

// valueDepth returns how many arrays and inline tables are open after the
// TOML value text s, given depth open before it. A bracket in a quoted string
// or after a comment's # does not count. It reads one line at a time, so a
// multi-line string can miscount it.
func valueDepth(depth int, s string) int {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == '"' && c == '\\':
			i++ // the escaped character
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#':
			return depth
		case c == '[' || c == '{':
			depth++
		case (c == ']' || c == '}') && depth > 0:
			depth--
		}
	}
	return depth
}

// normalizeKey removes the spaces and quotes of a TOML key path.
func normalizeKey(k string) string {
	return strings.NewReplacer(" ", "", "\t", "", `"`, "", "'", "").Replace(k)
}

// underPyright reports whether a normalised key path is tool.pyright or below it.
func underPyright(path string) bool {
	return path == "tool.pyright" || strings.HasPrefix(path, "tool.pyright.")
}
