package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/serenaclient"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// *serenaclient.Client is what main wires in as RepoCodeDeps.Symbols.
var _ RepoCodeSymbols = (*serenaclient.Client)(nil)

// rcSymbols is a RepoCodeSymbols that records what it was asked and answers
// with a settable commit or error.
type rcSymbols struct {
	commit string
	err    error

	calls int
	path  string // the path of the last call
	name  string // the name of the last Find or References call
	query model.CodeSymbolQuery
}

func (f *rcSymbols) Overview(_ context.Context, _ uuid.UUID, path string) (model.CodeSymbolOverview, error) {
	f.calls++
	f.path = path
	return model.CodeSymbolOverview{Commit: f.commit, Path: path}, f.err
}

func (f *rcSymbols) Find(_ context.Context, _ uuid.UUID, q model.CodeSymbolQuery) (model.CodeSymbolMatches, error) {
	f.calls++
	f.path, f.name, f.query = q.Path, q.Name, q
	return model.CodeSymbolMatches{Commit: f.commit}, f.err
}

func (f *rcSymbols) References(_ context.Context, _ uuid.UUID, name, path string) (model.CodeSymbolReferences, error) {
	f.calls++
	f.path, f.name = path, name
	return model.CodeSymbolReferences{Commit: f.commit}, f.err
}

// rcSymbolCalls are the three methods, each asked about the file pkg/a.go.
func rcSymbolCalls(ctx context.Context) map[string]func(f *rcFixture, info *model.AuthInfo) (*RepoCodeAt, error) {
	return map[string]func(f *rcFixture, info *model.AuthInfo) (*RepoCodeAt, error){
		"Symbols": func(f *rcFixture, info *model.AuthInfo) (*RepoCodeAt, error) {
			at, _, err := f.svc.Symbols(ctx, info, f.repoID, "pkg/a.go")
			return at, err
		},
		"FindSymbols": func(f *rcFixture, info *model.AuthInfo) (*RepoCodeAt, error) {
			at, _, err := f.svc.FindSymbols(ctx, info, f.repoID, model.CodeSymbolQuery{Name: "A", Path: "pkg/a.go"})
			return at, err
		},
		"SymbolReferences": func(f *rcFixture, info *model.AuthInfo) (*RepoCodeAt, error) {
			at, _, err := f.svc.SymbolReferences(ctx, info, f.repoID, "A", "pkg/a.go")
			return at, err
		},
	}
}

// newRCSymbolsFixture is newRCFixture with code intelligence on and pkg/a.go a
// file of the mirror.
func newRCSymbolsFixture() *rcFixture {
	f := newRCFixture()
	f.repos.repo.CodeIntelligence = true
	f.reader.tree = rcFileTree("pkg/a.go")
	f.symbols.commit = f.reader.resolved.Commit
	return f
}

func rcFileTree(path string) model.CodeTree {
	return model.CodeTree{Path: path, Entries: []model.CodeTreeEntry{{Path: path, Type: model.CodeEntryFile}}}
}

func TestRepoCodeSymbols_Visibility(t *testing.T) {
	tests := []struct {
		name    string
		info    *model.AuthInfo
		member  error
		access  bool
		repoErr error
		wantErr bool
	}{
		{name: "system admin", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}, member: model.ErrNotFound},
		{name: "namespace member", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}},
		{name: "project access", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}, member: model.ErrNotFound, access: true},
		{name: "neither", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}, member: model.ErrNotFound, wantErr: true},
		{name: "system key", info: &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}, access: true, wantErr: true},
		{name: "deleted repository", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}, repoErr: model.ErrNotFound, wantErr: true},
	}
	for method, call := range rcSymbolCalls(context.Background()) {
		for _, tt := range tests {
			t.Run(method+"/"+tt.name, func(t *testing.T) {
				f := newRCSymbolsFixture()
				f.members.err = tt.member
				f.access.ok = tt.access
				f.repos.err = tt.repoErr
				if tt.repoErr != nil {
					f.repos.repo = nil
				}
				_, err := call(f, tt.info)
				if !tt.wantErr {
					if err != nil {
						t.Fatalf("err = %v, want an answer", err)
					}
					if f.symbols.calls != 1 {
						t.Errorf("symbols calls = %d, want 1", f.symbols.calls)
					}
					return
				}
				wantKeyed(t, err, model.ErrNotFound, "")
				if f.symbols.calls != 0 || f.reader.calls != 0 {
					t.Errorf("a caller without access reached the mirror (%d) or symbols (%d)", f.reader.calls, f.symbols.calls)
				}
			})
			if !tt.wantErr {
				continue
			}
			// The existence-leak rule: a caller who cannot see the repository is
			// refused as not found before the service says anything about the
			// switch or the wiring, so a stranger cannot tell the repository exists.
			t.Run(method+"/"+tt.name+"/switch off and no symbols", func(t *testing.T) {
				f := newRCSymbolsFixture()
				f.members.err = tt.member
				f.access.ok = tt.access
				f.repos.err = tt.repoErr
				if tt.repoErr != nil {
					f.repos.repo = nil
				} else {
					f.repos.repo.CodeIntelligence = false
				}
				symbols := f.symbols
				f.symbols = nil
				f.build()
				_, err := call(f, tt.info)
				wantKeyed(t, err, model.ErrNotFound, "")
				if symbols.calls != 0 || f.reader.calls != 0 {
					t.Errorf("a caller without access reached the mirror (%d) or symbols (%d)", f.reader.calls, symbols.calls)
				}
			})
		}
	}
}

func TestRepoCodeSymbols_Refusals(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(f *rcFixture)
		wantErr error
		wantKey string
	}{
		{"symbols not configured", func(f *rcFixture) { f.symbols = nil }, model.ErrUnavailable, "code_intelligence_unavailable"},
		{"switched off", func(f *rcFixture) { f.repos.repo.CodeIntelligence = false }, model.ErrConflict, "code_intelligence_off"},
		{"not mirrored", func(f *rcFixture) {
			f.mirrors.status[f.repoID] = model.SourceRepoMirror{Status: model.MirrorStatusNone}
		}, model.ErrConflict, "repo_not_mirrored"},
		{"never synced", func(f *rcFixture) {
			f.mirrors.status[f.repoID] = model.SourceRepoMirror{Status: model.MirrorStatusPending}
		}, model.ErrConflict, "mirror_not_ready"},
		{"mirroring off", func(f *rcFixture) { f.reader = nil }, model.ErrUnavailable, "mirror_unavailable"},
		{"invalid path", func(f *rcFixture) { f.reader.err = gitmirror.ErrInvalidPath }, model.ErrValidation, "invalid_path"},
		{"path not found", func(f *rcFixture) { f.reader.err = gitmirror.ErrPathNotFound }, model.ErrNotFound, "path_not_found"},
	}
	for method, call := range rcSymbolCalls(context.Background()) {
		for _, tt := range tests {
			t.Run(method+"/"+tt.name, func(t *testing.T) {
				f := newRCSymbolsFixture()
				tt.mutate(f)
				f.build()
				_, err := call(f, f.user)
				wantKeyed(t, err, tt.wantErr, tt.wantKey)
				if f.symbols != nil && f.symbols.calls != 0 {
					t.Error("a refused request reached the symbols client")
				}
			})
		}
	}

	dir := model.CodeTree{Path: "pkg", Entries: []model.CodeTreeEntry{
		{Path: "pkg/a.go", Type: model.CodeEntryFile},
		{Path: "pkg/b.go", Type: model.CodeEntryFile},
	}}
	ctx := context.Background()
	for _, tree := range []struct {
		name string
		tree model.CodeTree
	}{
		{"directory", dir},
		{"directory with one file", model.CodeTree{Path: "pkg", Entries: dir.Entries[:1]}},
		{"submodule", model.CodeTree{Path: "pkg/a.go", Entries: []model.CodeTreeEntry{{Path: "pkg/a.go", Type: "submodule"}}}},
	} {
		t.Run("not a file/"+tree.name, func(t *testing.T) {
			f := newRCSymbolsFixture()
			f.reader.tree = tree.tree
			_, _, err := f.svc.Symbols(ctx, f.user, f.repoID, "pkg")
			wantKeyed(t, err, model.ErrValidation, "path_not_a_file")
			_, _, err = f.svc.SymbolReferences(ctx, f.user, f.repoID, "A", "pkg")
			wantKeyed(t, err, model.ErrValidation, "path_not_a_file")
			if f.symbols.calls != 0 {
				t.Error("a refused request reached the symbols client")
			}
		})
	}

	t.Run("FindSymbols takes a directory", func(t *testing.T) {
		f := newRCSymbolsFixture()
		f.reader.tree = dir
		if _, _, err := f.svc.FindSymbols(ctx, f.user, f.repoID, model.CodeSymbolQuery{Name: "A", Path: "pkg"}); err != nil {
			t.Fatalf("FindSymbols: %v", err)
		}
		if f.symbols.calls != 1 || f.symbols.path != "pkg" {
			t.Errorf("symbols calls = %d, path = %q", f.symbols.calls, f.symbols.path)
		}
	})

	t.Run("an empty path is not a file", func(t *testing.T) {
		f := newRCSymbolsFixture()
		f.reader.tree = model.CodeTree{Entries: []model.CodeTreeEntry{{Path: "README.md", Type: model.CodeEntryFile}}}
		_, _, err := f.svc.Symbols(ctx, f.user, f.repoID, "")
		wantKeyed(t, err, model.ErrValidation, "path_not_a_file")
	})

	t.Run("Resolve failure is mapped", func(t *testing.T) {
		f := newRCSymbolsFixture()
		f.reader.resolveE = gitmirror.ErrMirrorMissing
		_, _, err := f.svc.Symbols(ctx, f.user, f.repoID, "pkg/a.go")
		wantKeyed(t, err, model.ErrConflict, "mirror_not_ready")
	})

	t.Run("mirror status lookup failure", func(t *testing.T) {
		boom := errors.New("db down")
		f := newRCSymbolsFixture()
		f.mirrors.err = boom
		if _, _, err := f.svc.Symbols(ctx, f.user, f.repoID, "pkg/a.go"); !errors.Is(err, boom) {
			t.Errorf("err = %v, want wrapped %v", err, boom)
		}
	})
}

func TestRepoCodeSymbols_ErrorMapping(t *testing.T) {
	tests := []struct {
		name       string
		client     error
		want       error
		wantKey    string
		wantParams map[string]string
		wantMsg    string
	}{
		{"unavailable", serenaclient.ErrUnavailable, model.ErrUnavailable, "code_intelligence_unavailable", nil, "not available"},
		{"busy", serenaclient.ErrBusy, model.ErrUnavailable, "code_intelligence_busy", nil, "busy"},
		{"warming", serenaclient.ErrWarming, model.ErrUnavailable, "code_intelligence_warming", nil, "search_code"},
		{"not ready", &serenaclient.NotReadyError{State: "starting"}, model.ErrConflict, "code_intelligence_not_ready", map[string]string{"state": "starting"}, "(starting)"},
		{"not ready, no state", serenaclient.ErrNotReady, model.ErrConflict, "code_intelligence_not_ready", nil, "not ready yet"},
		{"unsupported", serenaclient.ErrUnsupported, model.ErrConflict, "code_intelligence_unsupported", nil, "no supported language"},
		{"path not found", serenaclient.ErrPathNotFound, model.ErrNotFound, "path_not_found", nil, "path not found"},
		{"symbol not found", serenaclient.ErrSymbolNotFound, model.ErrNotFound, "symbol_not_found", nil, "symbol not found"},
		{"ambiguous", &serenaclient.AmbiguousError{Candidates: []string{"A[0]", "A[1]"}}, model.ErrConflict, "symbol_ambiguous", map[string]string{"candidates": "A[0], A[1]"}, "A[0], A[1]"},
		{"ambiguous, no candidates", serenaclient.ErrAmbiguous, model.ErrConflict, "symbol_ambiguous", nil, "several symbols match"},
		{"ambiguous, empty candidates", &serenaclient.AmbiguousError{}, model.ErrConflict, "symbol_ambiguous", nil, "several symbols match; ask again with a name path: "},
		{"file unsupported", serenaclient.ErrFileUnsupported, model.ErrValidation, "symbol_file_unsupported", nil, "no language server"},
		{"too large", serenaclient.ErrTooLarge, model.ErrValidation, "symbol_answer_too_large", nil, "too large"},
		{"query failed", &serenaclient.QueryError{Text: "boom"}, model.ErrValidation, "symbol_query_failed", nil, "boom"},
		{"not ready, empty state", &serenaclient.NotReadyError{}, model.ErrConflict, "code_intelligence_not_ready", nil, "not ready yet: "},
		{"query failed, empty text", &serenaclient.QueryError{}, model.ErrValidation, "symbol_query_failed", nil, "query failed: "},
		{"query failed, bare sentinel", serenaclient.ErrQuery, model.ErrValidation, "symbol_query_failed", nil, "query failed: "},
	}
	for method, call := range rcSymbolCalls(context.Background()) {
		for _, tt := range tests {
			t.Run(method+"/"+tt.name, func(t *testing.T) {
				f := newRCSymbolsFixture()
				f.symbols.err = errors.Join(errors.New("detail"), tt.client)
				_, err := call(f, f.user)
				wantKeyed(t, err, tt.want, tt.wantKey)
				_, params := model.ErrorKey(err)
				if len(params) != len(tt.wantParams) {
					t.Errorf("params = %v, want %v", params, tt.wantParams)
				}
				for k, v := range tt.wantParams {
					if params[k] != v {
						t.Errorf("params[%q] = %q, want %q", k, params[k], v)
					}
				}
				if !strings.Contains(err.Error(), tt.wantMsg) {
					t.Errorf("message %q lacks %q", err.Error(), tt.wantMsg)
				}
			})
		}

		t.Run(method+"/bad answer passes through unkeyed", func(t *testing.T) {
			f := newRCSymbolsFixture()
			f.symbols.err = serenaclient.ErrBadAnswer
			_, err := call(f, f.user)
			if !errors.Is(err, serenaclient.ErrBadAnswer) {
				t.Fatalf("err = %v, want it to wrap ErrBadAnswer", err)
			}
			if key, _ := model.ErrorKey(err); key != "" {
				t.Errorf("key = %q, want none", key)
			}
			for _, s := range []error{model.ErrNotFound, model.ErrValidation, model.ErrConflict, model.ErrUnavailable} {
				if errors.Is(err, s) {
					t.Errorf("err wraps model sentinel %v", s)
				}
			}
		})
	}

	t.Run("ambiguous message names the symbol asked for", func(t *testing.T) {
		f := newRCSymbolsFixture()
		f.symbols.err = &serenaclient.AmbiguousError{Candidates: []string{"A[0]", "A[1]"}}
		_, _, err := f.svc.SymbolReferences(context.Background(), f.user, f.repoID, "A", "pkg/a.go")
		if want := "2 symbols match A: A[0], A[1]"; !strings.Contains(err.Error(), want) {
			t.Errorf("message %q lacks %q", err.Error(), want)
		}
	})
}

// A query that ends in ErrUnavailable answers the client with one keyed message
// whatever went wrong, so the cause (a wrong token, a refused connection, a 502)
// is logged where an operator can read it, and never reaches the client.
func TestRepoCodeSymbols_UnavailableLogsTheCause(t *testing.T) {
	var buf bytes.Buffer
	ctx := zerolog.New(&buf).WithContext(context.Background())
	for method, call := range rcSymbolCalls(ctx) {
		t.Run(method, func(t *testing.T) {
			buf.Reset()
			f := newRCSymbolsFixture()
			f.symbols.err = fmt.Errorf("%w: the supervisor answered 401", serenaclient.ErrUnavailable)
			_, err := call(f, f.user)
			wantKeyed(t, err, model.ErrUnavailable, "code_intelligence_unavailable")
			if strings.Contains(err.Error(), "401") {
				t.Errorf("the client's message %q carries the cause", err.Error())
			}
			var line map[string]any
			if jerr := json.Unmarshal(buf.Bytes(), &line); jerr != nil {
				t.Fatalf("log = %q, want one JSON line (%v)", buf.String(), jerr)
			}
			if line["level"] != "warn" || !strings.Contains(fmt.Sprint(line["error"]), "the supervisor answered 401") {
				t.Errorf("log line = %v, want a warning carrying the cause", line)
			}
		})
	}
}

func TestRepoCodeSymbols_At(t *testing.T) {
	const answered = "fedcba9876543210fedcba9876543210fedcba98"
	for method, call := range rcSymbolCalls(context.Background()) {
		t.Run(method, func(t *testing.T) {
			f := newRCSymbolsFixture()
			f.symbols.commit = answered
			at, err := call(f, f.user)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if at.Ref != "main" || at.Commit != answered || at.SyncedAt == nil || !at.SyncedAt.Equal(f.synced) {
				t.Errorf("at = %+v, want ref main, commit %s, synced %v", at, answered, f.synced)
			}
			if f.reader.resolveRef != "" || f.reader.treeCommit != f.reader.resolved.Commit {
				t.Errorf("mirror read: resolve %q, tree at %q; want the default branch's head", f.reader.resolveRef, f.reader.treeCommit)
			}
		})
	}
}

func TestRepoCodeSymbols_PassesCleanedPath(t *testing.T) {
	ctx := context.Background()
	t.Run("Symbols", func(t *testing.T) {
		f := newRCSymbolsFixture()
		if _, _, err := f.svc.Symbols(ctx, f.user, f.repoID, "./pkg/a.go"); err != nil {
			t.Fatal(err)
		}
		if f.reader.treePath != "./pkg/a.go" || f.symbols.path != "pkg/a.go" {
			t.Errorf("tree asked %q, client got %q; want the cleaned pkg/a.go", f.reader.treePath, f.symbols.path)
		}
	})
	t.Run("SymbolReferences", func(t *testing.T) {
		f := newRCSymbolsFixture()
		if _, _, err := f.svc.SymbolReferences(ctx, f.user, f.repoID, "A", "./pkg/a.go"); err != nil {
			t.Fatal(err)
		}
		if f.symbols.path != "pkg/a.go" || f.symbols.name != "A" {
			t.Errorf("client got name %q path %q", f.symbols.name, f.symbols.path)
		}
	})
	t.Run("FindSymbols directory", func(t *testing.T) {
		f := newRCSymbolsFixture()
		f.reader.tree = model.CodeTree{Path: "pkg", Entries: []model.CodeTreeEntry{{Path: "pkg/a.go", Type: model.CodeEntryFile}}}
		q := model.CodeSymbolQuery{Name: "A", Path: "pkg/", Body: true, Substring: true}
		if _, _, err := f.svc.FindSymbols(ctx, f.user, f.repoID, q); err != nil {
			t.Fatal(err)
		}
		want := model.CodeSymbolQuery{Name: "A", Path: "pkg", Body: true, Substring: true}
		if f.symbols.query != want {
			t.Errorf("client got %+v, want %+v", f.symbols.query, want)
		}
	})
	t.Run("FindSymbols whole repository", func(t *testing.T) {
		f := newRCSymbolsFixture()
		if _, _, err := f.svc.FindSymbols(ctx, f.user, f.repoID, model.CodeSymbolQuery{Name: "A"}); err != nil {
			t.Fatal(err)
		}
		if f.reader.treeCalls != 0 || f.symbols.calls != 1 || f.symbols.path != "" {
			t.Errorf("tree calls = %d, symbols calls = %d, path = %q; want 0, 1, \"\"", f.reader.treeCalls, f.symbols.calls, f.symbols.path)
		}
	})
}
