package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// SystemSettingRepositoryInterface defines persistence operations for system settings.
type SystemSettingRepositoryInterface interface {
	Upsert(ctx context.Context, s *model.SystemSetting) error
	Get(ctx context.Context, key string) (*model.SystemSetting, error)
	List(ctx context.Context) ([]model.SystemSetting, error)
	Delete(ctx context.Context, key string) error
}

// SystemSettingService handles system setting business logic.
type SystemSettingService struct {
	settings      SystemSettingRepositoryInterface
	publisher     EventPublisher
	onBrandChange func(ctx context.Context, name string) error
	onChange      func(ctx context.Context, key string, value json.RawMessage)
	signInGuard   SignInGuard
	issueSync     *IssueSyncSettingsReader
	ciSync        *CISyncSettingsReader
	serverLog     *ServerLogRetentionReader
	itemChecks    ItemCheckQueue
	providerCheck func(ctx context.Context) error
}

// ItemCheckQueue is what the item checks switch needs from the check queue:
// the backfill that puts every open item up for a check, and the count of
// items still waiting for one.
type ItemCheckQueue interface {
	MarkAllOpenDue(ctx context.Context, now time.Time) (int64, error)
	CountWaiting(ctx context.Context) (int, error)
}

// SignInGuard vets a change to a setting before it is saved: value is the new
// value, or nil for a delete. An error refuses the change.
type SignInGuard func(ctx context.Context, userID uuid.UUID, key string, value json.RawMessage) error

// NewSystemSettingService creates a new SystemSettingService.
func NewSystemSettingService(settings SystemSettingRepositoryInterface) *SystemSettingService {
	return &SystemSettingService{settings: settings}
}

// SetPublisher configures the event publisher for backfill events.
func (s *SystemSettingService) SetPublisher(p EventPublisher) {
	s.publisher = p
}

// SetItemChecks configures the check queue the item checks switch backfills
// and reports on. Without one the backfill is skipped and nothing waits.
func (s *SystemSettingService) SetItemChecks(q ItemCheckQueue) {
	s.itemChecks = q
}

// SetOnChange configures a callback invoked after every successful Set. A
// delete calls it only for the keys the item checks switch follows
// (feature_semantic_search and feature_item_checks), with a nil value.
func (s *SystemSettingService) SetOnChange(fn func(ctx context.Context, key string, value json.RawMessage)) {
	s.onChange = fn
}

// SetSignInGuard configures the check that keeps an admin from saving or
// deleting a setting that would lock them out (AuthService.CheckSignInKept).
func (s *SystemSettingService) SetSignInGuard(fn SignInGuard) {
	s.signInGuard = fn
}

// SetCISyncReader configures the reader GetCISync answers from.
func (s *SystemSettingService) SetCISyncReader(r *CISyncSettingsReader) {
	s.ciSync = r
}

// SetIssueSyncReader configures the reader GetIssueSync answers from.
func (s *SystemSettingService) SetIssueSyncReader(r *IssueSyncSettingsReader) {
	s.issueSync = r
}

// SetServerLogRetentionReader configures the reader GetServerLogRetention answers from.
func (s *SystemSettingService) SetServerLogRetentionReader(r *ServerLogRetentionReader) {
	s.serverLog = r
}

// SetModelProviderCheck configures the check that a model provider key is saved
// and readable, which feature_assistant_waiting needs before it can be on. It
// returns an error (modelprovider.ErrNotConfigured when there is no key) if not.
func (s *SystemSettingService) SetModelProviderCheck(check func(ctx context.Context) error) {
	s.providerCheck = check
}

// SetBrandChangeHandler configures a callback invoked when brand_name is updated.
func (s *SystemSettingService) SetBrandChangeHandler(fn func(ctx context.Context, name string) error) {
	s.onBrandChange = fn
}

// Set creates or updates a system setting. Requires admin role.
func (s *SystemSettingService) Set(ctx context.Context, info *model.AuthInfo, key string, value json.RawMessage) (*model.SystemSetting, error) {
	if err := requireAdmin(info); err != nil {
		return nil, err
	}
	// The model provider holds a ciphertext key that only its own route may write.
	if key == model.SettingModelProvider {
		return nil, model.NewKeyedError(model.ErrValidation, "model_provider_generic_write",
			"The model provider is saved and removed through its own settings card.", nil)
	}

	// Prevent enabling semantic search without Ollama available
	if key == model.SettingFeatureSemanticSearch {
		var enabled bool
		if err := json.Unmarshal(value, &enabled); err == nil && enabled {
			ollamaSetting, err := s.settings.Get(ctx, model.SettingOllamaAvailable)
			if err != nil {
				return nil, fmt.Errorf("%w: Ollama must be running and have the embedding model loaded before enabling semantic search", model.ErrValidation)
			}
			var available bool
			if err := json.Unmarshal(ollamaSetting.Value, &available); err != nil || !available {
				return nil, fmt.Errorf("%w: Ollama must be running and have the embedding model loaded before enabling semantic search", model.ErrValidation)
			}
		}
	}

	// The judgement sends chat text to the model provider, so it needs a key.
	if key == model.SettingFeatureAssistantWaiting {
		var enabled bool
		if err := json.Unmarshal(value, &enabled); err == nil && enabled {
			if s.providerCheck == nil || s.providerCheck(ctx) != nil {
				return nil, model.NewKeyedError(model.ErrValidation, "feature_assistant_waiting_needs_provider",
					"Save a model provider key under Integrations before turning this on.", nil)
			}
		}
	}

	// Prevent enabling an OAuth provider that has no configuration
	if configKey := model.OAuthEnabledToConfigKey(key); configKey != "" {
		var enabled bool
		if err := json.Unmarshal(value, &enabled); err == nil && enabled {
			cfgSetting, err := s.settings.Get(ctx, configKey)
			if err != nil {
				return nil, fmt.Errorf("%w: cannot enable provider without configuration — save Client ID and Secret first", model.ErrValidation)
			}
			var cfg model.OAuthProviderConfig
			if err := json.Unmarshal(cfgSetting.Value, &cfg); err != nil || cfg.ClientID == "" {
				return nil, fmt.Errorf("%w: cannot enable provider without configuration — save Client ID and Secret first", model.ErrValidation)
			}
		}
	}

	// The assistant's model and effort become argv on the runner.
	if _, _, err := assistantModelSetting(key, value); err != nil {
		return nil, err
	}
	// The assistant's limits are read live by makeRoom and the dispatcher.
	if _, _, err := assistantLimitSetting(key, value); err != nil {
		return nil, err
	}
	// The assistant's credential picks which one claude processes bill.
	if key == model.SettingAssistantAuth {
		if _, err := assistantAuthSetting(value); err != nil {
			return nil, err
		}
	}
	// Context7 is the assistant's only tool that reaches outside Weaver: only on or off.
	if key == model.SettingAssistantContext7 {
		if _, err := assistantContext7Setting(value); err != nil {
			return nil, err
		}
	}

	// The worker reads issue sync's intervals at run time; a value it cannot
	// use must never be stored.
	if key == model.SettingGitHubIssueSync {
		parsed, err := model.ParseIssueSyncSettings(value)
		if err == nil {
			err = parsed.Validate()
		}
		if err != nil {
			return nil, err
		}
	}

	// The worker reads CI sync's intervals at run time; a value it cannot use
	// must never be stored.
	if key == model.SettingGitHubCISync {
		parsed, err := model.ParseCISyncSettings(value)
		if err == nil {
			err = parsed.Validate()
		}
		if err != nil {
			return nil, err
		}
	}

	// The trimmer reads the log's retention at run time; a value it cannot use
	// must never be stored.
	if key == model.SettingServerLogRetention {
		parsed, err := model.ParseServerLogRetention(value)
		if err == nil {
			err = parsed.Validate()
		}
		if err != nil {
			return nil, err
		}
	}

	// Item checks is a JSON boolean, and turning it on has prerequisites.
	turningOnItemChecks, itemChecksOn := false, false
	if key == model.SettingFeatureItemChecks {
		var err error
		itemChecksOn, err = s.checkItemChecksValue(ctx, value)
		if err != nil {
			return nil, err
		}
		if itemChecksOn {
			wasOn, err := itemChecksStored(ctx, s.settings)
			if err != nil {
				return nil, fmt.Errorf("checking whether item checks is already on: %w", err)
			}
			turningOnItemChecks = !wasOn
		}
	}

	// Item checks goes off with semantic search, and that needs a read of the
	// switch after semantic search is stored off. A read that fails only then
	// is handled there, but one that fails here is refused before anything is
	// written, so the admin sees the failure with nothing changed.
	semanticSearchOff := key == model.SettingFeatureSemanticSearch && !settingIsTrue(value)
	if semanticSearchOff {
		if err := s.checkItemChecksReadable(ctx); err != nil {
			return nil, err
		}
	}

	if err := s.checkSignInKept(ctx, info, key, value); err != nil {
		return nil, err
	}

	// A switch that turns on starts with every open item due and no stale
	// pause; a backfill that fails leaves it off.
	if turningOnItemChecks {
		if err := s.startItemChecks(ctx); err != nil {
			return nil, err
		}
	}

	setting := &model.SystemSetting{
		Key:   key,
		Value: value,
	}

	if err := s.settings.Upsert(ctx, setting); err != nil {
		return nil, fmt.Errorf("saving system setting: %w", err)
	}

	log.Ctx(ctx).Info().
		Str("key", key).
		Msg("system setting saved")

	if s.onChange != nil {
		s.onChange(ctx, key, value)
	}

	// Item checks needs semantic search: it goes off with it.
	if semanticSearchOff {
		if err := s.turnItemChecksOffWithSemanticSearch(ctx); err != nil {
			return nil, err
		}
	}

	// Semantic search may have gone off between the prerequisite check and the
	// write above. The cascade above reads the switch after its own write, so
	// whichever of the two writes lands last sees the other.
	if itemChecksOn {
		if err := s.keepItemChecksOnlyWithSemanticSearch(ctx); err != nil {
			return nil, err
		}
	}

	// Trigger backfill when semantic search is enabled
	if key == model.SettingFeatureSemanticSearch && s.publisher != nil {
		var enabled bool
		if err := json.Unmarshal(value, &enabled); err == nil && enabled {
			if err := s.publisher.Publish("embed.backfill", model.EmbedBackfillEvent{Backfill: true}); err != nil {
				log.Ctx(ctx).Warn().Err(err).Msg("failed to publish backfill event")
			}
		}
	}

	// Sync default namespace display name when brand name changes
	if key == "brand_name" && s.onBrandChange != nil {
		var name string
		_ = json.Unmarshal(value, &name) // empty string if null/invalid
		if err := s.onBrandChange(ctx, name); err != nil {
			log.Ctx(ctx).Warn().Err(err).Msg("failed to update default namespace display name")
		}
	}

	return s.settings.Get(ctx, key)
}

// Get returns a single system setting.
func (s *SystemSettingService) Get(ctx context.Context, info *model.AuthInfo, key string) (*model.SystemSetting, error) {
	if err := requireAdmin(info); err != nil {
		return nil, err
	}
	return s.settings.Get(ctx, key)
}

// List returns all system settings. Requires admin role.
func (s *SystemSettingService) List(ctx context.Context, info *model.AuthInfo) ([]model.SystemSetting, error) {
	if err := requireAdmin(info); err != nil {
		return nil, err
	}
	return s.settings.List(ctx)
}

// Delete removes a system setting. Requires admin role.
func (s *SystemSettingService) Delete(ctx context.Context, info *model.AuthInfo, key string) error {
	if err := requireAdmin(info); err != nil {
		return err
	}
	if key == model.SettingModelProvider {
		return model.NewKeyedError(model.ErrValidation, "model_provider_generic_write",
			"The model provider is saved and removed through its own settings card.", nil)
	}
	if err := s.checkSignInKept(ctx, info, key, nil); err != nil {
		return err
	}
	if key == model.SettingFeatureSemanticSearch {
		if err := s.checkItemChecksReadable(ctx); err != nil {
			return err
		}
	}
	if err := s.settings.Delete(ctx, key); err != nil {
		return err
	}
	// A delete reaches the change hook only for the two keys item checks
	// follows: the hook otherwise runs on Set only.
	if s.onChange != nil && (key == model.SettingFeatureItemChecks || key == model.SettingFeatureSemanticSearch) {
		s.onChange(ctx, key, nil)
	}
	if key == model.SettingFeatureSemanticSearch {
		return s.turnItemChecksOffWithSemanticSearch(ctx)
	}
	return nil
}

// checkItemChecksValue reports whether value turns item checks on, and refuses
// a value that is not a JSON boolean or turns it on without its prerequisites:
// semantic search stored as true, and a model provider holding a key.
func (s *SystemSettingService) checkItemChecksValue(ctx context.Context, value json.RawMessage) (bool, error) {
	var on *bool
	if err := json.Unmarshal(value, &on); err != nil || on == nil {
		return false, model.NewKeyedError(model.ErrValidation, "item_checks_value_invalid",
			"The item checks setting is either on or off.", nil)
	}
	if !*on {
		return false, nil
	}
	if !s.storedTrue(ctx, model.SettingFeatureSemanticSearch) {
		return false, model.NewKeyedError(model.ErrValidation, "item_checks_needs_semantic_search",
			"Turn on semantic search before turning on item checks.", nil)
	}
	// The key is ciphertext here: this service has no encryptor, and only
	// needs to know that one is saved.
	var cfg model.ModelProviderConfig
	setting, err := s.settings.Get(ctx, model.SettingModelProvider)
	if err == nil {
		err = json.Unmarshal(setting.Value, &cfg)
	}
	if err != nil || cfg.APIKey == "" {
		return false, model.NewKeyedError(model.ErrValidation, "item_checks_needs_model_key",
			"Save a model provider key before turning on item checks.", nil)
	}
	return true, nil
}

// startItemChecks runs before the write that turns item checks on: it puts
// every open item up for a check and drops a pause left from an earlier run.
// A failing backfill stops the switch; a failing clear is only logged.
func (s *SystemSettingService) startItemChecks(ctx context.Context) error {
	if s.itemChecks != nil {
		if _, err := s.itemChecks.MarkAllOpenDue(ctx, time.Now().UTC()); err != nil {
			return fmt.Errorf("marking open items for a check: %w", err)
		}
	}
	s.clearPause(ctx)
	return nil
}

// clearPause drops the worker's paused state so it tries the model at once;
// a failure is logged, not returned.
func (s *SystemSettingService) clearPause(ctx context.Context) {
	if err := clearItemChecksPause(ctx, s.settings); err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("failed to clear the item checks pause")
	}
}

// checkItemChecksReadable fails when the item checks switch cannot be read, so
// a change that takes semantic search off is refused before it is written.
func (s *SystemSettingService) checkItemChecksReadable(ctx context.Context) error {
	if _, err := itemChecksStored(ctx, s.settings); err != nil {
		return fmt.Errorf("reading item checks before turning semantic search off: %w", err)
	}
	return nil
}

// turnItemChecksOffWithSemanticSearch runs after semantic search was stored
// off: it reads the switch again, since another admin may have turned it on
// since the read before the write, and stores it off when it is on. A switch
// that cannot be read may be on, so it is stored off as well: off is the only
// state item checks can have while semantic search is off.
func (s *SystemSettingService) turnItemChecksOffWithSemanticSearch(ctx context.Context) error {
	on, err := itemChecksStored(ctx, s.settings)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("item checks switch unreadable after semantic search went off; storing it off")
		on = true
	}
	if !on {
		return nil
	}
	if err := s.storeItemChecksOff(ctx); err != nil {
		return fmt.Errorf("turning item checks off with semantic search: %w", err)
	}
	return nil
}

// keepItemChecksOnlyWithSemanticSearch runs after item checks was stored on:
// if semantic search is no longer on, it stores item checks off again and
// refuses the change with item_checks_needs_semantic_search. A failed read of
// semantic search also stores item checks off, and returns the read error.
func (s *SystemSettingService) keepItemChecksOnlyWithSemanticSearch(ctx context.Context) error {
	setting, err := s.settings.Get(ctx, model.SettingFeatureSemanticSearch)
	if err == nil && settingIsTrue(setting.Value) {
		return nil
	}
	if offErr := s.storeItemChecksOff(ctx); offErr != nil {
		return fmt.Errorf("turning item checks off after semantic search went off: %w", offErr)
	}
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return fmt.Errorf("reading semantic search after turning item checks on: %w", err)
	}
	return model.NewKeyedError(model.ErrValidation, "item_checks_needs_semantic_search",
		"Turn on semantic search before turning on item checks.", nil)
}

// storeItemChecksOff stores item checks as off and tells the change hook.
func (s *SystemSettingService) storeItemChecksOff(ctx context.Context) error {
	off := json.RawMessage(`false`)
	if err := s.settings.Upsert(ctx, &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: off}); err != nil {
		return err
	}
	log.Ctx(ctx).Info().Str("key", model.SettingFeatureItemChecks).Msg("system setting saved: item checks off")
	if s.onChange != nil {
		s.onChange(ctx, model.SettingFeatureItemChecks, off)
	}
	return nil
}

// storedTrue reports whether the setting is stored as the JSON boolean true.
func (s *SystemSettingService) storedTrue(ctx context.Context, key string) bool {
	setting, err := s.settings.Get(ctx, key)
	return err == nil && settingIsTrue(setting.Value)
}

func settingIsTrue(value json.RawMessage) bool {
	var on bool
	return json.Unmarshal(value, &on) == nil && on
}

// ItemChecksStatus reports whether item checks is on, how many items wait for
// a check and whether the worker is paused. While it is off nothing waits and
// nothing is paused. Requires admin role.
func (s *SystemSettingService) ItemChecksStatus(ctx context.Context, info *model.AuthInfo) (model.ItemChecksStatus, error) {
	if err := requireAdmin(info); err != nil {
		return model.ItemChecksStatus{}, err
	}
	return s.itemChecksStatus(ctx)
}

func (s *SystemSettingService) itemChecksStatus(ctx context.Context) (model.ItemChecksStatus, error) {
	if !itemChecksEnabled(ctx, s.settings) {
		return model.ItemChecksStatus{}, nil
	}
	status := model.ItemChecksStatus{Enabled: true}
	if s.itemChecks != nil {
		waiting, err := s.itemChecks.CountWaiting(ctx)
		if err != nil {
			return model.ItemChecksStatus{}, fmt.Errorf("counting items waiting for a check: %w", err)
		}
		status.Waiting = waiting
	}
	paused, err := readItemChecksPause(ctx, s.settings)
	if err != nil {
		return model.ItemChecksStatus{}, err
	}
	status.Paused = paused
	return status, nil
}

// RecheckAllItems puts every open item up for a check again and clears a
// pause, so the worker tries the model at once. Item checks must be on.
// Requires admin role.
func (s *SystemSettingService) RecheckAllItems(ctx context.Context, info *model.AuthInfo) (model.ItemChecksStatus, error) {
	if err := requireAdmin(info); err != nil {
		return model.ItemChecksStatus{}, err
	}
	if !itemChecksEnabled(ctx, s.settings) {
		return model.ItemChecksStatus{}, model.NewKeyedError(model.ErrValidation, "item_checks_off", "Item checks are off.", nil)
	}
	if s.itemChecks != nil {
		if _, err := s.itemChecks.MarkAllOpenDue(ctx, time.Now().UTC()); err != nil {
			return model.ItemChecksStatus{}, fmt.Errorf("marking open items for a check: %w", err)
		}
	}
	s.clearPause(ctx)
	return s.itemChecksStatus(ctx)
}

// GetIssueSync returns the issue sync settings in force: the saved ones, or
// the environment's defaults. Requires admin role.
func (s *SystemSettingService) GetIssueSync(ctx context.Context, info *model.AuthInfo) (model.IssueSyncSettings, error) {
	if err := requireAdmin(info); err != nil {
		return model.IssueSyncSettings{}, err
	}
	if s.issueSync == nil {
		return model.IssueSyncSettings{}, errors.New("issue sync settings reader is not configured")
	}
	return s.issueSync.Effective(ctx)
}

// SetIssueSync validates and saves the issue sync settings and returns them.
// Requires admin role.
func (s *SystemSettingService) SetIssueSync(ctx context.Context, info *model.AuthInfo, v model.IssueSyncSettings) (model.IssueSyncSettings, error) {
	if err := requireAdmin(info); err != nil {
		return model.IssueSyncSettings{}, err
	}
	if err := v.Validate(); err != nil {
		return model.IssueSyncSettings{}, err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return model.IssueSyncSettings{}, fmt.Errorf("encoding issue sync settings: %w", err)
	}
	if _, err := s.Set(ctx, info, model.SettingGitHubIssueSync, raw); err != nil {
		return model.IssueSyncSettings{}, err
	}
	return v, nil
}

// ResetIssueSync deletes the saved issue sync settings, so the environment's
// defaults apply again. Deleting settings that are not saved is not an error.
// Requires admin role.
func (s *SystemSettingService) ResetIssueSync(ctx context.Context, info *model.AuthInfo) error {
	if err := s.Delete(ctx, info, model.SettingGitHubIssueSync); err != nil && !errors.Is(err, model.ErrNotFound) {
		return err
	}
	return nil
}

// GetCISync returns the CI sync settings in force: the saved ones, or the
// environment's defaults. Requires admin role.
func (s *SystemSettingService) GetCISync(ctx context.Context, info *model.AuthInfo) (model.CISyncSettings, error) {
	if err := requireAdmin(info); err != nil {
		return model.CISyncSettings{}, err
	}
	if s.ciSync == nil {
		return model.CISyncSettings{}, errors.New("CI sync settings reader is not configured")
	}
	return s.ciSync.Effective(ctx)
}

// SetCISync validates and saves the CI sync settings and returns them.
// Requires admin role.
func (s *SystemSettingService) SetCISync(ctx context.Context, info *model.AuthInfo, v model.CISyncSettings) (model.CISyncSettings, error) {
	if err := requireAdmin(info); err != nil {
		return model.CISyncSettings{}, err
	}
	if err := v.Validate(); err != nil {
		return model.CISyncSettings{}, err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return model.CISyncSettings{}, fmt.Errorf("encoding CI sync settings: %w", err)
	}
	if _, err := s.Set(ctx, info, model.SettingGitHubCISync, raw); err != nil {
		return model.CISyncSettings{}, err
	}
	return v, nil
}

// ResetCISync deletes the saved CI sync settings, so the environment's
// defaults apply again. Deleting settings that are not saved is not an error.
// Requires admin role.
func (s *SystemSettingService) ResetCISync(ctx context.Context, info *model.AuthInfo) error {
	if err := s.Delete(ctx, info, model.SettingGitHubCISync); err != nil && !errors.Is(err, model.ErrNotFound) {
		return err
	}
	return nil
}

// GetServerLogRetention returns the server log retention in force: the saved
// one, or the environment's defaults. Requires admin role.
func (s *SystemSettingService) GetServerLogRetention(ctx context.Context, info *model.AuthInfo) (model.ServerLogRetention, error) {
	if err := requireAdmin(info); err != nil {
		return model.ServerLogRetention{}, err
	}
	if s.serverLog == nil {
		return model.ServerLogRetention{}, errors.New("server log retention reader is not configured")
	}
	return s.serverLog.Effective(ctx)
}

// SetServerLogRetention validates and saves the server log retention and
// returns it. Requires admin role.
func (s *SystemSettingService) SetServerLogRetention(ctx context.Context, info *model.AuthInfo, v model.ServerLogRetention) (model.ServerLogRetention, error) {
	if err := requireAdmin(info); err != nil {
		return model.ServerLogRetention{}, err
	}
	if err := v.Validate(); err != nil {
		return model.ServerLogRetention{}, err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return model.ServerLogRetention{}, fmt.Errorf("encoding server log retention: %w", err)
	}
	if _, err := s.Set(ctx, info, model.SettingServerLogRetention, raw); err != nil {
		return model.ServerLogRetention{}, err
	}
	return v, nil
}

// ResetServerLogRetention deletes the saved retention, so the environment's
// defaults apply again. Deleting a retention that is not saved is not an
// error. Requires admin role.
func (s *SystemSettingService) ResetServerLogRetention(ctx context.Context, info *model.AuthInfo) error {
	if err := s.Delete(ctx, info, model.SettingServerLogRetention); err != nil && !errors.Is(err, model.ErrNotFound) {
		return err
	}
	return nil
}

// GetModelProvider returns the stored model provider config with its API key
// still ciphertext. When nothing is stored, stored is false and cfg holds the
// defaults. Requires admin role.
func (s *SystemSettingService) GetModelProvider(ctx context.Context, info *model.AuthInfo) (cfg model.ModelProviderConfig, stored bool, err error) {
	if err := requireAdmin(info); err != nil {
		return model.ModelProviderConfig{}, false, err
	}
	setting, err := s.settings.Get(ctx, model.SettingModelProvider)
	if errors.Is(err, model.ErrNotFound) {
		return model.ModelProviderConfig{}.Normalized(), false, nil
	}
	if err != nil {
		return model.ModelProviderConfig{}, false, fmt.Errorf("getting model provider setting: %w", err)
	}
	if err := json.Unmarshal(setting.Value, &cfg); err != nil {
		// A corrupt row reads as an empty config, so an admin can save over it.
		log.Ctx(ctx).Warn().Str("key", model.SettingModelProvider).Msg("system setting is not a model provider config")
		return model.ModelProviderConfig{}.Normalized(), true, nil
	}
	return cfg.Normalized(), true, nil
}

// SetModelProvider validates and saves the model provider config and returns
// it. cfg.APIKey is ciphertext and must not be empty. It does not call
// onChange: the value holds ciphertext and nothing listens for this key.
// Requires admin role.
func (s *SystemSettingService) SetModelProvider(ctx context.Context, info *model.AuthInfo, cfg model.ModelProviderConfig) (model.ModelProviderConfig, error) {
	if err := requireAdmin(info); err != nil {
		return model.ModelProviderConfig{}, err
	}
	cfg = cfg.Normalized()
	if err := cfg.Validate(); err != nil {
		return model.ModelProviderConfig{}, err
	}
	if cfg.APIKey == "" {
		return model.ModelProviderConfig{}, model.NewKeyedError(model.ErrValidation,
			"model_provider_key_required", "Enter the API key.", nil)
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return model.ModelProviderConfig{}, fmt.Errorf("encoding model provider setting: %w", err)
	}
	if err := s.settings.Upsert(ctx, &model.SystemSetting{Key: model.SettingModelProvider, Value: raw}); err != nil {
		return model.ModelProviderConfig{}, fmt.Errorf("saving model provider setting: %w", err)
	}
	log.Ctx(ctx).Info().Str("key", model.SettingModelProvider).Msg("system setting saved")
	// A new key or model deserves a try at once, not after the pause's retry.
	s.clearPause(ctx)
	return cfg, nil
}

// DeleteModelProvider removes the model provider config. Deleting one that is
// not stored is not an error; deleting it while item checks is on is refused,
// since the checks would have no key. Requires admin role.
func (s *SystemSettingService) DeleteModelProvider(ctx context.Context, info *model.AuthInfo) error {
	if err := requireAdmin(info); err != nil {
		return err
	}
	on, err := itemChecksStored(ctx, s.settings)
	if err != nil {
		return fmt.Errorf("checking that item checks is off before deleting the model provider: %w", err)
	}
	if on {
		return model.NewKeyedError(model.ErrValidation, "model_provider_in_use",
			"Turn item checks off before removing the model provider key.", nil)
	}
	if err := s.settings.Delete(ctx, model.SettingModelProvider); err != nil && !errors.Is(err, model.ErrNotFound) {
		return fmt.Errorf("deleting model provider setting: %w", err)
	}
	return nil
}

// checkSignInKept runs the sign-in guard, if one is configured.
func (s *SystemSettingService) checkSignInKept(ctx context.Context, info *model.AuthInfo, key string, value json.RawMessage) error {
	if s.signInGuard == nil {
		return nil
	}
	if err := s.signInGuard(ctx, info.UserID, key, value); err != nil {
		return fmt.Errorf("checking sign-in after changing %s: %w", key, err)
	}
	return nil
}

// GetPublic returns a curated set of system settings accessible without authentication.
func (s *SystemSettingService) GetPublic(ctx context.Context) (map[string]json.RawMessage, error) {
	publicKeys := []string{
		"brand_name",
		model.SettingMaxProjectsPerUser,
		model.SettingMaxNamespacesPerUser,
		model.SettingAuthEmailLoginEnabled,
		model.SettingAuthEmailRegistrationEnabled,
		model.SettingAuthDiscordEnabled,
		model.SettingAuthGoogleEnabled,
		model.SettingAuthGitHubEnabled,
		model.SettingAuthMicrosoftEnabled,
		model.SettingAuthOAuthRegistrationEnabled,
		model.SettingOAuthProviderOrder,
		model.SettingFeatureStatsTimeline,
		model.SettingFeatureSemanticSearch,
		model.SettingFeatureItemChecks,
		model.SettingFeatureAssistantWaiting,
		model.SettingOllamaAvailable,
		model.SettingNamespacesEnabled,
	}
	result := make(map[string]json.RawMessage)

	for _, key := range publicKeys {
		setting, err := s.settings.Get(ctx, key)
		if err != nil {
			if err == model.ErrNotFound {
				continue
			}
			return nil, fmt.Errorf("getting public setting %s: %w", key, err)
		}
		result[key] = setting.Value
	}

	return result, nil
}

// SeedDefaultLimits creates default values for max_projects_per_user and
// max_namespaces_per_user if they do not already exist.
func (s *SystemSettingService) SeedDefaultLimits(ctx context.Context) error {
	defaults := map[string]int{
		model.SettingMaxProjectsPerUser:   model.DefaultMaxProjectsPerUser,
		model.SettingMaxNamespacesPerUser: model.DefaultMaxNamespacesPerUser,
	}
	for key, value := range defaults {
		if _, err := s.settings.Get(ctx, key); err == nil {
			continue // already set
		}
		raw, _ := json.Marshal(value)
		if err := s.settings.Upsert(ctx, &model.SystemSetting{Key: key, Value: raw}); err != nil {
			return fmt.Errorf("seeding %s: %w", key, err)
		}
		log.Ctx(ctx).Info().Str("key", key).Int("value", value).Msg("seeded default limit setting")
	}
	return nil
}

// SeedDefaultDenyLists creates default reserved namespace slug and project key
// lists if they do not already exist.
func (s *SystemSettingService) SeedDefaultDenyLists(ctx context.Context) error {
	defaults := map[string][]string{
		model.SettingReservedNamespaceSlugs: {"admin", "weaver"},
		model.SettingReservedProjectKeys:    {},
	}
	for key, value := range defaults {
		if _, err := s.settings.Get(ctx, key); err == nil {
			continue // already set
		}
		raw, _ := json.Marshal(value)
		if err := s.settings.Upsert(ctx, &model.SystemSetting{Key: key, Value: raw}); err != nil {
			return fmt.Errorf("seeding %s: %w", key, err)
		}
		log.Ctx(ctx).Info().Str("key", key).Msg("seeded default deny list setting")
	}
	return nil
}

func requireAdmin(info *model.AuthInfo) error {
	if info == nil || info.GlobalRole != model.RoleAdmin {
		return model.ErrForbidden
	}
	return nil
}
