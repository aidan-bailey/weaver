package codeintel

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

// AllowedTools is the whole tool list an instance may serve, sorted: three
// read-only code navigation tools. An instance whose MCP tool list differs is
// never served.
var AllowedTools = []string{"find_referencing_symbols", "find_symbol", "get_symbols_overview"}

// InstanceSpec describes one Serena instance: the repository checkout it
// reads, the directory that is its SERENA_HOME (the supervisor's, not the
// repository's), and the language servers it starts, main language first.
type InstanceSpec struct {
	ID        uuid.UUID
	Checkout  string
	Home      string
	Languages []string
	// LanguageServersDir, when set, is a directory of language servers fetched
	// ahead of time (what Serena keeps in SERENA_HOME/language_servers); the
	// instance's home links to it, so an instance finds them instead of
	// downloading them again. It must exist.
	LanguageServersDir string
}

// serenaConfig is SERENA_HOME/serena_config.yml. The interface is "tools": the
// default, REPL, is a tool that executes Python.
type serenaConfig struct {
	AgentInterface           string   `yaml:"agent_interface"`
	WebDashboard             bool     `yaml:"web_dashboard"`
	WebDashboardOpenOnLaunch bool     `yaml:"web_dashboard_open_on_launch"`
	GuiLogWindow             bool     `yaml:"gui_log_window"`
	BaseModes                []string `yaml:"base_modes"`
	DefaultModes             []string `yaml:"default_modes"`
	Projects                 []string `yaml:"projects"`
}

// serenaContext is the context file: fixed_tools replaces Serena's default
// tool set, so the excluded and optional lists stay empty.
type serenaContext struct {
	Description           string   `yaml:"description"`
	Prompt                string   `yaml:"prompt"`
	ExcludedTools         []string `yaml:"excluded_tools"`
	IncludedOptionalTools []string `yaml:"included_optional_tools"`
	FixedTools            []string `yaml:"fixed_tools"`
	SingleProject         bool     `yaml:"single_project"`
}

// serenaProject is <checkout>/.serena/project.yml. It carries no
// activation_command, excluded_tools, included_optional_tools or modes: the
// instance's tool set comes from the context file alone.
type serenaProject struct {
	ProjectName               string   `yaml:"project_name"`
	LanguageServers           []string `yaml:"language_servers"`
	ReadOnly                  bool     `yaml:"read_only"`
	IgnoreAllFilesInGitignore bool     `yaml:"ignore_all_files_in_gitignore"`
	IgnoredPaths              []string `yaml:"ignored_paths"`
	AgentInterface            string   `yaml:"agent_interface"`
}

// ignoredPaths keeps vendored code out of Serena's index, at the root and in
// nested packages of a monorepo (gitignore syntax: a pattern with a slash in
// it is anchored to the root).
var ignoredPaths = []string{"vendor/**", "node_modules/**", "**/vendor/**", "**/node_modules/**"}

const (
	serenaConfigFile  = "serena_config.yml"
	serenaContextFile = "weaver-context.yml"
)

// WriteSerenaFiles writes the three files that configure one instance and
// returns the context file's path. It rewrites them all on every call:
// Serena may have changed serena_config.yml (it registers projects), and the
// repository may hold its own .serena/project.yml, with an activation_command
// that runs a shell command, or a project.local.yml that overrides any key.
// Nothing a repository holds configures Serena: the project file is replaced,
// the local one deleted, and a .serena that is not a plain directory (a
// committed symlink to somewhere else) is replaced by one.
func WriteSerenaFiles(spec InstanceSpec) (contextPath string, err error) {
	if spec.Checkout == "" || spec.Home == "" {
		return "", errors.New("instance spec needs a checkout and a home directory")
	}
	if len(spec.Languages) == 0 {
		return "", errors.New("instance spec needs at least one language")
	}
	if err := os.MkdirAll(spec.Home, 0o700); err != nil {
		return "", fmt.Errorf("creating serena home: %w", err)
	}
	if err := linkLanguageServers(spec); err != nil {
		return "", err
	}
	contextPath = filepath.Join(spec.Home, serenaContextFile)
	if err := writeYAML(filepath.Join(spec.Home, serenaConfigFile), 0o600, serenaConfig{
		AgentInterface: "tools",
		BaseModes:      []string{"no-memories"},
		DefaultModes:   []string{},
		Projects:       []string{},
	}); err != nil {
		return "", err
	}
	if err := writeYAML(contextPath, 0o600, serenaContext{
		Description:           "Weaver code intelligence: three read-only tools over one repository",
		ExcludedTools:         []string{},
		IncludedOptionalTools: []string{},
		FixedTools:            AllowedTools,
		SingleProject:         true,
	}); err != nil {
		return "", err
	}

	dir := filepath.Join(spec.Checkout, ".serena")
	// Lstat does not follow a symlink, so a link to a directory is not IsDir.
	if fi, err := os.Lstat(dir); err == nil && !fi.IsDir() {
		if err := os.RemoveAll(dir); err != nil {
			return "", fmt.Errorf("removing the repository's .serena: %w", err)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("creating .serena: %w", err)
	}
	// RemoveAll removes a symlink itself, never what it points at.
	for _, name := range []string{"project.local.yml", "project.yml"} {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return "", fmt.Errorf("removing the repository's %s: %w", name, err)
		}
	}
	if err := writeYAML(filepath.Join(dir, "project.yml"), 0o644, serenaProject{
		ProjectName:               spec.ID.String(),
		LanguageServers:           spec.Languages,
		ReadOnly:                  true,
		IgnoreAllFilesInGitignore: true,
		IgnoredPaths:              ignoredPaths,
		AgentInterface:            "tools",
	}); err != nil {
		return "", err
	}
	return contextPath, nil
}

// languageServersName is where Serena keeps its language servers under its home.
const languageServersName = "language_servers"

// linkLanguageServers makes <home>/language_servers a symlink to
// spec.LanguageServersDir, replacing whatever else is there (an earlier run's
// own downloads). It does nothing when the spec has no such directory.
func linkLanguageServers(spec InstanceSpec) error {
	if spec.LanguageServersDir == "" {
		return nil
	}
	if fi, err := os.Stat(spec.LanguageServersDir); err != nil || !fi.IsDir() {
		// A dangling link would make Serena's own makedirs fail, later and obscurely.
		return fmt.Errorf("language servers directory %q is not a directory: %v", spec.LanguageServersDir, err)
	}
	link := filepath.Join(spec.Home, languageServersName)
	if to, err := os.Readlink(link); err == nil && to == spec.LanguageServersDir {
		return nil
	}
	if err := os.RemoveAll(link); err != nil {
		return fmt.Errorf("replacing %s: %w", languageServersName, err)
	}
	if err := os.Symlink(spec.LanguageServersDir, link); err != nil {
		return fmt.Errorf("linking %s: %w", languageServersName, err)
	}
	return nil
}

// writeYAML writes v as YAML to path, creating it new when it does not exist
// (a file Serena has rewritten is truncated).
func writeYAML(path string, perm os.FileMode, v any) error {
	b, err := yaml.Marshal(v)
	if err != nil {
		return fmt.Errorf("encoding %s: %w", filepath.Base(path), err)
	}
	if err := os.WriteFile(path, b, perm); err != nil {
		return fmt.Errorf("writing %s: %w", filepath.Base(path), err)
	}
	return nil
}

// SerenaArgv is the command line of one instance: Serena's MCP server over
// streamable HTTP, on loopback, with the one project and the context file.
func SerenaArgv(bin string, spec InstanceSpec, contextPath string, port int) []string {
	return []string{
		bin, "start-mcp-server",
		"--transport", "streamable-http",
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--project", spec.Checkout,
		"--context", contextPath,
	}
}
