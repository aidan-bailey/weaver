package workers

import (
	"context"
	"errors"
	"testing"

	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

func TestRepoCredentials_Resolve(t *testing.T) {
	ctx := context.Background()
	pat := "enc:pat"

	t.Run("own token wins over the App", func(t *testing.T) {
		repo := ghRepo("https://github.com/acme/api")
		repo.TokenEnc = &pat
		c := NewRepoCredentials(srFakeDecryptor{}, zerolog.Nop())
		tokens := &srFakeTokens{token: "ghs_app"}
		c.SetGitHubApp(&srFakeInstallations{inst: appInstallation()}, tokens)
		got, err := c.Resolve(ctx, repo)
		if err != nil || got != "pat" || len(tokens.calls) != 0 {
			t.Fatalf("Resolve = %q, %v (token calls %v), want pat with no App call", got, err, tokens.calls)
		}
	})

	t.Run("App installation token", func(t *testing.T) {
		c := NewRepoCredentials(srFakeDecryptor{}, zerolog.Nop())
		c.SetGitHubApp(&srFakeInstallations{inst: appInstallation()}, &srFakeTokens{token: "ghs_app"})
		got, err := c.Resolve(ctx, ghRepo("https://github.com/acme/api"))
		if err != nil || got != "ghs_app" {
			t.Fatalf("Resolve = %q, %v, want ghs_app", got, err)
		}
	})

	t.Run("none", func(t *testing.T) {
		c := NewRepoCredentials(srFakeDecryptor{}, zerolog.Nop())
		generic := &model.SourceRepo{URL: "https://git.example.com/a/b", Provider: model.SourceRepoProviderGeneric}
		for _, repo := range []*model.SourceRepo{ghRepo("https://github.com/acme/api"), generic} {
			if got, err := c.Resolve(ctx, repo); err != nil || got != "" {
				t.Fatalf("Resolve(%s) = %q, %v, want anonymous", repo.URL, got, err)
			}
		}
		c.SetGitHubApp(&srFakeInstallations{}, &srFakeTokens{token: "unused"})
		if got, err := c.Resolve(ctx, ghRepo("https://github.com/acme/api")); err != nil || got != "" {
			t.Fatalf("Resolve without a granted installation = %q, %v, want anonymous", got, err)
		}
	})

	t.Run("decrypt failure", func(t *testing.T) {
		repo := ghRepo("https://github.com/acme/api")
		repo.TokenEnc = &pat
		c := NewRepoCredentials(srFakeDecryptor{err: errors.New("bad key")}, zerolog.Nop())
		_, err := c.Resolve(ctx, repo)
		var ce *CredentialError
		if !errors.As(err, &ce) || ce.Key != model.SourceRepoErrAuthFailed || !errors.Is(err, vcs.ErrAuth) {
			t.Fatalf("Resolve error = %v, want CredentialError repo_auth_failed wrapping vcs.ErrAuth", err)
		}
		if ce.Error() != ce.Err.Error() {
			t.Errorf("Error() = %q, want the wrapped error's text", ce.Error())
		}
	})

	t.Run("installation gone", func(t *testing.T) {
		inst := appInstallation()
		installs := &srFakeInstallations{inst: inst}
		c := NewRepoCredentials(srFakeDecryptor{}, zerolog.Nop())
		c.SetGitHubApp(installs, &srFakeTokens{err: vcs.ErrInstallationGone})
		_, err := c.Resolve(ctx, ghRepo("https://github.com/acme/api"))
		var ce *CredentialError
		if !errors.As(err, &ce) || ce.Key != model.SourceRepoErrAppUnavailable {
			t.Fatalf("Resolve error = %v, want CredentialError repo_app_unavailable", err)
		}
		if installs.statuses[inst.ID] != model.GitHubInstallationRemoved {
			t.Fatalf("installation status = %q, want removed", installs.statuses[inst.ID])
		}
	})

	t.Run("lookup error is not a CredentialError", func(t *testing.T) {
		c := NewRepoCredentials(srFakeDecryptor{}, zerolog.Nop())
		c.SetGitHubApp(&srFakeInstallations{err: errors.New("db down")}, &srFakeTokens{})
		_, err := c.Resolve(ctx, ghRepo("https://github.com/acme/api"))
		var ce *CredentialError
		if err == nil || errors.As(err, &ce) {
			t.Fatalf("Resolve error = %v, want a plain error", err)
		}
	})
}

func TestRepoSyncer_SharesCredentials(t *testing.T) {
	s := newTestSyncer(newSRFakeStore(), &srFakeProvider{}, srFakeDecryptor{})
	tokens := &srFakeTokens{token: "ghs_app"}
	s.SetGitHubApp(&srFakeInstallations{inst: appInstallation()}, tokens)
	got, err := s.Credentials().Resolve(context.Background(), ghRepo("https://github.com/acme/api"))
	if err != nil || got != "ghs_app" {
		t.Fatalf("Credentials().Resolve = %q, %v, want the App token SetGitHubApp configured", got, err)
	}
}
