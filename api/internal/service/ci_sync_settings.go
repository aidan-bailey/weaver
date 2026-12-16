package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// CISyncSettingsReader answers what CI sync is set to right now: the
// administrator's saved setting, or the environment's defaults until one is
// saved. The worker asks it before every claim and the API for the summary, so
// a change applies without a restart. It keeps no state, and reads one row by
// primary key each time.
type CISyncSettingsReader struct {
	settings SystemSettingRepositoryInterface
	defaults model.CISyncSettings
	logger   zerolog.Logger
}

// NewCISyncSettingsReader creates an CISyncSettingsReader. defaults is
// what applies when nothing valid is saved.
func NewCISyncSettingsReader(settings SystemSettingRepositoryInterface, defaults model.CISyncSettings, logger zerolog.Logger) *CISyncSettingsReader {
	return &CISyncSettingsReader{settings: settings, defaults: defaults, logger: logger}
}

// Effective returns the settings in force. A stored value that does not parse
// or validate (someone edited the row by hand) reads as the defaults, with a
// warning, so CI sync keeps running on sound values. Any other read error
// is returned.
func (r *CISyncSettingsReader) Effective(ctx context.Context) (model.CISyncSettings, error) {
	saved, err := r.settings.Get(ctx, model.SettingGitHubCISync)
	if errors.Is(err, model.ErrNotFound) {
		return r.defaults, nil
	}
	if err != nil {
		return model.CISyncSettings{}, fmt.Errorf("reading system setting %s: %w", model.SettingGitHubCISync, err)
	}
	s, err := model.ParseCISyncSettings(saved.Value)
	if err == nil {
		err = s.Validate()
	}
	if err != nil {
		r.logger.Warn().Err(err).Str("key", model.SettingGitHubCISync).
			Msg("saved system setting is invalid; using the environment's defaults")
		return r.defaults, nil
	}
	return s, nil
}
