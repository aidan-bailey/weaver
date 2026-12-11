package codeintel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

// The dependency kinds, and the values of a DepResult.
const (
	kindGo     = "go"
	kindNode   = "node"
	kindPython = "python"

	depOK      = "ok"
	depFailed  = "failed"
	depSkipped = "skipped"
)

var depKinds = []string{kindGo, kindNode, kindPython}

const (
	// stepTimeout bounds one step (all of its commands).
	stepTimeout = 10 * time.Minute
	// maxPlanDepth is how many directories below the checkout root a
	// manifest may sit and still be planned.
	maxPlanDepth = 3
	// failureTail is how much of a failed step's output is logged.
	failureTail = 2048
	// maxRequirementsFile bounds a requirements file read for the editable
	// check; a real one is a few KiB.
	maxRequirementsFile = 4 << 20
	// maxIncludeDepth bounds `-r` nesting (and so cycles) in that check.
	maxIncludeDepth = 8
)

// Step is the download of one directory's dependencies. Dir is relative to
// the checkout, Commands run in order there (the first failure ends the
// step), and Manifests are the tracked paths whose change reruns the step.
type Step struct {
	Kind      string
	Dir       string
	Commands  [][]string
	Manifests []string
}

// DepResult is the outcome per kind: ok (ran, or carried from an earlier
// successful run), failed, or skipped (the repository has nothing of that
// kind).
type DepResult map[string]string

// The installers run over a repository the supervisor does not trust, so a
// command may only fetch and unpack, never run what a repository ships. Each
// flag below closes a way a repository could otherwise run code; all were
// checked against uv 0.13.0 and npm 10 with a repository that tried.
//
//   - go mod download compiles and runs nothing.
//   - npm: --ignore-scripts stops install scripts, but npm still runs the
//     `prepare` script of a git dependency, and a project .npmrc may name
//     any program as the git command. --git points npm at a git that does
//     not exist, which fails a repository with git dependencies instead of
//     running them (the command line outranks the project's .npmrc).
//   - uv --only-binary :all: refuses source distributions and source trees,
//     the PEP 517 build backends a repository names. It does not stop an
//     editable install (`-e .` in a requirements file builds the project
//     whatever the flag), so checkRequirements refuses those files first,
//     and --no-sources ignores `[tool.uv.sources]` editable path sources in
//     a pyproject.toml.
//   - uv --no-config (on venv and pip install): uv otherwise reads the
//     repository's .python-version, uv.toml and pyproject.toml [tool.uv] /
//     [tool.uv.pip], and each can name a program (`./evil`) that uv then
//     runs to ask for its version. With the flag none is read.
//   - uv venv --clear: without it uv queries a tracked .venv/bin/python
//     (the repository's own executable) and refuses to replace a venv left
//     by an earlier run.
const npmGit = "--git=/nonexistent/git"

// PlanSteps plans the dependency downloads for a checkout from the paths it
// tracks (slash-separated, relative to its root). Directories under
// node_modules, vendor, testdata or a dot-directory, and manifests more than
// three directories deep, are left alone, as is a Go module that vendors its
// dependencies. The order is Go, Node, Python, then by directory.
func PlanSteps(files []string) []Step {
	tracked := make(map[string]bool, len(files))
	for _, f := range files {
		tracked[f] = true
	}
	var steps []Step
	for _, f := range files {
		dir, name := path.Split(f)
		dir = path.Clean(dir) // "" becomes "."
		if !plannable(dir) {
			continue
		}
		at := func(n string) string { return path.Join(dir, n) }
		switch name {
		case "go.mod":
			if tracked[at("vendor/modules.txt")] {
				continue
			}
			steps = append(steps, Step{
				Kind: kindGo, Dir: dir,
				Commands:  [][]string{{"go", "mod", "download"}},
				Manifests: []string{at("go.mod"), at("go.sum")},
			})
		case "package.json":
			install := []string{"npm", "install", "--ignore-scripts", "--no-package-lock", npmGit}
			if tracked[at("package-lock.json")] {
				install = []string{"npm", "ci", "--ignore-scripts", npmGit}
			}
			steps = append(steps, Step{
				Kind: kindNode, Dir: dir,
				Commands:  [][]string{install},
				Manifests: []string{at("package.json"), at("package-lock.json")},
			})
		case "pyproject.toml", "requirements.txt":
			if name == "requirements.txt" && tracked[at("pyproject.toml")] {
				continue // the pyproject's step covers the directory
			}
			install := []string{"uv", "pip", "install", "--python", ".venv", "--only-binary", ":all:", "--no-config", "-r", name}
			if name == "pyproject.toml" {
				install = slices.Insert(install, 8, "--no-sources")
			}
			manifests := []string{at(name)}
			if tracked[at("uv.lock")] {
				manifests = append(manifests, at("uv.lock"))
			}
			steps = append(steps, Step{
				Kind: kindPython, Dir: dir,
				Commands:  [][]string{{"uv", "venv", "--clear", "--no-config", ".venv"}, install},
				Manifests: manifests,
			})
		}
	}
	slices.SortFunc(steps, func(a, b Step) int {
		if c := slices.Index(depKinds, a.Kind) - slices.Index(depKinds, b.Kind); c != 0 {
			return c
		}
		return strings.Compare(a.Dir, b.Dir)
	})
	return steps
}

// plannable reports whether a manifest in dir (slash-separated, "." for the
// root) is one to install: shallow enough, and in no directory that holds
// vendored, fixture or tool-state files.
func plannable(dir string) bool {
	if dir == "." {
		return true
	}
	segments := strings.Split(dir, "/")
	if len(segments) > maxPlanDepth {
		return false
	}
	for _, s := range segments {
		if s == "node_modules" || s == "vendor" || s == "testdata" || strings.HasPrefix(s, ".") {
			return false
		}
	}
	return true
}

// Installer runs the planned steps with an environment built from scratch,
// so nothing in the supervisor's own environment (its token included) reaches
// an installer.
type Installer struct {
	pathEnv  string
	home     string
	cacheDir string
	timeout  time.Duration
	logger   zerolog.Logger
}

// NewInstaller returns an Installer whose children get pathEnv as their PATH
// and home as their HOME, and keep their caches under cacheDir.
func NewInstaller(pathEnv, home, cacheDir string, logger zerolog.Logger) *Installer {
	return &Installer{pathEnv: pathEnv, home: home, cacheDir: cacheDir, timeout: stepTimeout, logger: logger}
}

// childEnv is the whole environment of an installer: nothing is inherited.
// Go may fetch a newer toolchain (GOTOOLCHAIN=auto, verified against the
// checksum database) and keeps its module cache writable so it can be
// cleaned up.
func childEnv(pathEnv, home, cacheDir string) []string {
	return []string{
		"PATH=" + pathEnv,
		"HOME=" + home,
		"GOMODCACHE=" + filepath.Join(cacheDir, "gomod"),
		"GOCACHE=" + filepath.Join(cacheDir, "gobuild"),
		"GOFLAGS=-modcacherw",
		"GOTOOLCHAIN=auto",
		"npm_config_cache=" + filepath.Join(cacheDir, "npm"),
		"UV_CACHE_DIR=" + filepath.Join(cacheDir, "uv"),
		"LC_ALL=C",
	}
}

// Run executes the steps that need it and returns the result per kind. A step
// needs to run when any of its manifests is in changed, or last has no
// successful result for its kind (including a nil last). A failed command
// fails its step, not the run. A kind is failed when any step that ran
// failed, ok when it has steps and none failed, and skipped when it has none.
// When ctx ends, the steps not yet run are failed and Run returns what it has.
func (i *Installer) Run(ctx context.Context, checkoutDir string, steps []Step, changed []string, last DepResult) DepResult {
	result := DepResult{}
	for _, kind := range depKinds {
		status := depSkipped
		for _, step := range steps {
			if step.Kind != kind {
				continue
			}
			if status == depSkipped {
				status = depOK
			}
			if last != nil && last[kind] == depOK && !slices.ContainsFunc(step.Manifests, func(m string) bool { return slices.Contains(changed, m) }) {
				continue
			}
			if ctx.Err() != nil || !i.runStep(ctx, checkoutDir, step) {
				status = depFailed
			}
		}
		result[kind] = status
	}
	return result
}

// runStep runs one step's commands and reports whether all succeeded. It logs
// the step's kind, directory and duration, and a failure's reason and the end
// of its output.
func (i *Installer) runStep(ctx context.Context, checkoutDir string, step Step) bool {
	start := time.Now()
	out := &tailBuffer{max: failureTail}
	err := i.runCommands(ctx, checkoutDir, step, out)
	log := i.logger.With().Str("kind", step.Kind).Str("dir", step.Dir).Dur("duration", time.Since(start)).Logger()
	if err != nil {
		log.Warn().Err(err).Str("output", out.String()).Msg("dependency step failed")
		return false
	}
	log.Info().Msg("dependency step finished")
	return true
}

func (i *Installer) runCommands(ctx context.Context, checkoutDir string, step Step, out io.Writer) error {
	if !filepath.IsLocal(filepath.FromSlash(step.Dir)) {
		return fmt.Errorf("step directory %q is outside the checkout", step.Dir)
	}
	dir := filepath.Join(checkoutDir, filepath.FromSlash(step.Dir))
	if err := refuseLinks(checkoutDir, step); err != nil {
		return err
	}
	if step.Kind == kindPython {
		if err := checkStepRequirements(dir, step); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, i.timeout)
	defer cancel()
	for _, argv := range step.Commands {
		if len(argv) == 0 {
			return errors.New("empty command")
		}
		if err := i.runCommand(ctx, dir, argv, out); err != nil {
			return fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
		}
	}
	return nil
}

// refuseLinks fails a step when a symbolic link stands where its installer
// would empty or fill a directory: the step's own directory or one above it
// inside the checkout, node_modules for npm, .venv for uv. npm ci removes what
// is in node_modules and uv venv --clear replaces .venv, so a link would send
// either to another checkout, the cache or the home. Git checks tracked links
// out as plain files, so this is the second line, for a link that arrives
// by any other route.
func refuseLinks(checkoutDir string, step Step) error {
	rels := []string{}
	at := ""
	for _, seg := range strings.Split(step.Dir, "/") {
		if seg == "." {
			continue
		}
		at = path.Join(at, seg)
		rels = append(rels, at)
	}
	switch step.Kind {
	case kindNode:
		rels = append(rels, path.Join(step.Dir, "node_modules"))
	case kindPython:
		rels = append(rels, path.Join(step.Dir, ".venv"))
	}
	for _, rel := range rels {
		fi, err := os.Lstat(filepath.Join(checkoutDir, filepath.FromSlash(rel)))
		if err != nil {
			continue // absent, or unreadable for the installer to report
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link; an installer would work through it", rel)
		}
	}
	return nil
}

func (i *Installer) runCommand(ctx context.Context, dir string, argv []string, out io.Writer) error {
	bin, err := lookPathIn(i.pathEnv, argv[0])
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin, argv[1:]...)
	cmd.Dir = dir
	cmd.Env = childEnv(i.pathEnv, i.home, i.cacheDir)
	// An installer's helper that outlives the kill must not hold the pipes open.
	cmd.WaitDelay = 5 * time.Second
	ownGroup(cmd)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%w: %w", ctx.Err(), err)
		}
		return err
	}
	return nil
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	buf []byte
	max int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) >= b.max {
		b.buf = append(b.buf[:0], p[len(p)-b.max:]...)
		return n, nil
	}
	if over := len(b.buf) + len(p) - b.max; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
	}
	b.buf = append(b.buf, p...)
	return n, nil
}

func (b *tailBuffer) String() string { return string(b.buf) }

// checkStepRequirements runs checkRequirements on the requirements file a
// Python step installs with `-r`, which is not a pyproject.toml.
func checkStepRequirements(dir string, step Step) error {
	for _, argv := range step.Commands {
		for j, a := range argv {
			if a == "-r" && j+1 < len(argv) && path.Base(argv[j+1]) != "pyproject.toml" {
				return checkRequirements(dir, argv[j+1])
			}
		}
	}
	return nil
}

// checkRequirements refuses a requirements file (or one it includes with -r
// or -c) that asks for an editable install. uv builds an editable project
// with the build backend the repository names even when it may build no
// source distribution, which is the one way a requirements file runs code
// that --only-binary does not stop. rel is slash-separated and relative to
// root; an include that leaves root, is remote or cannot be read is refused,
// since it could hide one.
func checkRequirements(root, rel string) error {
	return checkRequirementsFile(root, rel, 0)
}

func checkRequirementsFile(root, rel string, depth int) error {
	if depth > maxIncludeDepth {
		return fmt.Errorf("%s: includes nested more than %d deep", rel, maxIncludeDepth)
	}
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return fmt.Errorf("%s: outside the checkout", rel)
	}
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return fmt.Errorf("reading requirements file: %w", err)
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, maxRequirementsFile+1))
	if err != nil {
		return fmt.Errorf("reading %s: %w", rel, err)
	}
	if len(body) > maxRequirementsFile {
		return fmt.Errorf("%s: larger than %d bytes", rel, maxRequirementsFile)
	}
	for _, line := range requirementLines(string(body)) {
		switch {
		case strings.HasPrefix(line, "-e") || strings.HasPrefix(line, "--editable"):
			return fmt.Errorf("%s: an editable install runs the project's build backend (%q)", rel, line)
		case strings.HasPrefix(line, "-r") || strings.HasPrefix(line, "-c") ||
			strings.HasPrefix(line, "--requirement") || strings.HasPrefix(line, "--constraint"):
			include := includeTarget(line)
			if include == "" || strings.Contains(include, "://") || path.IsAbs(include) {
				return fmt.Errorf("%s: include %q cannot be checked", rel, line)
			}
			if err := checkRequirementsFile(root, path.Join(path.Dir(rel), include), depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// includeTarget is the file named by a -r, -c, --requirement or --constraint
// line, in any of the forms pip takes (`-r f`, `-rf`, `--requirement f`,
// `--requirement=f`).
func includeTarget(line string) string {
	rest := line[2:] // -r or -c
	for _, long := range []string{"--requirement", "--constraint"} {
		if after, ok := strings.CutPrefix(line, long); ok {
			rest = after
		}
	}
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest), "="))
}

// requirementLines splits a requirements file into its logical lines: a
// trailing backslash joins the next line, a # at the start of a line or after
// whitespace starts a comment, and blank lines are dropped.
func requirementLines(body string) []string {
	var lines []string
	var cur strings.Builder
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		if cut, ok := commentStart(raw); ok {
			raw = raw[:cut]
		}
		if joined, ok := strings.CutSuffix(raw, "\\"); ok {
			cur.WriteString(joined)
			continue
		}
		cur.WriteString(raw)
		if line := strings.TrimSpace(cur.String()); line != "" {
			lines = append(lines, line)
		}
		cur.Reset()
	}
	if line := strings.TrimSpace(cur.String()); line != "" {
		lines = append(lines, line)
	}
	return lines
}

func commentStart(line string) (int, bool) {
	for j := 0; j < len(line); j++ {
		if line[j] == '#' && (j == 0 || line[j-1] == ' ' || line[j-1] == '\t') {
			return j, true
		}
	}
	return 0, false
}
