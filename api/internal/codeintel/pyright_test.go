package codeintel

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// venvCheckout is a checkout directory with a root virtual environment as the
// installer leaves it.
func venvCheckout(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	check(t, os.MkdirAll(filepath.Join(dir, ".venv"), 0o755))
	check(t, os.WriteFile(filepath.Join(dir, ".venv", "pyvenv.cfg"), []byte("home = /usr/bin\n"), 0o644))
	return dir
}

func pyrightFile(dir string) string { return filepath.Join(dir, "pyrightconfig.json") }

func TestWritePyrightConfig_NamesTheRootVenvAndNothingElse(t *testing.T) {
	dir := venvCheckout(t)
	check(t, WritePyrightConfig(dir, []string{"requirements.txt", "a.py"}, true))
	var got map[string]any
	check(t, json.Unmarshal([]byte(readFile(t, dir, "pyrightconfig.json")), &got))
	wantEqual(t, "content", got, map[string]any{"venvPath": ".", "venv": ".venv"})
	fi, err := os.Lstat(pyrightFile(dir))
	check(t, err)
	wantEqual(t, "mode", fi.Mode().Perm(), os.FileMode(0o644))

	// A second call rewrites it, to the same content, also beside a
	// pyproject.toml that configures other tools.
	check(t, os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte("[project]\nname = \"x\"\n\n[tool.black]\nline-length = 100\n"), 0o644))
	check(t, WritePyrightConfig(dir, []string{"pyproject.toml", "a.py"}, true))
	wantEqual(t, "content after a second call", readFile(t, dir, "pyrightconfig.json"), pyrightConfigContent)
}

// pyproject returns a setup that writes content as the checkout's pyproject.toml.
func pyproject(content string) func(t *testing.T, dir string) {
	return func(t *testing.T, dir string) {
		t.Helper()
		check(t, os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte(content), 0o644))
	}
}

func TestWritePyrightConfig_WritesNothingWhenItWouldNotHelpOrWouldOverride(t *testing.T) {
	manifest := []string{"requirements.txt"}
	for name, tc := range map[string]struct {
		setup   func(t *testing.T, dir string)
		tracked []string
		python  bool
	}{
		"python is not a language of the repository":      {python: false, tracked: manifest},
		"no root manifest, so no root venv was installed": {python: true, tracked: []string{"a.py"}},
		"no .venv": {python: true, tracked: manifest, setup: func(t *testing.T, dir string) { check(t, os.RemoveAll(filepath.Join(dir, ".venv"))) }},
		"a .venv without pyvenv.cfg": {python: true, tracked: manifest, setup: func(t *testing.T, dir string) {
			check(t, os.Remove(filepath.Join(dir, ".venv", "pyvenv.cfg")))
		}},
		"the venv is only in a subdirectory": {python: true, tracked: []string{"sub/requirements.txt"}, setup: func(t *testing.T, dir string) {
			check(t, os.RemoveAll(filepath.Join(dir, ".venv")))
			check(t, os.MkdirAll(filepath.Join(dir, "sub", ".venv"), 0o755))
			check(t, os.WriteFile(filepath.Join(dir, "sub", ".venv", "pyvenv.cfg"), nil, 0o644))
		}},
		".venv is a link": {python: true, tracked: manifest, setup: func(t *testing.T, dir string) {
			real := t.TempDir()
			check(t, os.WriteFile(filepath.Join(real, "pyvenv.cfg"), nil, 0o644))
			check(t, os.RemoveAll(filepath.Join(dir, ".venv")))
			check(t, os.Symlink(real, filepath.Join(dir, ".venv")))
		}},
		"the repository tracks .venv/pyvenv.cfg itself": {python: true, tracked: []string{"requirements.txt", ".venv/pyvenv.cfg"}},
		"the pyproject has a [tool.pyright] table": {python: true, tracked: []string{"pyproject.toml"}, setup: func(t *testing.T, dir string) {
			check(t, os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte("[project]\nname = \"x\"\n\n[tool.pyright]\ninclude = [\"src\"]\n"), 0o644))
		}},
		"the pyproject has a [tool.pyright.defineConstant] subtable": {python: true, tracked: []string{"pyproject.toml"}, setup: func(t *testing.T, dir string) {
			check(t, os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte("  [ tool.pyright.defineConstant ]\nDEBUG = true\n"), 0o644))
		}},
		"the pyproject sets a dotted tool.pyright key": {python: true, tracked: []string{"pyproject.toml"}, setup: func(t *testing.T, dir string) {
			check(t, os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte("[tool]\ntool.pyright.typeCheckingMode = \"off\"\n"), 0o644))
		}},
		"the pyproject has [[tool.pyright.executionEnvironments]]":   {python: true, tracked: []string{"pyproject.toml"}, setup: pyproject("[[tool.pyright.executionEnvironments]]\nroot = \"src\"\n")},
		"the pyproject has a pyright table under [tool]":             {python: true, tracked: []string{"pyproject.toml"}, setup: pyproject("[tool]\npyright = { typeCheckingMode = \"off\" }\n")},
		"the pyproject has a dotted pyright key under [tool]":        {python: true, tracked: []string{"pyproject.toml"}, setup: pyproject("[tool]\npyright.typeCheckingMode = \"off\"\n")},
		"the pyproject quotes the pyright key":                       {python: true, tracked: []string{"pyproject.toml"}, setup: pyproject("[tool.\"pyright\"]\ninclude = [\"src\"]\n")},
		"the pyproject spaces the header":                            {python: true, tracked: []string{"pyproject.toml"}, setup: pyproject("[ tool . pyright ]\ninclude = [\"src\"]\n")},
		"the pyproject has an inline tool table with pyright":        {python: true, tracked: []string{"pyproject.toml"}, setup: pyproject("tool = { pyright = { include = [\"src\"] } }\n")},
		"the repository tracks a directory named pyrightconfig.json": {python: true, tracked: []string{"requirements.txt", "pyrightconfig.json/x.json"}},
		"the repository tracks a file in .venv":                      {python: true, tracked: []string{"requirements.txt", ".venv/lib/python3.11/site-packages/x.pth"}},
		"the repository tracks .venv as a link":                      {python: true, tracked: []string{"requirements.txt", ".venv"}},
		"the pyproject is a link, which is not read": {python: true, tracked: []string{"pyproject.toml"}, setup: func(t *testing.T, dir string) {
			check(t, os.Symlink("/etc/hostname", filepath.Join(dir, "pyproject.toml")))
		}},
		"the pyproject has a pyright table under [tool] after a multi-line array of arrays": {python: true, tracked: []string{"pyproject.toml"},
			setup: pyproject("[tool]\nx = [\n  [\"a\", \"b\"],\n]\npyright = { typeCheckingMode = \"off\" }\n")},
		"the pyproject has a pyright table under [tool] after an array whose string holds a bracket": {python: true, tracked: []string{"pyproject.toml"},
			setup: pyproject("[tool]\nx = [\"]\",\n  [\"a\"],\n]\npyright = { typeCheckingMode = \"off\" }\n")},
		"the pyproject leaves an array open, so the scan cannot tell": {python: true, tracked: []string{"pyproject.toml"},
			setup: pyproject("[tool]\nx = [\n  \"a\",\npyright = { typeCheckingMode = \"off\" }\n")},
	} {
		t.Run(name, func(t *testing.T) {
			dir := venvCheckout(t)
			if tc.setup != nil {
				tc.setup(t, dir)
			}
			check(t, WritePyrightConfig(dir, tc.tracked, tc.python))
			if _, err := os.Lstat(pyrightFile(dir)); !os.IsNotExist(err) {
				t.Errorf("pyrightconfig.json exists (%v)", err)
			}
		})
	}

	// What is not Pyright's own settings must not stop the file.
	for name, content := range map[string]string{
		"another tool, a pyright-like name and a comment": "[project]\nname = \"pyrightish\"\n[tool.black]\nline-length = 100\n# [tool.pyright] is not set\n",
		"pyright as a dependency":                         "[project]\ndependencies = [\"flask\"]\n[dependency-groups]\ndev = [\"pyright>=1.1\", \"pytest\"]\n",
		"pyright in poetry's dependencies":                "[tool.poetry.group.dev.dependencies]\npyright = \"^1.1\"\n",
		"a table named tool.pyrightx":                     "[tool.pyrightx]\na = 1\n",
		"a multi-line array before another tool's table":  "[tool]\nx = [\n  [\"a\"],\n]\n[tool.black]\npyright = true\n",
	} {
		t.Run("a pyproject with "+name+" does not stop it", func(t *testing.T) {
			dir := venvCheckout(t)
			pyproject(content)(t, dir)
			check(t, WritePyrightConfig(dir, []string{"pyproject.toml"}, true))
			wantEqual(t, "content", readFile(t, dir, "pyrightconfig.json"), pyrightConfigContent)
		})
	}
}

func TestWritePyrightConfig_RepositoryFileIsNeverTouched(t *testing.T) {
	dir := venvCheckout(t)
	check(t, os.WriteFile(pyrightFile(dir), []byte(`{"typeCheckingMode": "off"}`), 0o644))
	check(t, WritePyrightConfig(dir, []string{"requirements.txt", "pyrightconfig.json"}, true))
	wantEqual(t, "the repository's own file", readFile(t, dir, "pyrightconfig.json"), `{"typeCheckingMode": "off"}`)
}

func TestWritePyrightConfig_IsFreshEveryTime(t *testing.T) {
	t.Run("an untracked file of an earlier run is removed when the conditions fail", func(t *testing.T) {
		dir := venvCheckout(t)
		check(t, os.WriteFile(pyrightFile(dir), []byte(pyrightConfigContent), 0o644))
		check(t, WritePyrightConfig(dir, []string{"requirements.txt"}, false))
		if exists(pyrightFile(dir)) {
			t.Error("the stale file is still there")
		}
	})
	t.Run("an untracked file is not trusted, whatever it holds", func(t *testing.T) {
		dir := venvCheckout(t)
		check(t, os.WriteFile(pyrightFile(dir), []byte(`{"venvPath": "/etc", "executionEnvironments": []}`), 0o644))
		check(t, WritePyrightConfig(dir, []string{"requirements.txt"}, true))
		wantEqual(t, "content", readFile(t, dir, "pyrightconfig.json"), pyrightConfigContent)
	})
	t.Run("a symlink at the path is replaced, and its target is not written", func(t *testing.T) {
		dir := venvCheckout(t)
		target := filepath.Join(t.TempDir(), "victim")
		check(t, os.WriteFile(target, []byte("keep"), 0o600))
		check(t, os.Symlink(target, pyrightFile(dir)))
		check(t, WritePyrightConfig(dir, []string{"requirements.txt"}, true))
		wantEqual(t, "the link's target", readFile(t, filepath.Dir(target), "victim"), "keep")
		fi, err := os.Lstat(pyrightFile(dir))
		check(t, err)
		if !fi.Mode().IsRegular() {
			t.Errorf("the path is %v, want a regular file", fi.Mode())
		}
		wantEqual(t, "content", readFile(t, dir, "pyrightconfig.json"), pyrightConfigContent)
	})
	t.Run("a symlink at the path is removed when nothing is written, and its target is left", func(t *testing.T) {
		dir := venvCheckout(t)
		target := filepath.Join(t.TempDir(), "victim")
		check(t, os.WriteFile(target, []byte("keep"), 0o600))
		check(t, os.Symlink(target, pyrightFile(dir)))
		check(t, WritePyrightConfig(dir, nil, true))
		if _, err := os.Lstat(pyrightFile(dir)); !os.IsNotExist(err) {
			t.Errorf("the link is still there (%v)", err)
		}
		wantEqual(t, "the link's target", readFile(t, filepath.Dir(target), "victim"), "keep")
	})
	t.Run("a directory at the path is replaced", func(t *testing.T) {
		dir := venvCheckout(t)
		check(t, os.MkdirAll(filepath.Join(pyrightFile(dir), "x"), 0o755))
		check(t, WritePyrightConfig(dir, []string{"requirements.txt"}, true))
		wantEqual(t, "content", readFile(t, dir, "pyrightconfig.json"), pyrightConfigContent)
	})
}

// A later commit that starts tracking pyrightconfig.json must still check out,
// the repository's file must win, and the untracked generated file must not
// show as a change to a tracked file or in the diff between commits.
func TestWritePyrightConfig_HeadMoveToATrackedFile(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	checkout := filepath.Join(t.TempDir(), "co")
	ctx := context.Background()

	py := map[string]string{"requirements.txt": "flask\n"}
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		py[n+".py"] = "x = 1\n"
	}
	c1 := commit(py)
	check(t, g.Sync(ctx, mirror, checkout, c1))
	check(t, os.MkdirAll(filepath.Join(checkout, ".venv"), 0o755))
	check(t, os.WriteFile(filepath.Join(checkout, ".venv", "pyvenv.cfg"), nil, 0o644))
	files, err := g.TrackedFiles(ctx, checkout)
	check(t, err)
	check(t, WritePyrightConfig(checkout, files, true))
	wantEqual(t, "generated", readFile(t, checkout, "pyrightconfig.json"), pyrightConfigContent)

	// The generated file is not a change to a tracked file.
	wantEqual(t, "tracked changes", runGit(t, checkout, "status", "--porcelain", "--untracked-files=no"), "")

	// A commit that changes a source file only: the generated file is not in
	// the diff the dependency logic reads.
	c2 := commit(map[string]string{"a.py": "x = 2\n"})
	check(t, g.Sync(ctx, mirror, checkout, c2))
	changed, err := g.ChangedFiles(ctx, checkout, c1, c2)
	check(t, err)
	wantEqual(t, "changed files", changed, []string{"a.py"})
	wantEqual(t, "the generated file survives the checkout", readFile(t, checkout, "pyrightconfig.json"), pyrightConfigContent)

	// The next commit tracks pyrightconfig.json.
	c3 := commit(map[string]string{"pyrightconfig.json": `{"typeCheckingMode": "off"}` + "\n"})
	check(t, g.Sync(ctx, mirror, checkout, c3))
	have, err := g.CheckoutCommit(ctx, checkout)
	check(t, err)
	wantEqual(t, "checkout commit", have, c3)
	changed, err = g.ChangedFiles(ctx, checkout, c2, c3)
	check(t, err)
	wantEqual(t, "changed files", changed, []string{"pyrightconfig.json"})
	files, err = g.TrackedFiles(ctx, checkout)
	check(t, err)
	check(t, WritePyrightConfig(checkout, files, true))
	wantEqual(t, "the repository's file wins", strings.TrimSpace(readFile(t, checkout, "pyrightconfig.json")), `{"typeCheckingMode": "off"}`)
	wantEqual(t, "tracked changes", runGit(t, checkout, "status", "--porcelain", "--untracked-files=no"), "")
}

func TestWritePyrightConfig_TrackedDirectoryAtThePathIsKept(t *testing.T) {
	dir := venvCheckout(t)
	check(t, os.MkdirAll(pyrightFile(dir), 0o755))
	check(t, os.WriteFile(filepath.Join(pyrightFile(dir), "x.json"), []byte("tracked"), 0o644))
	check(t, WritePyrightConfig(dir, []string{"requirements.txt", "pyrightconfig.json/x.json"}, true))
	wantEqual(t, "the tracked file", readFile(t, dir, "pyrightconfig.json/x.json"), "tracked")
}
