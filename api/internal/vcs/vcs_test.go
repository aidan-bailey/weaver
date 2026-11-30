package vcs

import (
	"errors"
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestNormalize(t *testing.T) {
	const gh = "https://github.com/acme/api"
	github := model.SourceRepoProviderGitHub
	generic := model.SourceRepoProviderGeneric
	cases := []struct {
		in, want, provider string
	}{
		{"https://github.com/acme/api", gh, github},
		{"https://github.com/acme/api.git", gh, github},
		{"https://github.com/acme/api/", gh, github},
		{"http://www.GitHub.com/acme/api", gh, github},
		{"  https://github.com/acme/api  ", gh, github},
		{"git@github.com:acme/api.git", gh, github},
		{"ssh://git@github.com/acme/api.git", gh, github},
		{"github.com/acme/api", gh, github},
		{"acme/api", gh, github},
		{"acme/api.git", gh, github},
		{" /acme/api/ ", gh, github},
		{"gitlab.com/acme", "https://gitlab.com/acme", generic},
		{"https://github.com/acme/api/tree/main?tab=readme#top", gh, github},
		{"https://github.com/acme/api/issues/4", gh, github},
		{"https://gitlab.com/group/sub/proj.git", "https://gitlab.com/group/sub/proj", generic},
		{"https://git.example.com:8443/team/repo", "https://git.example.com:8443/team/repo", generic},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, provider, err := Normalize(tc.in)
			if err != nil {
				t.Fatalf("Normalize(%q) error: %v", tc.in, err)
			}
			if got != tc.want || provider != tc.provider {
				t.Fatalf("Normalize(%q) = (%q, %q), want (%q, %q)", tc.in, got, provider, tc.want, tc.provider)
			}
		})
	}
}

func TestNormalize_Invalid(t *testing.T) {
	for _, in := range []string{
		"",
		"   ",
		"https://github.com",
		"https://github.com/acme",
		"ftp://github.com/acme/api",
		"https://not a host/x",
		"https://gitlab.com/.git",
		"git@github.com",
		"acme",
		"acme/",
	} {
		t.Run(in, func(t *testing.T) {
			if _, _, err := Normalize(in); !errors.Is(err, ErrInvalidURL) {
				t.Fatalf("Normalize(%q) error = %v, want ErrInvalidURL", in, err)
			}
		})
	}
}

func TestDefaultName(t *testing.T) {
	cases := map[string]string{
		"https://github.com/acme/api":       "acme/api",
		"https://gitlab.com/group/sub/proj": "group/sub/proj",
	}
	for in, want := range cases {
		if got := DefaultName(in); got != want {
			t.Errorf("DefaultName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGitHubOwner(t *testing.T) {
	tests := []struct {
		in        string
		wantOwner string
		wantOK    bool
	}{
		{"https://github.com/acme/api", "acme", true},
		{"https://GitHub.com/Acme/api", "Acme", true},
		{"https://gitlab.com/acme/api", "", false},
		{"https://github.com/acme", "", false},
		{"https://github.com/acme/api/extra", "", false},
		{"::not a url", "", false},
	}
	for _, tt := range tests {
		owner, ok := GitHubOwner(tt.in)
		if owner != tt.wantOwner || ok != tt.wantOK {
			t.Errorf("GitHubOwner(%q) = %q, %v; want %q, %v", tt.in, owner, ok, tt.wantOwner, tt.wantOK)
		}
	}
}
