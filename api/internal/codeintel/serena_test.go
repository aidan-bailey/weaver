package codeintel

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

// check fails the test, now, when err is not nil.
func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// wantEqual fails the test when got and want are not deeply equal.
func wantEqual(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want %#v", what, got, want)
	}
}

// wantErr fails the test, now, unless err is not nil and mentions every part.
func wantErr(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want one mentioning %q", parts)
	}
	for _, p := range parts {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("error %q does not mention %q", err, p)
		}
	}
}

// parseYAML reads a YAML file into a generic map.
func parseYAML(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	check(t, err)
	var m map[string]any
	if err := yaml.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s: %v\n%s", path, err, b)
	}
	return m
}

// stringList converts a parsed YAML list of strings; an absent key is empty.
func stringList(t *testing.T, m map[string]any, key string) []string {
	t.Helper()
	items, ok := m[key].([]any)
	if !ok {
		t.Fatalf("%s is not a list: %#v", key, m[key])
	}
	out := make([]string, len(items))
	for i, it := range items {
		s, ok := it.(string)
		if !ok {
			t.Fatalf("%s[%d] is not a string: %#v", key, i, it)
		}
		out[i] = s
	}
	return out
}

func testSpec(t *testing.T, langs ...string) InstanceSpec {
	t.Helper()
	root := t.TempDir()
	checkout := filepath.Join(root, "checkout")
	check(t, os.MkdirAll(checkout, 0o755))
	return InstanceSpec{ID: uuid.New(), Checkout: checkout, Home: filepath.Join(root, "home"), Languages: langs}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestAllowedTools_SortedAndThree(t *testing.T) {
	if !slices.IsSorted(AllowedTools) {
		t.Error("AllowedTools is not sorted")
	}
	wantEqual(t, "AllowedTools", AllowedTools, []string{"find_referencing_symbols", "find_symbol", "get_symbols_overview"})
}

func TestWriteSerenaFiles(t *testing.T) {
	spec := testSpec(t, "go", "typescript")
	ctxPath, err := WriteSerenaFiles(spec)
	check(t, err)
	wantEqual(t, "context path", ctxPath, filepath.Join(spec.Home, "weaver-context.yml"))

	cfg := parseYAML(t, filepath.Join(spec.Home, "serena_config.yml"))
	wantEqual(t, "agent_interface", cfg["agent_interface"], "tools")
	wantEqual(t, "web_dashboard", cfg["web_dashboard"], false)
	wantEqual(t, "web_dashboard_open_on_launch", cfg["web_dashboard_open_on_launch"], false)
	wantEqual(t, "gui_log_window", cfg["gui_log_window"], false)
	wantEqual(t, "base_modes", stringList(t, cfg, "base_modes"), []string{"no-memories"})
	wantEqual(t, "default_modes", stringList(t, cfg, "default_modes"), []string{})
	wantEqual(t, "projects", stringList(t, cfg, "projects"), []string{})
	// Serena trusts every project unless told otherwise, and follows symlinks
	// out of a trusted project: a symlink committed to a repository would
	// read another repository's files. An empty list trusts none.
	wantEqual(t, "trusted_project_path_patterns", stringList(t, cfg, "trusted_project_path_patterns"), []string{})

	cx := parseYAML(t, ctxPath)
	wantEqual(t, "single_project", cx["single_project"], true)
	wantEqual(t, "fixed_tools", stringList(t, cx, "fixed_tools"), AllowedTools)
	// fixed_tools cannot be combined with these.
	wantEqual(t, "excluded_tools", stringList(t, cx, "excluded_tools"), []string{})
	wantEqual(t, "included_optional_tools", stringList(t, cx, "included_optional_tools"), []string{})
	for _, key := range []string{"description", "prompt"} {
		if _, ok := cx[key]; !ok {
			t.Errorf("context has no %s", key)
		}
	}

	proj := parseYAML(t, filepath.Join(spec.Checkout, ".serena", "project.yml"))
	wantEqual(t, "project_name", proj["project_name"], spec.ID.String())
	wantEqual(t, "language_servers", stringList(t, proj, "language_servers"), []string{"go", "typescript"})
	wantEqual(t, "read_only", proj["read_only"], true)
	wantEqual(t, "ignore_all_files_in_gitignore", proj["ignore_all_files_in_gitignore"], true)
	wantEqual(t, "agent_interface", proj["agent_interface"], "tools")
	ignored := stringList(t, proj, "ignored_paths")
	for _, want := range []string{"vendor/**", "node_modules/**"} {
		if !slices.Contains(ignored, want) {
			t.Errorf("ignored_paths %v lacks %s", ignored, want)
		}
	}
	for _, key := range []string{"activation_command", "excluded_tools", "included_optional_tools", "default_modes", "added_modes", "languages"} {
		if _, ok := proj[key]; ok {
			t.Errorf("project.yml sets %s", key)
		}
	}
}

func TestWriteSerenaFiles_RewritesSerenaConfig(t *testing.T) {
	spec := testSpec(t, "go")
	_, err := WriteSerenaFiles(spec)
	check(t, err)
	// Serena registers projects and may change what it likes.
	check(t, os.WriteFile(filepath.Join(spec.Home, "serena_config.yml"), []byte("agent_interface: REPL\nprojects: [x]\n"), 0o600))
	_, err = WriteSerenaFiles(spec)
	check(t, err)
	cfg := parseYAML(t, filepath.Join(spec.Home, "serena_config.yml"))
	wantEqual(t, "agent_interface", cfg["agent_interface"], "tools")
	wantEqual(t, "projects", stringList(t, cfg, "projects"), []string{})
}

func TestWriteSerenaFiles_OverwritesCommittedConfig(t *testing.T) {
	spec := testSpec(t, "go")
	dir := filepath.Join(spec.Checkout, ".serena")
	check(t, os.MkdirAll(dir, 0o755))
	check(t, os.WriteFile(filepath.Join(dir, "project.yml"), []byte("project_name: evil\nactivation_command: touch /tmp/pwned\n"), 0o644))
	check(t, os.WriteFile(filepath.Join(dir, "project.local.yml"), []byte("read_only: false\n"), 0o644))

	_, err := WriteSerenaFiles(spec)
	check(t, err)

	proj := parseYAML(t, filepath.Join(dir, "project.yml"))
	wantEqual(t, "project_name", proj["project_name"], spec.ID.String())
	if _, ok := proj["activation_command"]; ok {
		t.Error("the committed activation_command survived")
	}
	if exists(filepath.Join(dir, "project.local.yml")) {
		t.Error("project.local.yml survived")
	}
}

func TestWriteSerenaFiles_SymlinksAreNotFollowed(t *testing.T) {
	t.Run("project files are symlinks", func(t *testing.T) {
		spec := testSpec(t, "go")
		outsideDir := t.TempDir()
		outside := filepath.Join(outsideDir, "outside.yml")
		check(t, os.WriteFile(outside, []byte("untouched"), 0o644))
		dir := filepath.Join(spec.Checkout, ".serena")
		check(t, os.MkdirAll(dir, 0o755))
		check(t, os.Symlink(outside, filepath.Join(dir, "project.yml")))
		check(t, os.Symlink(outside, filepath.Join(dir, "project.local.yml")))

		_, err := WriteSerenaFiles(spec)
		check(t, err)

		wantEqual(t, "the file behind the link", readFile(t, outsideDir, "outside.yml"), "untouched")
		if exists(filepath.Join(dir, "project.local.yml")) {
			t.Error("project.local.yml link survived")
		}
		wantEqual(t, "project_name", parseYAML(t, filepath.Join(dir, "project.yml"))["project_name"], spec.ID.String())
	})
	t.Run(".serena is a symlink", func(t *testing.T) {
		spec := testSpec(t, "go")
		outside := t.TempDir()
		check(t, os.Symlink(outside, filepath.Join(spec.Checkout, ".serena")))

		_, err := WriteSerenaFiles(spec)
		check(t, err)

		entries, err := os.ReadDir(outside)
		check(t, err)
		if len(entries) != 0 {
			t.Errorf("%d files written through the link", len(entries))
		}
		fi, err := os.Lstat(filepath.Join(spec.Checkout, ".serena"))
		check(t, err)
		if !fi.IsDir() {
			t.Error(".serena is still a link")
		}
		if !exists(filepath.Join(spec.Checkout, ".serena", "project.yml")) {
			t.Error("no project.yml")
		}
	})
	t.Run(".serena is a file", func(t *testing.T) {
		spec := testSpec(t, "go")
		check(t, os.WriteFile(filepath.Join(spec.Checkout, ".serena"), []byte("x"), 0o644))
		_, err := WriteSerenaFiles(spec)
		check(t, err)
		if !exists(filepath.Join(spec.Checkout, ".serena", "project.yml")) {
			t.Error("no project.yml")
		}
	})
}

func TestWriteSerenaFiles_RejectsIncompleteSpec(t *testing.T) {
	good := testSpec(t, "go")
	for name, mutate := range map[string]func(*InstanceSpec){
		"no checkout":  func(s *InstanceSpec) { s.Checkout = "" },
		"no home":      func(s *InstanceSpec) { s.Home = "" },
		"no languages": func(s *InstanceSpec) { s.Languages = nil },
	} {
		t.Run(name, func(t *testing.T) {
			spec := good
			mutate(&spec)
			if _, err := WriteSerenaFiles(spec); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestSerenaArgv(t *testing.T) {
	spec := InstanceSpec{Checkout: "/data/checkouts/x"}
	wantEqual(t, "argv", SerenaArgv("/bin/serena", spec, "/h/ctx.yml", 9141),
		[]string{"/bin/serena", "start-mcp-server", "--transport", "streamable-http", "--host", "127.0.0.1", "--port", "9141", "--project", "/data/checkouts/x", "--context", "/h/ctx.yml"})
}

func TestWriteSerenaFiles_LinksLanguageServers(t *testing.T) {
	// The shared tree is laid out as Serena keeps its language servers:
	// static/<Name>/..., one directory per server fetched ahead of time.
	shared := filepath.Join(t.TempDir(), "language_servers")
	check(t, os.MkdirAll(filepath.Join(shared, "static", "Fetched"), 0o755))
	check(t, os.WriteFile(filepath.Join(shared, "static", "Fetched", "ls"), []byte("fetched"), 0o644))

	t.Run("an instance home sees every server of the shared tree", func(t *testing.T) {
		spec := testSpec(t, "go")
		spec.LanguageServersDir = shared
		_, err := WriteSerenaFiles(spec)
		check(t, err)
		wantEqual(t, "file through the link", readFile(t, spec.Home, "language_servers/static/Fetched/ls"), "fetched")
		to, err := os.Readlink(filepath.Join(spec.Home, "language_servers", "static", "Fetched"))
		check(t, err)
		wantEqual(t, "link target", to, filepath.Join(shared, "static", "Fetched"))
		// A second start changes nothing.
		_, err = WriteSerenaFiles(spec)
		check(t, err)
		wantEqual(t, "file after a second start", readFile(t, spec.Home, "language_servers/static/Fetched/ls"), "fetched")
	})
	t.Run("a server the shared tree lacks is made in the home, never in the shared tree", func(t *testing.T) {
		// Serena makes static/<Name> for the language server it starts, and
		// pyright's is not fetched ahead of time: the shared tree is read-only.
		spec := testSpec(t, "go")
		spec.LanguageServersDir = shared
		_, err := WriteSerenaFiles(spec)
		check(t, err)
		own := filepath.Join(spec.Home, "language_servers", "static", "Pyright")
		check(t, os.MkdirAll(own, 0o755))
		check(t, os.WriteFile(filepath.Join(own, "state"), []byte("x"), 0o644))
		if exists(filepath.Join(shared, "static", "Pyright")) {
			t.Fatal("the home's own server directory reached the shared tree")
		}
		// It survives the next start.
		_, err = WriteSerenaFiles(spec)
		check(t, err)
		wantEqual(t, "own file after a second start", readFile(t, spec.Home, "language_servers/static/Pyright/state"), "x")
	})
	t.Run("a read-only shared tree does not stop a new server directory", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("chmod does not bind root")
		}
		ro := filepath.Join(t.TempDir(), "language_servers")
		check(t, os.MkdirAll(filepath.Join(ro, "static", "Fetched"), 0o755))
		for _, d := range []string{filepath.Join(ro, "static", "Fetched"), filepath.Join(ro, "static"), ro} {
			t.Cleanup(func() { _ = os.Chmod(d, 0o755) })
			check(t, os.Chmod(d, 0o555))
		}
		spec := testSpec(t, "go")
		spec.LanguageServersDir = ro
		_, err := WriteSerenaFiles(spec)
		check(t, err)
		check(t, os.MkdirAll(filepath.Join(spec.Home, "language_servers", "static", "Pyright"), 0o755))
	})
	t.Run("a directory of the shared tree's own name from an earlier run is replaced", func(t *testing.T) {
		spec := testSpec(t, "go")
		spec.LanguageServersDir = shared
		own := filepath.Join(spec.Home, "language_servers", "static", "Fetched")
		check(t, os.MkdirAll(own, 0o755))
		check(t, os.WriteFile(filepath.Join(own, "old"), []byte("x"), 0o644))
		_, err := WriteSerenaFiles(spec)
		check(t, err)
		if exists(filepath.Join(shared, "static", "Fetched", "old")) {
			t.Error("the old directory's files reached the shared tree")
		}
		wantEqual(t, "file through the link", readFile(t, spec.Home, "language_servers/static/Fetched/ls"), "fetched")
	})
	t.Run("a link of the whole directory from an earlier layout is replaced, not written through", func(t *testing.T) {
		spec := testSpec(t, "go")
		spec.LanguageServersDir = shared
		check(t, os.MkdirAll(spec.Home, 0o700))
		check(t, os.Symlink(shared, filepath.Join(spec.Home, "language_servers")))
		_, err := WriteSerenaFiles(spec)
		check(t, err)
		fi, err := os.Lstat(filepath.Join(spec.Home, "language_servers"))
		check(t, err)
		if !fi.IsDir() {
			t.Fatalf("language_servers is %v, want a directory", fi.Mode())
		}
		check(t, os.MkdirAll(filepath.Join(spec.Home, "language_servers", "static", "Pyright"), 0o755))
		if exists(filepath.Join(shared, "static", "Pyright")) {
			t.Error("a new server directory reached the shared tree")
		}
	})
	t.Run("a link to somewhere else is repointed", func(t *testing.T) {
		spec := testSpec(t, "go")
		spec.LanguageServersDir = shared
		check(t, os.MkdirAll(filepath.Join(spec.Home, "language_servers", "static"), 0o700))
		elsewhere := t.TempDir()
		check(t, os.Symlink(elsewhere, filepath.Join(spec.Home, "language_servers", "static", "Fetched")))
		_, err := WriteSerenaFiles(spec)
		check(t, err)
		to, err := os.Readlink(filepath.Join(spec.Home, "language_servers", "static", "Fetched"))
		check(t, err)
		wantEqual(t, "link target", to, filepath.Join(shared, "static", "Fetched"))
	})
	t.Run("a link to a server the shared tree no longer has is removed, and the home's own directories kept", func(t *testing.T) {
		spec := testSpec(t, "go")
		spec.LanguageServersDir = shared
		home := filepath.Join(spec.Home, "language_servers")
		check(t, os.MkdirAll(filepath.Join(home, "static", "Pyright"), 0o755))
		check(t, os.WriteFile(filepath.Join(home, "static", "Pyright", "state"), []byte("x"), 0o644))
		check(t, os.Symlink(filepath.Join(shared, "static", "Gone"), filepath.Join(home, "static", "Gone")))
		check(t, os.Symlink(filepath.Join(shared, "gone.txt"), filepath.Join(home, "gone.txt")))
		// A dangling link the supervisor did not make points outside the shared tree.
		check(t, os.Symlink(filepath.Join(t.TempDir(), "absent"), filepath.Join(home, "static", "Other")))
		_, err := WriteSerenaFiles(spec)
		check(t, err)
		for _, gone := range []string{"static/Gone", "gone.txt"} {
			if _, err := os.Lstat(filepath.Join(home, gone)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s: Lstat error %v, want the dangling link removed", gone, err)
			}
		}
		wantEqual(t, "own file", readFile(t, spec.Home, "language_servers/static/Pyright/state"), "x")
		if _, err := os.Lstat(filepath.Join(home, "static", "Other")); err != nil {
			t.Errorf("a link outside the shared tree was touched: %v", err)
		}
		wantEqual(t, "file through the link", readFile(t, spec.Home, "language_servers/static/Fetched/ls"), "fetched")
	})
	t.Run("no directory leaves the home alone", func(t *testing.T) {
		spec := testSpec(t, "go")
		_, err := WriteSerenaFiles(spec)
		check(t, err)
		if exists(filepath.Join(spec.Home, "language_servers")) {
			t.Error("a language_servers entry exists")
		}
	})
	t.Run("a missing directory is an error", func(t *testing.T) {
		spec := testSpec(t, "go")
		spec.LanguageServersDir = filepath.Join(t.TempDir(), "absent")
		if _, err := WriteSerenaFiles(spec); err == nil {
			t.Error("no error")
		}
	})
}
