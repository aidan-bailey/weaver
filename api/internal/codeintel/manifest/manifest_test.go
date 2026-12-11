package manifest

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestWrite_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	a := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	b := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	in := []Repository{{ID: b, Name: "acme/b"}, {ID: a, Name: "acme/a"}}

	changed, err := Write(dir, in)
	if err != nil || !changed {
		t.Fatalf("Write = %v, %v; want changed and no error", changed, err)
	}
	if in[0].ID != b {
		t.Error("Write reordered the caller's slice")
	}
	got, err := Read(dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got.Version != 1 || len(got.Repositories) != 2 || got.Repositories[0] != (Repository{ID: a, Name: "acme/a"}) || got.Repositories[1] != (Repository{ID: b, Name: "acme/b"}) {
		t.Errorf("Read = %+v, want version 1 and the repositories sorted by id", got)
	}
}

func TestWrite_EmptyIsAnArray(t *testing.T) {
	for name, repos := range map[string][]Repository{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := Write(dir, repos); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, FileName))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(raw), `"repositories": []`) {
				t.Errorf("file = %s, want an empty array, not null", raw)
			}
			got, err := Read(dir)
			if err != nil || got.Version != 1 || got.Repositories == nil || len(got.Repositories) != 0 {
				t.Errorf("Read = %+v, %v; want version 1 and an empty, non-nil list", got, err)
			}
		})
	}
}

func TestWrite_OnlyOnChange(t *testing.T) {
	dir := t.TempDir()
	repos := []Repository{{ID: uuid.New(), Name: "acme/a"}}
	if changed, err := Write(dir, repos); err != nil || !changed {
		t.Fatalf("first Write = %v, %v", changed, err)
	}
	path := filepath.Join(dir, FileName)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}

	changed, err := Write(dir, repos)
	if err != nil || changed {
		t.Fatalf("identical Write = %v, %v; want unchanged", changed, err)
	}
	if info, _ := os.Stat(path); !info.ModTime().Equal(old) {
		t.Errorf("modification time moved to %v, want %v", info.ModTime(), old)
	}

	repos = append(repos, Repository{ID: uuid.New(), Name: "acme/b"})
	if changed, err := Write(dir, repos); err != nil || !changed {
		t.Errorf("Write with a new repository = %v, %v; want changed", changed, err)
	}
}

func TestWrite_Atomic(t *testing.T) {
	dir := t.TempDir()
	if _, err := Write(dir, []Repository{{ID: uuid.New(), Name: "acme/a"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(dir, nil); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != FileName {
		t.Errorf("directory holds %v, want only %s", entries, FileName)
	}
	if info, _ := entries[0].Info(); info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %v, want 0644", info.Mode().Perm())
	}
}

func TestWrite_Errors(t *testing.T) {
	if _, err := Write(filepath.Join(t.TempDir(), "missing"), nil); err == nil {
		t.Error("Write into a missing directory returned nil")
	}

	// A directory where the list should go: the rename fails, and the
	// temporary file does not stay behind.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, FileName), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(dir, nil); err == nil {
		t.Error("Write over a directory returned nil")
	}
	if _, err := os.Stat(filepath.Join(dir, FileName+".new")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary file left behind: %v", err)
	}
}

func TestRead_Missing(t *testing.T) {
	got, err := Read(t.TempDir())
	if err != nil || len(got.Repositories) != 0 {
		t.Errorf("Read = %+v, %v; want an empty list and no error", got, err)
	}
}

func TestRead_Invalid(t *testing.T) {
	tests := map[string]string{
		"truncated":   `{"version":1,"repositories":[{"id":"`,
		"version 2":   `{"version":2,"repositories":[]}`,
		"no version":  `{"repositories":[]}`,
		"non-uuid id": `{"version":1,"repositories":[{"id":"not-a-uuid","name":"x"}]}`,
		"empty file":  ``,
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, FileName), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Read(dir); !errors.Is(err, ErrInvalid) {
				t.Errorf("Read error = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestRead_NullRepositories(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(`{"version":1,"repositories":null}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil || got.Version != 1 || got.Repositories == nil {
		t.Errorf("Read = %+v, %v; want version 1 and a non-nil empty list", got, err)
	}
}

func TestRead_Unreadable(t *testing.T) {
	// A directory named like the list: reading fails, and it is not "invalid content".
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, FileName), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir); err == nil || errors.Is(err, ErrInvalid) {
		t.Errorf("Read error = %v, want a non-ErrInvalid error", err)
	}
}
