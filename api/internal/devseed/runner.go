package devseed

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// Options configures a mock data seeding run.
type Options struct {
	Seed                 int64
	Namespaces           int
	ReposPerNamespace    int
	ProjectsPerNamespace int
	TasksPerProject      int
	Only                 []string
}

// DefaultOptions returns sensible default counts and a fixed seed for dev seeding.
func DefaultOptions() Options {
	return Options{
		Seed:                 42,
		Namespaces:           2,
		ReposPerNamespace:    2,
		ProjectsPerNamespace: 2,
		TasksPerProject:      8,
	}
}

// Validate checks that all option counts are non-negative.
func (o Options) Validate() error {
	if o.Namespaces < 0 {
		return fmt.Errorf("namespaces count must be non-negative (got %d)", o.Namespaces)
	}
	if o.ReposPerNamespace < 0 {
		return fmt.Errorf("repos count must be non-negative (got %d)", o.ReposPerNamespace)
	}
	if o.ProjectsPerNamespace < 0 {
		return fmt.Errorf("projects count must be non-negative (got %d)", o.ProjectsPerNamespace)
	}
	if o.TasksPerProject < 0 {
		return fmt.Errorf("tasks count must be non-negative (got %d)", o.TasksPerProject)
	}
	return nil
}

// ParseStageFilter splits a comma-separated list of stage names, trimming whitespace
// and dropping empty entries. Returns nil when no stages are specified.
func ParseStageFilter(raw string) []string {
	var stages []string
	for part := range strings.SplitSeq(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			stages = append(stages, trimmed)
		}
	}
	return stages
}

// SeededProject pairs a seeded project with its namespace and assigned repository IDs.
type SeededProject struct {
	Namespace model.Namespace
	Project   model.Project
	RepoIDs   []uuid.UUID
}

// State holds shared seeding context and accumulates created records across stages.
type State struct {
	Options          Options
	Rand             *rand.Rand
	Actor            *model.AuthInfo
	Namespaces       []model.Namespace
	ReposByNamespace map[uuid.UUID][]model.SourceRepo
	Projects         []SeededProject
	WorkItems        []model.WorkItem
}

// Stage represents one composable unit of mock data seeding.
type Stage interface {
	Name() string
	Run(ctx context.Context, state *State) error
}

// Runner executes an ordered pipeline of seeding stages.
type Runner struct {
	stages []Stage
}

// NewRunner creates a Runner that executes the given stages in order.
func NewRunner(stages ...Stage) *Runner {
	return &Runner{stages: stages}
}

// Run validates options, initializes deterministic state, and runs selected stages in order.
func (r *Runner) Run(ctx context.Context, actor *model.AuthInfo, opts Options) (*State, error) {
	if actor == nil {
		return nil, errors.New("actor is required")
	}
	if err := opts.Validate(); err != nil {
		return nil, fmt.Errorf("validating seed options: %w", err)
	}

	selected, err := r.selectStages(opts.Only)
	if err != nil {
		return nil, err
	}

	seed := uint64(opts.Seed)
	state := &State{
		Options:          opts,
		Rand:             rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)),
		Actor:            actor,
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	for _, stage := range r.stages {
		if selected != nil && !selected[stage.Name()] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("before stage %s: %w", stage.Name(), err)
		}

		log.Ctx(ctx).Info().Str("stage", stage.Name()).Msg("running seed stage")
		if err := stage.Run(ctx, state); err != nil {
			return nil, fmt.Errorf("running seed stage %s: %w", stage.Name(), err)
		}
		log.Ctx(ctx).Info().Str("stage", stage.Name()).Msg("completed seed stage")
	}

	return state, nil
}

// ValidateStageNames checks that every name in only is present in validNames.
func ValidateStageNames(only []string, validNames []string) error {
	if len(only) == 0 {
		return nil
	}
	known := make(map[string]bool, len(validNames))
	for _, name := range validNames {
		known[name] = true
	}
	for _, name := range only {
		if !known[name] {
			return fmt.Errorf("unknown stage %q (valid stages: %s)", name, strings.Join(validNames, ", "))
		}
	}
	return nil
}

func (r *Runner) selectStages(only []string) (map[string]bool, error) {
	if len(only) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(r.stages))
	for _, st := range r.stages {
		names = append(names, st.Name())
	}
	if err := ValidateStageNames(only, names); err != nil {
		return nil, err
	}
	selected := make(map[string]bool, len(only))
	for _, name := range only {
		selected[name] = true
	}
	return selected, nil
}
