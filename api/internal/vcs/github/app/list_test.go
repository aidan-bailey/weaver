package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

func TestListInstallations_PaginatesAndMaps(t *testing.T) {
	now := fixedNow
	var srvURL string
	c, srv := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("per_page") != "100" {
			t.Errorf("per_page = %q", r.URL.Query().Get("per_page"))
		}
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", fmt.Sprintf(`<%s/app/installations?per_page=100&page=2>; rel="next", <%s/app/installations?per_page=100&page=2>; rel="last"`, srvURL, srvURL))
			fmt.Fprint(w, `[{"id":1,"account":{"login":"acme","type":"Organization"},"repository_selection":"all","suspended_at":null}]`)
			return
		}
		fmt.Fprint(w, `[{"id":2,"account":{"login":"octo","type":"User"},"repository_selection":"selected","suspended_at":"2026-11-01T00:00:00Z"}]`)
	}, &now)
	srvURL = srv.URL

	got, complete, err := c.ListInstallations(context.Background())
	if err != nil || !complete {
		t.Fatalf("ListInstallations: complete=%v err=%v", complete, err)
	}
	want := []Installation{
		{ID: 1, AccountLogin: "acme", AccountType: "Organization", RepositorySelection: "all"},
		{ID: 2, AccountLogin: "octo", AccountType: "User", RepositorySelection: "selected", Suspended: true},
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v", got)
	}
}

func TestListInstallations_PageCapIsIncomplete(t *testing.T) {
	now := fixedNow
	var calls atomic.Int32
	var srvURL string
	c, srv := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Link", fmt.Sprintf(`<%s/app/installations?page=%d>; rel="next"`, srvURL, n+1))
		fmt.Fprint(w, `[]`)
	}, &now)
	srvURL = srv.URL

	_, complete, err := c.ListInstallations(context.Background())
	if err != nil || complete || calls.Load() != maxPages {
		t.Fatalf("complete=%v err=%v calls=%d", complete, err, calls.Load())
	}
}

func TestListInstallations_IgnoresForeignNextLink(t *testing.T) {
	now := fixedNow
	var calls atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Link", `<https://evil.example/app/installations?page=2>; rel="next"`)
		fmt.Fprint(w, `[]`)
	}, &now)

	_, complete, err := c.ListInstallations(context.Background())
	if err != nil || !complete || calls.Load() != 1 {
		t.Fatalf("complete=%v err=%v calls=%d", complete, err, calls.Load())
	}
}

func TestListInstallations_Unauthorized(t *testing.T) {
	now := fixedNow
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }, &now)
	if _, _, err := c.ListInstallations(context.Background()); !errors.Is(err, vcs.ErrAppAuth) {
		t.Fatalf("err = %v, want ErrAppAuth", err)
	}
}

func TestListInstallationRepos_UsesInstallationToken(t *testing.T) {
	now := fixedNow
	var gotAuth string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/installations/5/access_tokens":
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"token":"ghs_5","expires_at":%q}`, fixedNow.Add(time.Hour).Format(time.RFC3339))
		case "/installation/repositories":
			gotAuth = r.Header.Get("Authorization")
			fmt.Fprint(w, `{"total_count":1,"repositories":[{"full_name":"acme/api","html_url":"https://github.com/acme/api","description":"The API","private":true,"archived":false}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}, &now)

	repos, truncated, err := c.ListInstallationRepos(context.Background(), 5)
	if err != nil || truncated {
		t.Fatalf("truncated=%v err=%v", truncated, err)
	}
	if gotAuth != "Bearer ghs_5" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	want := Repo{FullName: "acme/api", HTMLURL: "https://github.com/acme/api", Description: "The API", Private: true}
	if len(repos) != 1 || repos[0] != want {
		t.Fatalf("repos = %+v", repos)
	}
}

func TestListInstallationRepos_TokenAndListErrors(t *testing.T) {
	now := fixedNow
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/app/installations/5/access_tokens" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		t.Errorf("listing called after a failed token")
	}, &now)
	if _, _, err := c.ListInstallationRepos(context.Background(), 5); !errors.Is(err, vcs.ErrInstallationGone) {
		t.Fatalf("err = %v, want ErrInstallationGone", err)
	}

	var mints atomic.Int32
	c2, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/app/installations/5/access_tokens" {
			mints.Add(1)
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"token":"ghs_5","expires_at":%q}`, fixedNow.Add(time.Hour).Format(time.RFC3339))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}, &now)
	if _, _, err := c2.ListInstallationRepos(context.Background(), 5); !errors.Is(err, vcs.ErrAppAuth) {
		t.Fatalf("err = %v, want ErrAppAuth", err)
	}
	if _, err := c2.Token(context.Background(), 5); err != nil || mints.Load() != 2 {
		t.Fatalf("a rejected token must be dropped from the cache: mints=%d err=%v", mints.Load(), err)
	}
}
