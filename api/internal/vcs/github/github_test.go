package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

func newTestProvider(t *testing.T, h http.HandlerFunc) *Provider {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(srv.URL, srv.Client())
}

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, body)
}

func TestName(t *testing.T) {
	if got := New(DefaultBaseURL, nil).Name(); got != model.SourceRepoProviderGitHub {
		t.Fatalf("Name() = %q", got)
	}
}

func TestFetch_MapsMetadataAndSendsHeaders(t *testing.T) {
	var gotPath string
	var gotHeader http.Header
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotHeader = r.Header.Clone()
		writeJSON(w, `{"full_name":"acme/api","description":"The API","default_branch":"main",
			"visibility":"public","private":false,"archived":true,"stargazers_count":42}`)
	})

	md, err := p.Fetch(context.Background(), "https://github.com/acme/api", "")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	want := model.SourceRepoMetadata{
		FullName: "acme/api", Description: "The API", DefaultBranch: "main",
		Visibility: "public", Archived: true, Stars: 42,
	}
	if md != want {
		t.Fatalf("metadata = %+v, want %+v", md, want)
	}
	if gotPath != "/repos/acme/api" {
		t.Errorf("path = %q", gotPath)
	}
	for header, want := range map[string]string{
		"Accept":               "application/vnd.github+json",
		"X-Github-Api-Version": "2022-11-28",
		"User-Agent":           "Weaver",
		"Authorization":        "",
	} {
		if got := gotHeader.Get(header); got != want {
			t.Errorf("header %s = %q, want %q", header, got, want)
		}
	}
}

func TestFetch_SendsBearerTokenWhenSet(t *testing.T) {
	var auth string
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		writeJSON(w, `{"full_name":"acme/api","visibility":"private","private":true}`)
	})
	if _, err := p.Fetch(context.Background(), "https://github.com/acme/api", "tok"); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if auth != "Bearer tok" {
		t.Fatalf("Authorization = %q", auth)
	}
}

func TestFetch_StatusMapping(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		headers map[string]string
		want    error
	}{
		{"not found", http.StatusNotFound, nil, vcs.ErrNotFound},
		{"unauthorized", http.StatusUnauthorized, nil, vcs.ErrAuth},
		{"forbidden", http.StatusForbidden, nil, vcs.ErrAuth},
		{"primary rate limit", http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0"}, vcs.ErrRateLimited},
		{"secondary rate limit", http.StatusForbidden, map[string]string{"Retry-After": "60"}, vcs.ErrRateLimited},
		{"too many requests", http.StatusTooManyRequests, nil, vcs.ErrRateLimited},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range tc.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
			})
			_, err := p.Fetch(context.Background(), "https://github.com/acme/api", "")
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestFetch_TransientErrorsMatchNoSentinel(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"server error": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
		"bad json":     func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, `{not json`) },
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := newTestProvider(t, h).Fetch(context.Background(), "https://github.com/acme/api", "")
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, sentinel := range []error{vcs.ErrNotFound, vcs.ErrAuth, vcs.ErrRateLimited, vcs.ErrInvalidURL} {
				if errors.Is(err, sentinel) {
					t.Fatalf("transient error %v must not match %v", err, sentinel)
				}
			}
		})
	}
}

func TestFetch_VisibilityFallbackAndNullDescription(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"missing, private":  {`{"full_name":"a/b","private":true,"description":null}`, "private"},
		"unknown, public":   {`{"full_name":"a/b","visibility":"secret","private":false}`, "public"},
		"internal is valid": {`{"full_name":"a/b","visibility":"internal"}`, "internal"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, tc.body) })
			md, err := p.Fetch(context.Background(), "https://github.com/a/b", "")
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if md.Visibility != tc.want || md.Description != "" {
				t.Fatalf("visibility = %q, description = %q", md.Visibility, md.Description)
			}
		})
	}
}

func TestFetch_InvalidURLMakesNoRequest(t *testing.T) {
	called := false
	p := newTestProvider(t, func(http.ResponseWriter, *http.Request) { called = true })
	if _, err := p.Fetch(context.Background(), "https://github.com/acme", ""); !errors.Is(err, vcs.ErrInvalidURL) {
		t.Fatalf("error = %v, want ErrInvalidURL", err)
	}
	if called {
		t.Fatal("server was called for an invalid URL")
	}
}
