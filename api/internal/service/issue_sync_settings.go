package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// IssueSyncSettingsReader answers what issue sync is set to right now: the
// administrator's saved setting, or the environment's defaults until one is
// saved. The worker asks it before every claim and the API for the summary, so
// a change applies without a restart. It keeps no state, and reads one row by
// primary key each time.
type IssueSyncSettingsReader struct {
	settings SystemSettingRepositoryInterface
	defaults model.IssueSyncSettings
	logger   zerolog.Logger
}

// NewIssueSyncSettingsReader creates an IssueSyncSettingsReader. defaults is
// what applies when nothing valid is saved.
func NewIssueSyncSettingsReader(settings SystemSettingRepositoryInterface, defaults model.IssueSyncSettings, logger zerolog.Logger) *IssueSyncSettingsReader {
	return &IssueSyncSettingsReader{settings: settings, defaults: defaults, logger: logger}
}

// Effective returns the settings in force. A stored value that does not parse
// or validate (someone edited the row by hand) reads as the defaults, with a
// warning, so issue sync keeps running on sound values. Any other read error
// is returned.
func (r *IssueSyncSettingsReader) Effective(ctx context.Context) (model.IssueSyncSettings, error) {
	saved, err := r.settings.Get(ctx, model.SettingGitHubIssueSync)
	if errors.Is(err, model.ErrNotFound) {
		return r.defaults, nil
	}
	if err != nil {
		return model.IssueSyncSettings{}, fmt.Errorf("reading system setting %s: %w", model.SettingGitHubIssueSync, err)
	}
	s, err := model.ParseIssueSyncSettings(saved.Value)
	if err == nil {
		err = s.Validate()
	}
	if err != nil {
		r.logger.Warn().Err(err).Str("key", model.SettingGitHubIssueSync).
			Msg("saved system setting is invalid; using the environment's defaults")
		return r.defaults, nil
	}
	return s, nil
}
