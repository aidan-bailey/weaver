package codeintel

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// The commands the planner pins. They were checked against uv 0.13.0 and
// npm 10 (see deps.go for what each flag keeps repository code from doing).
var (
	goDownload     = []string{"go", "mod", "download"}
	npmCI          = []string{"npm", "ci", "--ignore-scripts", "--git=/nonexistent/git"}
	npmInstall     = []string{"npm", "install", "--ignore-scripts", "--no-package-lock", "--git=/nonexistent/git"}
	uvVenv         = []string{"uv", "venv", "--clear", "--no-config", ".venv"}
	uvPyproject    = []string{"uv", "pip", "install", "--python", ".venv", "--only-binary", ":all:", "--no-config", "--no-sources", "-r", "pyproject.toml"}
	uvRequirements = []string{"uv", "pip", "install", "--python", ".venv", "--only-binary", ":all:", "--no-config", "-r", "requirements.txt"}
)

func TestPlanSteps(t *testing.T) {
	files := []string{
		"go.mod", "api/go.mod",
		"vendored/go.mod", "vendored/vendor/modules.txt",
		"web/package.json", "web/package-lock.json",
		"tools/package.json",
		"pyproject.toml",
		"svc/requirements.txt",
		"node_modules/x/package.json",
		"a/b/c/d/go.mod",
		"vendor/go.mod", "testdata/go.mod", ".hidden/go.mod", "x/.venv/pyproject.toml", "x/testdata/package.json",
	}
	want := []Step{
		{Kind: "go", Dir: ".", Commands: [][]string{goDownload}, Manifests: []string{"go.mod", "go.sum"}},
		{Kind: "go", Dir: "api", Commands: [][]string{goDownload}, Manifests: []string{"api/go.mod", "api/go.sum"}},
		{Kind: "node", Dir: "tools", Commands: [][]string{npmInstall}, Manifests: []string{"tools/package.json", "tools/package-lock.json"}},
		{Kind: "node", Dir: "web", Commands: [][]string{npmCI}, Manifests: []string{"web/package.json", "web/package-lock.json"}},
		{Kind: "python", Dir: ".", Commands: [][]string{uvVenv, uvPyproject}, Manifests: []string{"pyproject.toml"}},
		{Kind: "python", Dir: "svc", Commands: [][]string{uvVenv, uvRequirements}, Manifests: []string{"svc/requirements.txt"}},
	}
	got := PlanSteps(files)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("PlanSteps =\n%+v\nwant\n%+v", got, want)
	}
}

func TestPlanSteps_Python(t *testing.T) {
	t.Run("pyproject", func(t *testing.T) {
		got := PlanSteps([]string{"pyproject.toml"})
		if len(got) != 1 || !reflect.DeepEqual(got[0].Commands, [][]string{uvVenv, uvPyproject}) {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("requirements", func(t *testing.T) {
		got := PlanSteps([]string{"requirements.txt"})
		if len(got) != 1 || !reflect.DeepEqual(got[0].Commands, [][]string{uvVenv, uvRequirements}) {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("both in one directory plan one step that uses pyproject.toml", func(t *testing.T) {
		got := PlanSteps([]string{"requirements.txt", "pyproject.toml", "uv.lock"})
		want := []Step{{Kind: "python", Dir: ".", Commands: [][]string{uvVenv, uvPyproject},
			Manifests: []string{"pyproject.toml", "uv.lock"}}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("uv.lock beside a nested manifest", func(t *testing.T) {
		got := PlanSteps([]string{"svc/requirements.txt", "svc/uv.lock", "uv.lock"})
		if len(got) != 1 || !slices.Equal(got[0].Manifests, []string{"svc/requirements.txt", "svc/uv.lock"}) {
			t.Errorf("got %+v", got)
		}
	})
}

func TestPlanSteps_Limits(t *testing.T) {
	cases := []struct {
		name  string
		files []string
		want  int
	}{
		{"three directories deep is planned", []string{"a/b/c/go.mod"}, 1},
		{"four directories deep is not", []string{"a/b/c/d/go.mod"}, 0},
		{"vendored module is skipped", []string{"go.mod", "vendor/modules.txt"}, 0},
		{"vendor beside another directory's module is not a skip", []string{"a/go.mod", "b/vendor/modules.txt"}, 1},
		{"a manifest named like a directory is not one", []string{"go.mod/x", "package.json.bak"}, 0},
		{"no files", nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PlanSteps(tc.files); len(got) != tc.want {
				t.Errorf("PlanSteps(%v) = %+v, want %d steps", tc.files, got, tc.want)
			}
		})
	}
}

// recorder is a directory of fake `go`, `npm` and `uv` scripts, the PATH an
// Installer under test is given. Each call appends its working directory,
// arguments and environment to a log; it fails while a fail-<name> marker
// exists and sleeps while a slow-<name> marker does.
type recorder struct {
	pathEnv string
	log     string
	markers string
}

func newRecorder(t *testing.T) *recorder {
	t.Helper()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skipf("sleep is not installed: %v", err)
	}
	mkdir, err := exec.LookPath("mkdir")
	if err != nil {
		t.Skipf("mkdir is not installed: %v", err)
	}
	r := &recorder{pathEnv: t.TempDir(), markers: t.TempDir()}
	r.log = filepath.Join(t.TempDir(), "calls.log")
	for _, name := range []string{"go", "npm", "uv"} {
		script := fmt.Sprintf(`#!/bin/sh
{
  printf 'CALL\t%[1]s\t%%s\t%%s\n' "$(pwd)" "$*"
  export -p | while read -r line; do printf 'ENV\t%[1]s\t%%s\n' "$line"; done
} >> %[2]q
case "$1" in venv) %[6]q -p .venv && : > .venv/pyvenv.cfg ;; esac
if [ -e %[3]q ]; then echo "boom from %[1]s" >&2; exit 1; fi
if [ -e %[4]q ]; then exec %[5]q 30; fi
exit 0
`, name, r.log, filepath.Join(r.markers, "fail-"+name), filepath.Join(r.markers, "slow-"+name), sleep, mkdir)
		if err := os.WriteFile(filepath.Join(r.pathEnv, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (r *recorder) marker(t *testing.T, kind, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.markers, kind+"-"+name), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// call is one recorded installer invocation.
type call struct {
	tool string
	dir  string // relative to the checkout
	args string
}

func (r *recorder) lines(prefix string) [][]string {
	b, err := os.ReadFile(r.log)
	if err != nil {
		return nil
	}
	var out [][]string
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Split(l, "\t"); f[0] == prefix {
			out = append(out, f[1:])
		}
	}
	return out
}

func (r *recorder) calls(checkout string) []call {
	var out []call
	for _, f := range r.lines("CALL") {
		rel, err := filepath.Rel(checkout, f[1])
		if err != nil {
			rel = f[1]
		}
		out = append(out, call{tool: f[0], dir: filepath.ToSlash(rel), args: f[2]})
	}
	return out
}

func (r *recorder) env() string {
	var b strings.Builder
	for _, f := range r.lines("ENV") {
		b.WriteString(strings.Join(f, " ") + "\n")
	}
	return b.String()
}

// runFixture is an Installer over a recorder and a checkout with the files
// of a small repository: a Go module, a Node package with a lockfile and a
// Python project.
type runFixture struct {
	rec      *recorder
	checkout string
	inst     *Installer
	logs     *bytes.Buffer
	steps    []Step
}

var allKinds = []string{"go", "node", "python"}

func newRunFixture(t *testing.T) *runFixture {
	t.Helper()
	f := &runFixture{rec: newRecorder(t), checkout: t.TempDir(), logs: &bytes.Buffer{}}
	f.inst = NewInstaller(f.rec.pathEnv, t.TempDir(), t.TempDir(), zerolog.New(f.logs))
	if err := os.MkdirAll(filepath.Join(f.checkout, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.steps = PlanSteps([]string{"go.mod", "web/package.json", "web/package-lock.json", "pyproject.toml"})
	if len(f.steps) != 3 {
		t.Fatalf("fixture plans %d steps, want 3", len(f.steps))
	}
	return f
}

func (f *runFixture) run(ctx context.Context, changed []string, last DepResult) DepResult {
	return f.inst.Run(ctx, f.checkout, f.steps, changed, last)
}

func allOK() DepResult { return DepResult{"go": "ok", "node": "ok", "python": "ok"} }

func TestRun_Results(t *testing.T) {
	t.Run("all succeed", func(t *testing.T) {
		f := newRunFixture(t)
		got := f.run(bg, nil, nil)
		if !reflect.DeepEqual(got, allOK()) {
			t.Errorf("result = %v", got)
		}
		want := []call{
			{"go", ".", "mod download"},
			{"npm", "web", "ci --ignore-scripts --git=/nonexistent/git"},
			{"uv", ".", "venv --clear --no-config .venv"},
			{"uv", ".", "pip install --python .venv --only-binary :all: --no-config --no-sources -r pyproject.toml"},
		}
		if got := f.rec.calls(f.checkout); !reflect.DeepEqual(got, want) {
			t.Errorf("calls = %v, want %v", got, want)
		}
	})

	t.Run("npm failing fails node and the others still run", func(t *testing.T) {
		f := newRunFixture(t)
		f.rec.marker(t, "fail", "npm")
		got := f.run(bg, nil, nil)
		want := DepResult{"go": "ok", "node": "failed", "python": "ok"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("result = %v, want %v", got, want)
		}
		var tools []string
		for _, c := range f.rec.calls(f.checkout) {
			tools = append(tools, c.tool)
		}
		if want := []string{"go", "npm", "uv", "uv"}; !slices.Equal(tools, want) {
			t.Errorf("tools run = %v, want %v", tools, want)
		}
	})

	t.Run("a failed command stops its step, not the run", func(t *testing.T) {
		f := newRunFixture(t)
		f.rec.marker(t, "fail", "uv")
		got := f.run(bg, nil, nil)
		if got["python"] != "failed" || got["go"] != "ok" || got["node"] != "ok" {
			t.Errorf("result = %v", got)
		}
		n := 0
		for _, c := range f.rec.calls(f.checkout) {
			if c.tool == "uv" {
				n++
			}
		}
		if n != 1 {
			t.Errorf("uv ran %d times, want 1 (venv failed, so pip install must not run)", n)
		}
	})

	t.Run("a kind with no step is skipped", func(t *testing.T) {
		f := newRunFixture(t)
		f.steps = PlanSteps([]string{"go.mod"})
		got := f.run(bg, nil, nil)
		want := DepResult{"go": "ok", "node": "skipped", "python": "skipped"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("result = %v, want %v", got, want)
		}
	})

	t.Run("no steps at all", func(t *testing.T) {
		f := newRunFixture(t)
		f.steps = nil
		got := f.run(bg, nil, allOK())
		want := DepResult{"go": "skipped", "node": "skipped", "python": "skipped"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("result = %v, want %v", got, want)
		}
	})

	t.Run("one failing step fails its kind, the kind's other step still runs", func(t *testing.T) {
		f := newRunFixture(t)
		if err := os.MkdirAll(filepath.Join(f.checkout, "api"), 0o755); err != nil {
			t.Fatal(err)
		}
		f.steps = PlanSteps([]string{"go.mod", "api/go.mod"})
		// A directory that is gone makes only that step fail.
		f.steps[0].Dir = "missing"
		got := f.run(bg, nil, nil)
		if got["go"] != "failed" {
			t.Errorf("result = %v", got)
		}
		calls := f.rec.calls(f.checkout)
		if len(calls) != 1 || calls[0].dir != "api" {
			t.Errorf("calls = %v, want only the api step", calls)
		}
	})

	t.Run("a step directory outside the checkout fails", func(t *testing.T) {
		f := newRunFixture(t)
		f.steps = []Step{{Kind: "go", Dir: "../elsewhere", Commands: [][]string{goDownload}}}
		if got := f.run(bg, nil, nil); got["go"] != "failed" {
			t.Errorf("result = %v", got)
		}
		if n := len(f.rec.calls(f.checkout)); n != 0 {
			t.Errorf("%d calls ran", n)
		}
	})

	t.Run("an installer missing from the installer's PATH fails", func(t *testing.T) {
		f := newRunFixture(t)
		if err := os.Remove(filepath.Join(f.rec.pathEnv, "npm")); err != nil {
			t.Fatal(err)
		}
		if got := f.run(bg, nil, nil); got["node"] != "failed" || got["go"] != "ok" {
			t.Errorf("result = %v", got)
		}
	})

	t.Run("an empty command fails", func(t *testing.T) {
		f := newRunFixture(t)
		f.steps = []Step{{Kind: "go", Dir: ".", Commands: [][]string{{}}}}
		if got := f.run(bg, nil, nil); got["go"] != "failed" {
			t.Errorf("result = %v", got)
		}
	})
}

func TestRun_SkipsUnchanged(t *testing.T) {
	t.Run("only the step whose manifest changed runs", func(t *testing.T) {
		f := newRunFixture(t)
		got := f.run(bg, []string{"web/package-lock.json", "README.md"}, allOK())
		if !reflect.DeepEqual(got, allOK()) {
			t.Errorf("result = %v", got)
		}
		want := []call{{"npm", "web", "ci --ignore-scripts --git=/nonexistent/git"}}
		if got := f.rec.calls(f.checkout); !reflect.DeepEqual(got, want) {
			t.Errorf("calls = %v, want %v", got, want)
		}
	})

	t.Run("a failed kind runs again though nothing changed", func(t *testing.T) {
		f := newRunFixture(t)
		last := allOK()
		last["go"] = "failed"
		got := f.run(bg, nil, last)
		if !reflect.DeepEqual(got, allOK()) {
			t.Errorf("result = %v", got)
		}
		want := []call{{"go", ".", "mod download"}}
		if got := f.rec.calls(f.checkout); !reflect.DeepEqual(got, want) {
			t.Errorf("calls = %v, want %v", got, want)
		}
	})

	t.Run("a kind that was skipped runs once it has a step", func(t *testing.T) {
		f := newRunFixture(t)
		last := DepResult{"go": "ok", "node": "ok", "python": "skipped"}
		f.run(bg, nil, last)
		calls := f.rec.calls(f.checkout)
		if len(calls) != 2 || calls[0].tool != "uv" {
			t.Errorf("calls = %v, want the two python commands", calls)
		}
	})

	t.Run("a nil last runs everything", func(t *testing.T) {
		f := newRunFixture(t)
		f.run(bg, nil, nil)
		if n := len(f.rec.calls(f.checkout)); n != 4 {
			t.Errorf("%d calls, want 4", n)
		}
	})

	t.Run("nothing changed and everything ok runs nothing", func(t *testing.T) {
		f := newRunFixture(t)
		got := f.run(bg, nil, allOK())
		if !reflect.DeepEqual(got, allOK()) || len(f.rec.calls(f.checkout)) != 0 {
			t.Errorf("result = %v, calls = %v", got, f.rec.calls(f.checkout))
		}
	})

	t.Run("a step that fails again keeps its kind failed", func(t *testing.T) {
		f := newRunFixture(t)
		f.rec.marker(t, "fail", "go")
		last := allOK()
		last["go"] = "failed"
		if got := f.run(bg, nil, last); got["go"] != "failed" || got["node"] != "ok" {
			t.Errorf("result = %v", got)
		}
	})

	t.Run("a changed manifest reruns only its own step of the kind", func(t *testing.T) {
		f := newRunFixture(t)
		f.steps = PlanSteps([]string{"go.mod", "api/go.mod"})
		if err := os.MkdirAll(filepath.Join(f.checkout, "api"), 0o755); err != nil {
			t.Fatal(err)
		}
		f.run(bg, []string{"api/go.sum"}, allOK())
		calls := f.rec.calls(f.checkout)
		if len(calls) != 1 || calls[0].dir != "api" {
			t.Errorf("calls = %v, want only api", calls)
		}
	})
}

func TestRun_Timeout(t *testing.T) {
	f := newRunFixture(t)
	f.inst.timeout = 300 * time.Millisecond
	f.rec.marker(t, "slow", "npm")
	start := time.Now()
	got := f.run(bg, nil, nil)
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("run took %v; the sleeping installer was not killed", elapsed)
	}
	if got["node"] != "failed" || got["go"] != "ok" || got["python"] != "ok" {
		t.Errorf("result = %v", got)
	}
}

func TestRun_CancelledContext(t *testing.T) {
	f := newRunFixture(t)
	f.steps = append(f.steps, PlanSteps([]string{"tools/package.json"})...)
	ctx, cancel := context.WithCancel(bg)
	cancel()
	got := f.run(ctx, nil, nil)
	if !reflect.DeepEqual(got, DepResult{"go": "failed", "node": "failed", "python": "failed"}) {
		t.Errorf("result = %v", got)
	}
	if n := len(f.rec.calls(f.checkout)); n != 0 {
		t.Errorf("%d calls ran under a cancelled context", n)
	}

	t.Run("a kind with no step stays skipped, and a finished kind keeps its result", func(t *testing.T) {
		f := newRunFixture(t)
		f.steps = PlanSteps([]string{"go.mod"})
		ctx, cancel := context.WithCancel(bg)
		cancel()
		got := f.run(ctx, nil, DepResult{"go": "ok"})
		if !reflect.DeepEqual(got, DepResult{"go": "ok", "node": "skipped", "python": "skipped"}) {
			t.Errorf("result = %v", got)
		}
	})
}

func TestChildEnv(t *testing.T) {
	env := childEnv("/opt/bin:/usr/bin", "/home/s", "/var/cache")
	want := []string{
		"PATH=/opt/bin:/usr/bin",
		"HOME=/home/s",
		"GOMODCACHE=/var/cache/gomod",
		"GOCACHE=/var/cache/gobuild",
		"GOFLAGS=-modcacherw",
		"GOTOOLCHAIN=auto",
		"npm_config_cache=/var/cache/npm",
		"UV_CACHE_DIR=/var/cache/uv",
		"LC_ALL=C",
	}
	slices.Sort(env)
	slices.Sort(want)
	if !slices.Equal(env, want) {
		t.Errorf("childEnv =\n%v\nwant\n%v", env, want)
	}
}

func TestRun_ChildEnvironment(t *testing.T) {
	t.Setenv("SERENA_TOKEN", "secret-token-value")
	t.Setenv("WEAVER_UNRELATED", "leak-marker")
	f := newRunFixture(t)
	f.run(bg, nil, nil)
	env := f.rec.env()
	if env == "" {
		t.Fatal("no environment was recorded")
	}
	for _, leaked := range []string{"SERENA_TOKEN", "secret-token-value", "WEAVER_UNRELATED", "leak-marker"} {
		if strings.Contains(env, leaked) {
			t.Errorf("a child's environment holds %q:\n%s", leaked, env)
		}
	}
	for _, want := range []string{"GOFLAGS", "-modcacherw", "GOTOOLCHAIN", "npm_config_cache", "UV_CACHE_DIR", "GOMODCACHE"} {
		if !strings.Contains(env, want) {
			t.Errorf("a child's environment lacks %q:\n%s", want, env)
		}
	}
}

func TestRun_UsesTheInstallersOwnPath(t *testing.T) {
	// A go on the test process's PATH must not be found when the installer's
	// PATH has none.
	f := newRunFixture(t)
	if err := os.Remove(filepath.Join(f.rec.pathEnv, "go")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", f.rec.pathEnv+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := lookPathIn(f.rec.pathEnv, "go"); err == nil {
		t.Skip("a go binary is in the recorder directory")
	}
	if got := f.run(bg, nil, nil); got["go"] != "failed" {
		t.Errorf("result = %v", got)
	}
}

func TestRun_LogsFailureOutputTail(t *testing.T) {
	f := newRunFixture(t)
	f.rec.marker(t, "fail", "npm")
	f.run(bg, nil, nil)
	logs := f.logs.String()
	for _, want := range []string{`"kind":"node"`, `"dir":"web"`, "boom from npm", `"duration"`} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %s:\n%s", want, logs)
		}
	}
	if !strings.Contains(logs, `"kind":"go"`) {
		t.Errorf("a successful step is not logged:\n%s", logs)
	}
}

func TestTailBuffer(t *testing.T) {
	b := &tailBuffer{max: 8}
	for _, s := range []string{"abc", "defgh", "ijk"} {
		if n, err := b.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
	if got := b.String(); got != "defghijk"[len("defghijk")-8:] {
		t.Errorf("tail = %q", got)
	}
	if n, _ := b.Write(bytes.Repeat([]byte("x"), 100)); n != 100 || b.String() != "xxxxxxxx" {
		t.Errorf("a long write keeps the last bytes: %q", b.String())
	}
}

func TestCheckRequirements(t *testing.T) {
	write := func(t *testing.T, files map[string]string) string {
		t.Helper()
		root := t.TempDir()
		for name, body := range files {
			p := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	cases := []struct {
		name  string
		files map[string]string
		bad   bool
	}{
		{"plain requirements", map[string]string{"requirements.txt": "requests==2.0\n# -e .\nflask>=1 # -e .\n--hash=sha256:abc\n"}, false},
		{"empty", map[string]string{"requirements.txt": ""}, false},
		{"options that are not editable", map[string]string{"requirements.txt": "--extra-index-url https://x.example/simple\n--only-binary :none:\n"}, false},
		{"-e with a space", map[string]string{"requirements.txt": "a\n-e .\n"}, true},
		{"-e attached", map[string]string{"requirements.txt": "-e.\n"}, true},
		{"-e with indentation", map[string]string{"requirements.txt": "a\n   -e ./pkg\n"}, true},
		{"--editable", map[string]string{"requirements.txt": "--editable=./pkg\n"}, true},
		{"--editable with a space", map[string]string{"requirements.txt": "--editable ./pkg\n"}, true},
		{"-e after a line continuation", map[string]string{"requirements.txt": "a \\\n  --hash=x\n-e .\n"}, true},
		{"editable in an included file", map[string]string{"requirements.txt": "-r base.txt\n", "base.txt": "-e .\n"}, true},
		{"editable in a nested directory's include", map[string]string{"requirements.txt": "-r reqs/base.txt\n", "reqs/base.txt": "-r more.txt\n", "reqs/more.txt": "--editable .\n"}, true},
		{"editable in a constraint file", map[string]string{"requirements.txt": "-c cons.txt\n", "cons.txt": "-e .\n"}, true},
		{"--requirement=", map[string]string{"requirements.txt": "--requirement=base.txt\n", "base.txt": "-e .\n"}, true},
		{"-r attached", map[string]string{"requirements.txt": "-rbase.txt\n", "base.txt": "-e .\n"}, true},
		{"clean include", map[string]string{"requirements.txt": "-r base.txt\n", "base.txt": "a\n"}, false},
		{"include that escapes the checkout", map[string]string{"requirements.txt": "-r ../outside.txt\n"}, true},
		{"absolute include", map[string]string{"requirements.txt": "-r /etc/passwd\n"}, true},
		{"remote include", map[string]string{"requirements.txt": "-r https://example.com/r.txt\n"}, true},
		{"missing include", map[string]string{"requirements.txt": "-r nothere.txt\n"}, true},
		{"include cycle", map[string]string{"requirements.txt": "-r requirements.txt\n"}, true},
		{"missing file", map[string]string{}, true},
		{"include without a path", map[string]string{"requirements.txt": "-r\n"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := write(t, tc.files)
			err := checkRequirements(root, "requirements.txt")
			if tc.bad && err == nil {
				t.Error("want an error")
			}
			if !tc.bad && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestRun_RefusesEditableRequirements(t *testing.T) {
	f := newRunFixture(t)
	f.steps = PlanSteps([]string{"requirements.txt"})
	if err := os.WriteFile(filepath.Join(f.checkout, "requirements.txt"), []byte("-e .\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := f.run(bg, nil, nil); got["python"] != "failed" {
		t.Errorf("result = %v", got)
	}
	if n := len(f.rec.calls(f.checkout)); n != 0 {
		t.Errorf("uv ran %d times for a requirements file with an editable install", n)
	}
	if !strings.Contains(f.logs.String(), "editable") {
		t.Errorf("the refusal is not logged:\n%s", f.logs.String())
	}

	t.Run("a clean requirements file installs", func(t *testing.T) {
		f := newRunFixture(t)
		f.steps = PlanSteps([]string{"requirements.txt"})
		if err := os.WriteFile(filepath.Join(f.checkout, "requirements.txt"), []byte("requests\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := f.run(bg, nil, nil); got["python"] != "ok" || len(f.rec.calls(f.checkout)) != 2 {
			t.Errorf("result = %v, calls = %v", got, f.rec.calls(f.checkout))
		}
	})
}

// An installer empties and fills node_modules and .venv, so a link at either
// (or at a directory on the way to it) would let a repository make it work on
// another checkout, the cache or the home. Git checks tracked links out as
// plain files, so a link can only appear by another route; the installer
// refuses it all the same.
func TestRun_RefusesALinkWhereItWouldInstall(t *testing.T) {
	for name, tc := range map[string]struct {
		link, kind string
		files      []string
	}{
		"node_modules":  {link: "web/node_modules", kind: "node", files: []string{"web/package.json", "web/package-lock.json"}},
		".venv":         {link: ".venv", kind: "python", files: []string{"pyproject.toml"}},
		"a step's dir":  {link: "web", kind: "node", files: []string{"web/package.json"}},
		"a venv in sub": {link: "py/.venv", kind: "python", files: []string{"py/requirements.txt"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t)
			f.steps = PlanSteps(tc.files)
			canary := t.TempDir()
			if err := os.WriteFile(filepath.Join(canary, "keep"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(f.checkout, filepath.FromSlash(tc.link))
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.link == "web" {
				if err := os.RemoveAll(link); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(canary, link); err != nil {
				t.Fatal(err)
			}
			if tc.kind == "python" {
				if err := os.WriteFile(filepath.Join(f.checkout, filepath.FromSlash(tc.files[0])), []byte("requests\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			if got := f.run(bg, nil, nil); got[tc.kind] != "failed" {
				t.Errorf("result = %v, want %s failed", got, tc.kind)
			}
			if n := len(f.rec.calls(f.checkout)); n != 0 {
				t.Errorf("an installer ran %d times with a link in its way: %v", n, f.rec.calls(f.checkout))
			}
			if !strings.Contains(f.logs.String(), "symbolic link") {
				t.Errorf("the refusal is not logged:\n%s", f.logs.String())
			}
			if _, err := os.Stat(filepath.Join(canary, "keep")); err != nil {
				t.Errorf("the link's target was touched: %v", err)
			}
		})
	}
}

// TestRun_RealUvIgnoresRepositoryInterpreter runs the planned `uv venv` with
// the real uv over a checkout that names a program as its interpreter, three
// ways uv reads one (.python-version, uv.toml, pyproject.toml), and asserts
// the program never runs. It needs uv and a python3 on the machine, and skips
// without them; the other tests use recorder scripts instead.
func TestRun_RealUvIgnoresRepositoryInterpreter(t *testing.T) {
	uv, err := exec.LookPath("uv")
	if err != nil {
		t.Skip("uv is not installed")
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	pathEnv := filepath.Dir(uv) + string(os.PathListSeparator) + filepath.Dir(py)

	for name, files := range map[string]map[string]string{
		".python-version": {".python-version": "./evil\n"},
		"uv.toml":         {"uv.toml": "[pip]\npython = \"./evil\"\n"},
		"pyproject.toml": {"pyproject.toml": "[project]\nname = \"t\"\nversion = \"1\"\ndependencies = []\n" +
			"[tool.uv.pip]\npython = \"./evil\"\n"},
	} {
		t.Run(name, func(t *testing.T) {
			checkout, marker := t.TempDir(), filepath.Join(t.TempDir(), "ran")
			files["evil"] = fmt.Sprintf("#!/bin/sh\necho ran > %q\nexit 1\n", marker)
			if _, ok := files["pyproject.toml"]; !ok {
				files["pyproject.toml"] = "[project]\nname = \"t\"\nversion = \"1\"\ndependencies = []\n"
			}
			for n, body := range files {
				mode := os.FileMode(0o644)
				if n == "evil" {
					mode = 0o755
				}
				if err := os.WriteFile(filepath.Join(checkout, n), []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			steps := PlanSteps([]string{"pyproject.toml"})
			steps[0].Commands = steps[0].Commands[:1] // the venv command only: no network
			inst := NewInstaller(pathEnv, t.TempDir(), t.TempDir(), zerolog.Nop())
			got := inst.Run(bg, checkout, steps, nil, nil)
			if _, err := os.Stat(marker); err == nil {
				t.Error("uv ran the repository's program")
			}
			if got["python"] != "ok" {
				t.Errorf("result = %v; uv venv should succeed with the machine's python", got)
			}
		})
	}
}
