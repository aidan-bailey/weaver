package codeintel

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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

// pyrightTable matches a `[tool.pyright]` table (or a subtable) and a dotted
// `tool.pyright...` key, the two ways a pyproject.toml configures Pyright.
var pyrightTable = regexp.MustCompile(`(?m)^[ \t]*(\[[ \t]*)?tool[ \t]*\.[ \t]*pyright\b`)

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
	if slices.Contains(tracked, pyrightConfigFile) {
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
	if slices.Contains(tracked, ".venv/pyvenv.cfg") {
		return false
	}
	if fi, err := os.Lstat(filepath.Join(checkout, ".venv")); err != nil || !fi.IsDir() {
		return false
	}
	fi, err := os.Lstat(filepath.Join(checkout, ".venv", "pyvenv.cfg"))
	return err == nil && fi.Mode().IsRegular()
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
	return pyrightTable.Match(b)
}
