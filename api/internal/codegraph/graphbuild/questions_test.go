//go:build unix

package graphbuild

import (
	"context"
	_ "embed"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/codegraph"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
	"github.com/google/uuid"
)

// Embedded, so that the test's binary is all that scripts/ask-code-graphs.sh takes into the image.
//
//go:embed testdata/questions.json
var questionsJSON []byte

// question is one question to a repository's graph. Any of Names is a right answer, in a file
// whose path starts with Path; without names there is none.
type question struct {
	Repository, Question string
	Names                []string
	Path                 string
}

// place is where the first right answer stands in an answer, from 1, or 0 without one.
func (q question) place(g *codegraph.Graph, answer []int) int {
	return 1 + slices.IndexFunc(answer, func(n int) bool {
		return slices.Contains(q.Names, g.Nodes[n].Name) && strings.HasPrefix(g.Nodes[n].Path, q.Path)
	})
}

// TestQuestions builds the graphs of three real repositories and asks them real questions. Run it
// with scripts/ask-code-graphs.sh, after a graphify upgrade and after any change to how a graph
// is trimmed or a question answered. A lower score is a finding: never fit the numbers to it.
func TestQuestions(t *testing.T) {
	mirrors := os.Getenv("CODE_GRAPH_MIRRORS")
	if mirrors == "" {
		t.Skip("needs CODE_GRAPH_MIRRORS, a directory with bare clones: run scripts/ask-code-graphs.sh")
	}
	var asked struct {
		Commits  map[string]string
		Fifteen  []question
		FiftyTwo []question `json:"fifty_two"`
	}
	if err := json.Unmarshal(questionsJSON, &asked); err != nil {
		t.Fatal(err)
	}
	if len(asked.Commits) != 3 || len(asked.Fifteen) != 15 || len(asked.FiftyTwo) != 52 {
		t.Fatalf("%d commits and %d and %d questions, want 3, 15 and 52", len(asked.Commits), len(asked.Fifteen), len(asked.FiftyTwo))
	}

	root := t.TempDir()
	reader := gitmirror.NewReader(gitmirror.ReaderOptions{Root: root, Timeout: time.Minute})
	builder := New(reader, Options{Bin: os.Getenv("GRAPHIFY_BIN"), Root: os.Getenv("GRAPHIFY_ROOT"), TempDir: t.TempDir()})
	graphs := map[string]*codegraph.Graph{}
	for _, name := range slices.Sorted(maps.Keys(asked.Commits)) {
		id := uuid.New()
		if err := os.Symlink(filepath.Join(mirrors, name+".git"), filepath.Join(root, id.String()+".git")); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		start := time.Now()
		built, err := builder.Build(ctx, id, asked.Commits[name])
		cancel()
		if err != nil {
			t.Fatalf("building %s: %v", name, err)
		}
		took := time.Since(start)
		stored, err := built.Graph.Encode()
		if err != nil {
			t.Fatalf("encoding %s: %v", name, err)
		}
		graphs[name] = built.Graph
		t.Logf("%s: %d nodes, %d links, %d groups from %d of %d files in %v; %d KB stored; the container's peak so far %s",
			name, len(built.Graph.Nodes), len(built.Graph.Links), len(built.Graph.Groups), built.Graph.FilesRead(), built.Files,
			took.Round(100*time.Millisecond), len(stored)>>10, containerPeak())
	}

	indexes := map[string]*codegraph.Index{}
	for name, g := range graphs {
		indexes[name] = codegraph.NewIndex(g, name)
	}
	for _, set := range []struct {
		name                   string
		questions              []question
		wantFirst2, wantFirst6 int
	}{
		{"the fifteen", asked.Fifteen, 9, 13},
		{"the 52", asked.FiftyTwo, 19, 28},
	} {
		first2, first6 := 0, 0
		for _, q := range set.questions {
			g := graphs[q.Repository]
			at := q.place(g, indexes[q.Repository].Search(q.Question, 30, true).Nodes)
			if at > 0 && at <= 2 {
				first2++
			}
			if at > 0 && at <= 6 {
				first6++
			}
			t.Logf("%2d  %s: %s", at, q.Repository, q.Question)
		}
		t.Logf("%s: %d in the first two, %d in the first six", set.name, first2, first6)
		if first2 < set.wantFirst2 || first6 < set.wantFirst6 {
			t.Errorf("%s: %d in the first two and %d in the first six, want at least %d and %d",
				set.name, first2, first6, set.wantFirst2, set.wantFirst6)
		}
	}
}

// containerPeak is the most memory the container has used, files it cached included.
func containerPeak() string {
	peak, err := os.ReadFile("/sys/fs/cgroup/memory.peak")
	if err != nil {
		return "unknown"
	}
	bytes, _ := strconv.Atoi(strings.TrimSpace(string(peak)))
	return strconv.Itoa(bytes>>20) + " MB"
}
