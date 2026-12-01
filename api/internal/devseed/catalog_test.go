package devseed

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
)

var (
	testNamespaceSlugRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,29}$`)
	testProjectKeyRe    = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,4}$`)
)

func newTestRNG(seed uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
}

func TestPickNamespaceSpecs_ValidAndDeterministic(t *testing.T) {
	if got := PickNamespaceSpecs(newTestRNG(1), 0); len(got) != 0 {
		t.Fatalf("expected empty slice for count=0, got %d", len(got))
	}

	specsA := PickNamespaceSpecs(newTestRNG(42), 5)
	specsB := PickNamespaceSpecs(newTestRNG(42), 5)
	if len(specsA) != 5 {
		t.Fatalf("expected 5 specs, got %d", len(specsA))
	}

	seen := make(map[string]bool, 5)
	for i, sp := range specsA {
		if sp != specsB[i] {
			t.Fatalf("spec %d not deterministic: %+v vs %+v", i, sp, specsB[i])
		}
		if !testNamespaceSlugRe.MatchString(sp.Slug) {
			t.Fatalf("invalid namespace slug %q", sp.Slug)
		}
		if seen[sp.Slug] {
			t.Fatalf("duplicate namespace slug %q", sp.Slug)
		}
		seen[sp.Slug] = true
		if sp.DisplayName == "" {
			t.Fatalf("empty display name for slug %q", sp.Slug)
		}
		if !model.ValidNamespaceIcons[sp.Icon] {
			t.Fatalf("invalid namespace icon %q", sp.Icon)
		}
		if !model.ValidNamespaceColors[sp.Color] {
			t.Fatalf("invalid namespace color %q", sp.Color)
		}
	}
}

func TestPickRepoSpecs_GenericURLs(t *testing.T) {
	if got := PickRepoSpecs(newTestRNG(1), "acme", 0); len(got) != 0 {
		t.Fatalf("expected empty slice for count=0, got %d", len(got))
	}

	specs := PickRepoSpecs(newTestRNG(42), "acme", 6)
	if len(specs) != 6 {
		t.Fatalf("expected 6 repo specs, got %d", len(specs))
	}

	urls := make(map[string]bool, 6)
	for _, r := range specs {
		if !strings.HasPrefix(r.URL, "https://git.weaver.local/acme/") || strings.HasSuffix(r.URL, ".git") {
			t.Fatalf("unexpected generic repo URL %q (expected normalized URL without .git)", r.URL)
		}
		if urls[r.URL] {
			t.Fatalf("duplicate repo URL %q", r.URL)
		}
		urls[r.URL] = true
		if strings.TrimSpace(r.Name) == "" {
			t.Fatalf("empty repo name for %q", r.URL)
		}
	}
}

func TestPickProjectSpecs_KeysAndCollisionAvoidance(t *testing.T) {
	if got := PickProjectSpecs(newTestRNG(1), "acme", 0, nil); len(got) != 0 {
		t.Fatalf("expected empty slice for count=0, got %d", len(got))
	}

	used := map[string]bool{
		"CORE": true,
		"WEB":  true,
		"API":  true,
	}
	specs := PickProjectSpecs(newTestRNG(42), "acme", 30, used)
	if len(specs) != 30 {
		t.Fatalf("expected 30 project specs, got %d", len(specs))
	}

	reserved := map[string]bool{"API": true, "SYS": true, "ADMIN": true, "NEW": true, "ALL": true}
	for _, p := range specs {
		if !testProjectKeyRe.MatchString(p.Key) {
			t.Fatalf("invalid project key %q", p.Key)
		}
		if p.Key == "CORE" || p.Key == "WEB" {
			t.Fatalf("picked pre-used project key %q", p.Key)
		}
		if reserved[p.Key] {
			t.Fatalf("picked reserved project key %q", p.Key)
		}
		if strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.Description) == "" {
			t.Fatalf("empty project name/description: %+v", p)
		}
	}
}

func TestPickWorkItemSpec_VariedFields(t *testing.T) {
	types := make(map[string]bool)
	priorities := make(map[string]bool)
	statuses := make(map[string]bool)

	rng := newTestRNG(42)
	for i := range 12 {
		spec := PickWorkItemSpec(rng, "CORE", i)
		if strings.TrimSpace(spec.Title) == "" || strings.TrimSpace(spec.Description) == "" {
			t.Fatalf("item %d missing title or description: %+v", i, spec)
		}
		if len(spec.Labels) == 0 {
			t.Fatalf("item %d expected at least one label", i)
		}
		types[spec.Type] = true
		priorities[spec.Priority] = true
		statuses[spec.TargetStatus] = true
	}

	for _, wantType := range []string{model.WorkItemTypeTask, model.WorkItemTypeBug, model.WorkItemTypeEpic} {
		if !types[wantType] {
			t.Fatalf("expected work item type %q across 12 items, got %v", wantType, types)
		}
	}
	for _, wantPrio := range []string{model.PriorityCritical, model.PriorityHigh, model.PriorityMedium, model.PriorityLow} {
		if !priorities[wantPrio] {
			t.Fatalf("expected priority %q across 12 items, got %v", wantPrio, priorities)
		}
	}
	for _, wantStatus := range []string{"backlog", "open", "in_progress", "done"} {
		if !statuses[wantStatus] {
			t.Fatalf("expected target status %q across 12 items, got %v", wantStatus, statuses)
		}
	}
}
