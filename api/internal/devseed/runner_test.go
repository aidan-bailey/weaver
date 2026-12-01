package devseed

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type stubStage struct {
	name string
	run  func(ctx context.Context, state *State) error
}

func (s *stubStage) Name() string { return s.name }
func (s *stubStage) Run(ctx context.Context, state *State) error {
	if s.run != nil {
		return s.run(ctx, state)
	}
	return nil
}

func testActor() *model.AuthInfo {
	return &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "admin@weaver.local",
		GlobalRole: model.RoleAdmin,
	}
}

func TestDefaultOptions_Valid(t *testing.T) {
	opts := DefaultOptions()
	if err := opts.Validate(); err != nil {
		t.Fatalf("DefaultOptions().Validate() unexpected error: %v", err)
	}
	if opts.Namespaces != 2 || opts.ReposPerNamespace != 2 || opts.ProjectsPerNamespace != 2 || opts.TasksPerProject != 8 || opts.Seed != 42 {
		t.Fatalf("unexpected defaults: %+v", opts)
	}
}

func TestOptions_Validate_NegativeCounts(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Options)
	}{
		{"negative namespaces", func(o *Options) { o.Namespaces = -1 }},
		{"negative repos", func(o *Options) { o.ReposPerNamespace = -1 }},
		{"negative projects", func(o *Options) { o.ProjectsPerNamespace = -1 }},
		{"negative tasks", func(o *Options) { o.TasksPerProject = -1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := DefaultOptions()
			tc.edit(&opts)
			if err := opts.Validate(); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestParseStageFilter(t *testing.T) {
	if got := ParseStageFilter(""); got != nil {
		t.Fatalf("expected nil for empty input, got %v", got)
	}
	if got := ParseStageFilter(" ,  , "); got != nil {
		t.Fatalf("expected nil for blank segments, got %v", got)
	}
	got := ParseStageFilter(" namespaces, ,tasks ")
	want := []string{"namespaces", "tasks"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRunner_Run_OrderedAndFiltered(t *testing.T) {
	var order []string
	r := NewRunner(
		&stubStage{name: "namespaces", run: func(_ context.Context, _ *State) error {
			order = append(order, "namespaces")
			return nil
		}},
		&stubStage{name: "projects", run: func(_ context.Context, _ *State) error {
			order = append(order, "projects")
			return nil
		}},
		&stubStage{name: "tasks", run: func(_ context.Context, _ *State) error {
			order = append(order, "tasks")
			return nil
		}},
	)

	if _, err := r.Run(context.Background(), testActor(), DefaultOptions()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Join(order, ",") != "namespaces,projects,tasks" {
		t.Fatalf("expected full order namespaces,projects,tasks, got %v", order)
	}

	order = nil
	opts := DefaultOptions()
	opts.Only = []string{"projects"}
	if _, err := r.Run(context.Background(), testActor(), opts); err != nil {
		t.Fatalf("unexpected error with Only filter: %v", err)
	}
	if strings.Join(order, ",") != "projects" {
		t.Fatalf("expected only [projects], got %v", order)
	}
}

func TestRunner_Run_UnknownOnlyStage(t *testing.T) {
	called := false
	r := NewRunner(
		&stubStage{name: "namespaces", run: func(_ context.Context, _ *State) error {
			called = true
			return nil
		}},
		&stubStage{name: "projects"},
	)

	opts := DefaultOptions()
	opts.Only = []string{"bogus"}
	_, err := r.Run(context.Background(), testActor(), opts)
	if err == nil {
		t.Fatal("expected error for unknown stage, got nil")
	}
	if called {
		t.Fatal("stage Run should not be invoked when Only contains unknown stage")
	}
	if !strings.Contains(err.Error(), "bogus") || !strings.Contains(err.Error(), "namespaces") {
		t.Fatalf("expected error to mention 'bogus' and valid stages, got %q", err.Error())
	}
}

func TestRunner_Run_ZeroCountsAndDeterministicSeed(t *testing.T) {
	var seq1, seq2 []int
	makeRunner := func(out *[]int) *Runner {
		return NewRunner(&stubStage{
			name: "sample",
			run: func(_ context.Context, state *State) error {
				if state.ReposByNamespace == nil {
					return errors.New("ReposByNamespace should be initialized")
				}
				for range 5 {
					*out = append(*out, state.Rand.IntN(1000))
				}
				return nil
			},
		})
	}

	opts := Options{Seed: 77} // all counts zero
	if err := opts.Validate(); err != nil {
		t.Fatalf("zero counts should validate, got %v", err)
	}

	actor := testActor()
	if _, err := makeRunner(&seq1).Run(context.Background(), actor, opts); err != nil {
		t.Fatalf("run 1 failed: %v", err)
	}
	if _, err := makeRunner(&seq2).Run(context.Background(), actor, opts); err != nil {
		t.Fatalf("run 2 failed: %v", err)
	}
	for i := range seq1 {
		if seq1[i] != seq2[i] {
			t.Fatalf("non-deterministic sequence: %v vs %v", seq1, seq2)
		}
	}
}

func TestRunner_Run_PropagatesStageError(t *testing.T) {
	boom := errors.New("db down")
	secondCalled := false
	r := NewRunner(
		&stubStage{name: "first", run: func(_ context.Context, _ *State) error { return boom }},
		&stubStage{name: "second", run: func(_ context.Context, _ *State) error {
			secondCalled = true
			return nil
		}},
	)

	_, err := r.Run(context.Background(), testActor(), DefaultOptions())
	if !errors.Is(err, boom) {
		t.Fatalf("expected wrapped boom error, got %v", err)
	}
	if secondCalled {
		t.Fatal("second stage should not run after first fails")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = NewRunner(&stubStage{name: "first"}).Run(ctx, testActor(), DefaultOptions())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
