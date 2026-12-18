package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

type fakeResolver struct {
	token string
	err   error
	repos []*model.SourceRepo
}

func (f *fakeResolver) Resolve(_ context.Context, repo *model.SourceRepo) (string, error) {
	f.repos = append(f.repos, repo)
	return f.token, f.err
}

func TestRepoPulls_ResolvesTheCredential(t *testing.T) {
	var mu sync.Mutex
	var auths, paths []string
	var body string
	client := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.Method == http.MethodPut {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			body = string(b)
			mu.Unlock()
			writeJSON(w, `{"sha":"m","merged":true}`)
			return
		}
		writeJSON(w, pullFixture)
	})
	snapshot := func() (a, p []string, b string) {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), auths...), append([]string(nil), paths...), body
	}
	repo := &model.SourceRepo{URL: testRepoURL}
	ctx := context.Background()

	t.Run("a token reaches the client", func(t *testing.T) {
		res := &fakeResolver{token: "ghs_x"}
		p := NewRepoPulls(client, res)

		got, err := p.Get(ctx, repo, 7)
		if err != nil || got.Number != 7 {
			t.Fatalf("Get = %+v, %v", got, err)
		}
		sha, err := p.Merge(ctx, repo, 7, "abc123", "[P-1] Merge")
		if err != nil || sha != "m" {
			t.Fatalf("Merge = %q, %v", sha, err)
		}
		got, err = p.Patch(ctx, repo, 7, model.GitHubPullPatch{State: strPtr("closed")})
		if err != nil || got.Number != 7 {
			t.Fatalf("Patch = %+v, %v", got, err)
		}

		auths, paths, body := snapshot()
		for i, a := range auths {
			if a != "Bearer ghs_x" {
				t.Errorf("request %d Authorization = %q", i, a)
			}
		}
		if len(paths) != 3 || paths[1] != "PUT /repos/acme/api/pulls/7/merge" || paths[2] != "PATCH /repos/acme/api/pulls/7" {
			t.Errorf("paths = %v", paths)
		}
		if want := `{"sha":"abc123","merge_method":"merge","commit_title":"[P-1] Merge"}`; body != want {
			t.Errorf("merge body = %s", body)
		}
		if len(res.repos) != 3 || res.repos[0] != repo {
			t.Errorf("resolver saw %v, want the repository each time", res.repos)
		}
	})

	t.Run("an empty credential is ErrNoToken", func(t *testing.T) {
		_, pathsBefore, _ := snapshot()
		before := len(pathsBefore)
		p := NewRepoPulls(client, &fakeResolver{})
		if _, err := p.Get(ctx, repo, 7); !errors.Is(err, vcs.ErrNoToken) {
			t.Errorf("Get err = %v", err)
		}
		if _, err := p.Merge(ctx, repo, 7, "abc", ""); !errors.Is(err, vcs.ErrNoToken) {
			t.Errorf("Merge err = %v", err)
		}
		if _, err := p.Patch(ctx, repo, 7, model.GitHubPullPatch{}); !errors.Is(err, vcs.ErrNoToken) {
			t.Errorf("Patch err = %v", err)
		}
		if _, pathsAfter, _ := snapshot(); len(pathsAfter) != before {
			t.Errorf("a request was sent without a token")
		}
	})

	t.Run("a resolver error is wrapped", func(t *testing.T) {
		boom := errors.New("installation gone")
		p := NewRepoPulls(client, &fakeResolver{err: boom})
		if _, err := p.Get(ctx, repo, 7); !errors.Is(err, boom) || errors.Is(err, vcs.ErrNoToken) {
			t.Errorf("Get err = %v", err)
		}
		if _, err := p.Merge(ctx, repo, 7, "abc", ""); !errors.Is(err, boom) {
			t.Errorf("Merge err = %v", err)
		}
		if _, err := p.Patch(ctx, repo, 7, model.GitHubPullPatch{}); !errors.Is(err, boom) {
			t.Errorf("Patch err = %v", err)
		}
	})
}
