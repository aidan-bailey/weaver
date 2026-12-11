// Package manifest defines the list of repositories with code intelligence
// switched on: the worker writes it beside the mirrors, and the code
// intelligence supervisor reads it from a read-only mount. It depends on the
// standard library and uuid only, so both binaries can import it.
package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/google/uuid"
)

const (
	// FileName is the list's name inside the mirrors directory.
	FileName = "code-intelligence.json"
	// Version is the only format version Read accepts.
	Version = 1
)

// ErrInvalid is wrapped by every Read error caused by the file's content.
var ErrInvalid = errors.New("invalid code intelligence list")

// Repository is one switched-on repository.
type Repository struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// List is the file's content.
type List struct {
	Version      int          `json:"version"`
	Repositories []Repository `json:"repositories"`
}

// Write stores repos, sorted by id, as FileName in dir. It reports whether
// the file changed: identical content leaves the file, and its modification
// time, alone. A change is written to FileName+".new" and renamed over the
// list, so a reader never sees a partial file.
func Write(dir string, repos []Repository) (changed bool, err error) {
	sorted := make([]Repository, len(repos))
	copy(sorted, repos)
	sort.Slice(sorted, func(i, j int) bool {
		return bytes.Compare(sorted[i].ID[:], sorted[j].ID[:]) < 0
	})
	data, err := json.MarshalIndent(List{Version: Version, Repositories: sorted}, "", "  ")
	if err != nil {
		return false, fmt.Errorf("encoding code intelligence list: %w", err)
	}
	data = append(data, '\n')

	path := filepath.Join(dir, FileName)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false, nil
	}

	tmp := path + ".new"
	if err := writeFile(tmp, data); err != nil {
		_ = os.Remove(tmp)
		return false, fmt.Errorf("writing %s: %w", filepath.Base(tmp), err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return false, fmt.Errorf("replacing %s: %w", FileName, err)
	}
	return true, nil
}

func writeFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// The process umask may have narrowed the mode; the service's user must read it.
	return os.Chmod(path, 0o644)
}

// Read loads the list from dir. A missing file is the zero List (Version 0
// tells "never written" from a written empty list) and a nil error; content
// Read cannot accept (truncated, an unknown version, a non-UUID id) returns
// an error that wraps ErrInvalid.
func Read(dir string) (List, error) {
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return List{}, nil
	}
	if err != nil {
		return List{}, fmt.Errorf("reading %s: %w", FileName, err)
	}
	var list List
	if err := json.Unmarshal(data, &list); err != nil {
		return List{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if list.Version != Version {
		return List{}, fmt.Errorf("%w: unknown version %d", ErrInvalid, list.Version)
	}
	if list.Repositories == nil {
		list.Repositories = []Repository{}
	}
	return list, nil
}
