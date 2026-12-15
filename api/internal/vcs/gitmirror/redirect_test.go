package gitmirror

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// dumbHTTPUpstream serves a bare copy of a fresh upstream over dumb HTTP at
// /group/project.git, and answers /group/project/info/refs the way GitLab
// does: a 301 to the .git path. It returns the server and the upstream.
func dumbHTTPUpstream(t *testing.T, serveGit bool) (*httptest.Server, string) {
	t.Helper()
	up := newUpstream(t)
	bare := filepath.Join(t.TempDir(), "srv.git")
	gitT(t, up, "clone", "--bare", "--quiet", up, bare)
	gitT(t, bare, "update-server-info")
	files := http.StripPrefix("/group/project.git", http.FileServer(http.Dir(bare)))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case serveGit && strings.HasPrefix(r.URL.Path, "/group/project.git/"):
			files.ServeHTTP(w, r)
		case r.URL.Path == "/group/project/info/refs":
			http.Redirect(w, r, "/group/project.git/info/refs?"+r.URL.RawQuery, http.StatusMovedPermanently)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, up
}

// loopbackMirror is a Mirror whose host check allows the httptest server.
func loopbackMirror() *Mirror {
	m := New(Options{})
	m.hostCheck = func(context.Context, string, Resolver) (string, error) { return "", nil }
	return m
}

func TestFetch_RetriesWithGitSuffixOnRedirect(t *testing.T) {
	t.Skip("needs the follow step: ADEVT-1406 plan, Task 2")
	srv, up := dumbHTTPUpstream(t, true)
	url := srv.URL + "/group/project"
	dir := mirrorDir(t)
	m := loopbackMirror()
	if err := m.Ensure(context.Background(), dir, url); err != nil {
		t.Fatal(err)
	}
	if err := m.Fetch(context.Background(), dir, ""); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got, want := gitT(t, dir, "rev-parse", "refs/heads/main"), gitT(t, up, "rev-parse", "main"); got != want {
		t.Errorf("mirror main = %s, want %s", got, want)
	}
	if got := gitT(t, dir, "config", "remote.origin.url"); got != url+".git" {
		t.Errorf("url = %q, want the working %q kept", got, url+".git")
	}
	// The next sync's Ensure, given the catalog URL, keeps the .git form.
	if err := m.Ensure(context.Background(), dir, url); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, dir, "config", "remote.origin.url"); got != url+".git" {
		t.Errorf("after Ensure url = %q, want %q", got, url+".git")
	}
}

func TestFetch_FailedGitSuffixRetryRestoresURL(t *testing.T) {
	srv, _ := dumbHTTPUpstream(t, false) // the .git path 404s too
	url := srv.URL + "/group/project"
	dir := mirrorDir(t)
	m := loopbackMirror()
	if err := m.Ensure(context.Background(), dir, url); err != nil {
		t.Fatal(err)
	}
	if err := m.Fetch(context.Background(), dir, ""); err == nil {
		t.Fatal("Fetch succeeded against an upstream that serves nothing")
	}
	if got := gitT(t, dir, "config", "remote.origin.url"); got != url {
		t.Errorf("url = %q, want the catalog URL %q restored", got, url)
	}
}
