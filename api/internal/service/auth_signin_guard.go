package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// CheckSignInKept refuses a change to a sign-in setting that would leave the
// admin making it with no way to sign in. Since the API enforces the auth
// toggles, an admin who turns password login off without a working OAuth
// account (or turns off their only provider) would lock themselves out, with
// only a database edit to get back in.
//
// value is the setting's new value, or nil when the setting is being deleted.
// The admin keeps a way in if, with the change applied, password login is on
// and they have a password, or one of their linked OAuth accounts is at a
// provider that is configured and enabled. Settings that cannot affect
// sign-in are not checked.
func (s *AuthService) CheckSignInKept(ctx context.Context, userID uuid.UUID, key string, value json.RawMessage) error {
	if !affectsSignIn(key) {
		return nil
	}

	// probe reads settings as they will be once the change is saved.
	probe := *s
	probe.settings = pendingSetting{base: s.settings, key: key, value: value}

	user, err := s.users.GetByID(ctx, userID)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return fmt.Errorf("looking up acting admin: %w", err)
	}
	if user != nil && user.PasswordHash != "" && probe.passwordLoginEnabled(ctx) {
		return nil
	}

	accounts, err := s.oauthAccounts.ListByUserID(ctx, userID)
	if err != nil {
		return fmt.Errorf("listing acting admin's oauth accounts: %w", err)
	}
	for _, a := range accounts {
		if probe.oauthProviderEnabled(ctx, a.Provider) && probe.isOAuthConfigured(ctx, a.Provider) {
			return nil
		}
	}
	return errSignInLockout
}

// affectsSignIn reports whether a setting can take a sign-in method away:
// the password login toggle, a provider's toggle or a provider's config.
func affectsSignIn(key string) bool {
	if key == model.SettingAuthEmailLoginEnabled || model.OAuthEnabledToConfigKey(key) != "" {
		return true
	}
	for _, p := range []string{model.OAuthProviderDiscord, model.OAuthProviderGoogle, model.OAuthProviderGitHub, model.OAuthProviderMicrosoft} {
		if key == model.OAuthConfigSettingKey(p) {
			return true
		}
	}
	return false
}

// pendingSetting reads settings from base, except key, which reads as value
// (or as not found when value is nil).
type pendingSetting struct {
	base  AuthSettingsReader
	key   string
	value json.RawMessage
}

func (p pendingSetting) Get(ctx context.Context, key string) (*model.SystemSetting, error) {
	if key == p.key {
		if p.value == nil {
			return nil, model.ErrNotFound
		}
		return &model.SystemSetting{Key: key, Value: p.value}, nil
	}
	if p.base == nil {
		return nil, model.ErrNotFound
	}
	setting, err := p.base.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("reading setting %s: %w", key, err)
	}
	return setting, nil
}
