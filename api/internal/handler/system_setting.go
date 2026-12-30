package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/crypto"
	"github.com/aidan-bailey/weaver/internal/email"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// SystemSettingHandler handles system setting endpoints.
type SystemSettingHandler struct {
	settings      *service.SystemSettingService
	encryptor     *crypto.Encryptor
	email         *email.Sender
	maxUploadSize int64
	loomEnabled   bool
	loomWebURL    string
	codeIntelOn   bool
	codeGraphOn   bool
	assistantOn   func(ctx context.Context) bool
}

// NewSystemSettingHandler creates a new SystemSettingHandler. maxUploadSize is
// the configured attachment size cap; it is published to unauthenticated
// clients so upload forms can reject oversized files before submitting them.
func NewSystemSettingHandler(settings *service.SystemSettingService, encryptor *crypto.Encryptor, emailSender *email.Sender, maxUploadSize int64) *SystemSettingHandler {
	return &SystemSettingHandler{settings: settings, encryptor: encryptor, email: emailSender, maxUploadSize: maxUploadSize}
}

// SetLoomEnabled makes GetPublic report whether the loom integration is configured.
func (h *SystemSettingHandler) SetLoomEnabled(on bool) { h.loomEnabled = on }

// SetCodeIntelligenceAvailable makes GetPublic report whether the Serena
// service is configured (SERENA_URL and SERENA_TOKEN).
func (h *SystemSettingHandler) SetCodeIntelligenceAvailable(on bool) { h.codeIntelOn = on }

// SetCodeGraphAvailable makes GetPublic report whether code graphs can be
// built: Weaver keeps copies of repositories (MIRROR_DIR).
func (h *SystemSettingHandler) SetCodeGraphAvailable(on bool) { h.codeGraphOn = on }

// SetAssistantAvailable makes GetPublic report assistant_available from fn
// (configured and switched on).
func (h *SystemSettingHandler) SetAssistantAvailable(fn func(ctx context.Context) bool) {
	h.assistantOn = fn
}

// SetLoomWebURL makes GetPublic report loom's web app origin (LOOM_WEB_URL), "" when unset.
func (h *SystemSettingHandler) SetLoomWebURL(url string) { h.loomWebURL = url }

type systemSettingResponse struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

func toSystemSettingResponse(s *model.SystemSetting) systemSettingResponse {
	value := s.Value
	if s.Key == model.SettingModelProvider {
		// The value holds the API key's ciphertext, which no response carries.
		value = model.MaskModelProviderValue(value)
	}
	return systemSettingResponse{
		Key:   s.Key,
		Value: value,
	}
}

// List handles GET /api/v1/admin/settings
func (h *SystemSettingHandler) List(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	settings, err := h.settings.List(r.Context(), info)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to list system settings")
		return
	}

	resp := make([]systemSettingResponse, len(settings))
	for i := range settings {
		resp[i] = toSystemSettingResponse(&settings[i])
	}

	writeData(w, http.StatusOK, resp)
}

// Get handles GET /api/v1/admin/settings/{key}
func (h *SystemSettingHandler) Get(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	key := chi.URLParam(r, "key")

	setting, err := h.settings.Get(r.Context(), info, key)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to get system setting")
		return
	}

	writeData(w, http.StatusOK, toSystemSettingResponse(setting))
}

// Set handles PUT /api/v1/admin/settings/{key}
func (h *SystemSettingHandler) Set(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	key := chi.URLParam(r, "key")

	var req setUserSettingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}

	if len(req.Value) == 0 {
		writeError(w, http.StatusBadRequest, CodeValidationError, "value is required")
		return
	}

	setting, err := h.settings.Set(r.Context(), info, key, req.Value)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to set system setting")
		return
	}

	writeData(w, http.StatusOK, toSystemSettingResponse(setting))
}

// Delete handles DELETE /api/v1/admin/settings/{key}
func (h *SystemSettingHandler) Delete(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	key := chi.URLParam(r, "key")

	if err := h.settings.Delete(r.Context(), info, key); err != nil {
		handleSystemSettingError(w, r, err, "failed to delete system setting")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// GetPublic handles GET /api/v1/settings/public
func (h *SystemSettingHandler) GetPublic(w http.ResponseWriter, r *http.Request) {
	settings, err := h.settings.GetPublic(r.Context())
	if err != nil {
		log.Ctx(r.Context()).Error().Err(err).Msg("failed to get public settings")
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	// max_upload_size comes from env config rather than the settings table, so
	// it is merged in here instead of being listed as a public setting key.
	settings[model.SettingMaxUploadSize] = json.RawMessage(strconv.FormatInt(h.maxUploadSize, 10))
	// loom_enabled comes from env config (LOOM_URL) rather than the settings table.
	settings["loom_enabled"] = json.RawMessage(strconv.FormatBool(h.loomEnabled))
	webURL, _ := json.Marshal(h.loomWebURL)
	settings["loom_web_url"] = json.RawMessage(webURL)
	settings["assistant_available"] = json.RawMessage(strconv.FormatBool(h.assistantOn != nil && h.assistantOn(r.Context())))

	// code_intelligence_available comes from env config (SERENA_URL, SERENA_TOKEN).
	settings["code_intelligence_available"] = json.RawMessage(strconv.FormatBool(h.codeIntelOn))
	// code_graph_available comes from env config (MIRROR_DIR).
	settings["code_graph_available"] = json.RawMessage(strconv.FormatBool(h.codeGraphOn))

	writeData(w, http.StatusOK, settings)
}

// GetSMTP handles GET /api/v1/admin/settings/smtp_config
func (h *SystemSettingHandler) GetSMTP(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	setting, err := h.settings.Get(r.Context(), info, model.SettingSMTPConfig)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			// Return empty default config
			writeData(w, http.StatusOK, &model.SMTPConfig{
				SMTPPort:   587,
				IMAPPort:   993,
				Encryption: model.SMTPEncryptionSTARTTLS,
			})
			return
		}
		handleSystemSettingError(w, r, err, "failed to get smtp config")
		return
	}

	var cfg model.SMTPConfig
	if err := json.Unmarshal(setting.Value, &cfg); err != nil {
		log.Ctx(r.Context()).Error().Err(err).Msg("failed to parse smtp config")
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	// Mask the password
	if cfg.Password != "" {
		cfg.Password = model.PasswordMask
	}

	writeData(w, http.StatusOK, cfg)
}

// SetSMTP handles PUT /api/v1/admin/settings/smtp_config
func (h *SystemSettingHandler) SetSMTP(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	var cfg model.SMTPConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}

	if err := cfg.Validate(); err != nil {
		handleSystemSettingError(w, r, err, "smtp config validation failed")
		return
	}

	// Handle password: if masked or empty, preserve the existing encrypted password
	if cfg.Password == "" || cfg.Password == model.PasswordMask {
		existing, err := h.settings.Get(r.Context(), info, model.SettingSMTPConfig)
		if err == nil {
			var existingCfg model.SMTPConfig
			if err := json.Unmarshal(existing.Value, &existingCfg); err == nil {
				cfg.Password = existingCfg.Password
			}
		}
		// If no existing config, password stays empty
	} else {
		// Encrypt the new password
		encrypted, err := h.encryptor.Encrypt(cfg.Password)
		if err != nil {
			log.Ctx(r.Context()).Error().Err(err).Msg("failed to encrypt smtp password")
			writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
			return
		}
		cfg.Password = encrypted
	}

	value, err := json.Marshal(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	if _, err := h.settings.Set(r.Context(), info, model.SettingSMTPConfig, value); err != nil {
		handleSystemSettingError(w, r, err, "failed to save smtp config")
		return
	}

	// Return the config with masked password
	if cfg.Password != "" {
		cfg.Password = model.PasswordMask
	}
	writeData(w, http.StatusOK, cfg)
}

// TestSMTP handles POST /api/v1/admin/settings/smtp_config/test
func (h *SystemSettingHandler) TestSMTP(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	if info.GlobalRole != model.RoleAdmin {
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
		return
	}

	if err := h.email.SendTest(r.Context(), info.Email); err != nil {
		log.Ctx(r.Context()).Error().Err(err).Msg("smtp test email failed")
		writeError(w, http.StatusBadRequest, CodeSMTPError, err.Error())
		return
	}

	writeData(w, http.StatusOK, map[string]string{"message": "test email sent successfully"})
}

// modelProviderResponse is what the model provider routes answer. APIKey is
// the mask when a readable key is stored and "" otherwise; KeyUnreadable is
// true when a key is stored that the encryptor cannot decrypt.
type modelProviderResponse struct {
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	BaseURL       string `json:"base_url"`
	APIKey        string `json:"api_key"`
	KeyUnreadable bool   `json:"key_unreadable"`
}

func newModelProviderResponse(ctx context.Context, cfg model.ModelProviderConfig, enc *crypto.Encryptor) modelProviderResponse {
	resp := modelProviderResponse{Provider: cfg.Provider, Model: cfg.Model, BaseURL: cfg.BaseURL}
	if cfg.APIKey == "" {
		return resp
	}
	if _, err := enc.Decrypt(cfg.APIKey); err != nil {
		log.Ctx(ctx).Warn().Str("key", model.SettingModelProvider).Msg("stored api key can't be decrypted")
		resp.KeyUnreadable = true
		return resp
	}
	resp.APIKey = model.PasswordMask
	return resp
}

// GetModelProvider handles GET /api/v1/admin/settings/model_provider
func (h *SystemSettingHandler) GetModelProvider(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	cfg, _, err := h.settings.GetModelProvider(r.Context(), info)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to get model provider")
		return
	}
	writeData(w, http.StatusOK, newModelProviderResponse(r.Context(), cfg, h.encryptor))
}

// SetModelProvider handles PUT /api/v1/admin/settings/model_provider. An
// empty or masked api_key keeps the stored key, if it can still be read.
func (h *SystemSettingHandler) SetModelProvider(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	var cfg model.ModelProviderConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	key := strings.TrimSpace(cfg.APIKey)
	cfg.APIKey = "" // from here on it holds ciphertext only
	cfg = cfg.Normalized()
	if err := cfg.Validate(); err != nil {
		handleSystemSettingError(w, r, err, "model provider validation failed")
		return
	}

	if key == "" || key == model.PasswordMask {
		stored, _, err := h.settings.GetModelProvider(r.Context(), info)
		if err != nil {
			handleSystemSettingError(w, r, err, "failed to get model provider")
			return
		}
		if stored.APIKey != "" {
			if _, err := h.encryptor.Decrypt(stored.APIKey); err == nil {
				cfg.APIKey = stored.APIKey
			}
		}
		if cfg.APIKey == "" {
			handleSystemSettingError(w, r, model.ErrModelProviderKeyRequired(), "model provider key required")
			return
		}
	} else {
		if err := model.ValidateModelProviderKey(key); err != nil {
			handleSystemSettingError(w, r, err, "model provider key validation failed")
			return
		}
		encrypted, err := h.encryptor.Encrypt(key)
		if err != nil {
			log.Ctx(r.Context()).Error().Err(err).Msg("failed to encrypt model provider api key")
			writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
			return
		}
		cfg.APIKey = encrypted
	}

	saved, err := h.settings.SetModelProvider(r.Context(), info, cfg)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to save model provider")
		return
	}
	writeData(w, http.StatusOK, newModelProviderResponse(r.Context(), saved, h.encryptor))
}

// DeleteModelProvider handles DELETE /api/v1/admin/settings/model_provider
func (h *SystemSettingHandler) DeleteModelProvider(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	if err := h.settings.DeleteModelProvider(r.Context(), info); err != nil {
		handleSystemSettingError(w, r, err, "failed to delete model provider")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetItemChecks handles GET /api/v1/admin/item-checks: whether item checks is
// on, how many items wait for a check and whether the worker is paused.
func (h *SystemSettingHandler) GetItemChecks(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	status, err := h.settings.ItemChecksStatus(r.Context(), info)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to get item checks status")
		return
	}
	writeData(w, http.StatusOK, status)
}

// RecheckItemChecks handles POST /api/v1/admin/item-checks/recheck: every open
// item is checked again.
func (h *SystemSettingHandler) RecheckItemChecks(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	status, err := h.settings.RecheckAllItems(r.Context(), info)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to recheck all items")
		return
	}
	writeData(w, http.StatusOK, status)
}

// GetIssueSync handles GET /api/v1/admin/settings/github_issue_sync: the issue
// sync settings in force, saved or from the environment.
func (h *SystemSettingHandler) GetIssueSync(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	settings, err := h.settings.GetIssueSync(r.Context(), info)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to get issue sync settings")
		return
	}
	writeData(w, http.StatusOK, settings)
}

// SetIssueSync handles PUT /api/v1/admin/settings/github_issue_sync
func (h *SystemSettingHandler) SetIssueSync(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	req, err := model.ParseIssueSyncSettings(body)
	if err != nil {
		handleSystemSettingError(w, r, err, "invalid issue sync settings")
		return
	}

	saved, err := h.settings.SetIssueSync(r.Context(), info, req)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to save issue sync settings")
		return
	}
	writeData(w, http.StatusOK, saved)
}

// ResetIssueSync handles DELETE /api/v1/admin/settings/github_issue_sync: the
// environment's values apply again. It answers 204 whether or not anything was saved.
func (h *SystemSettingHandler) ResetIssueSync(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	if err := h.settings.ResetIssueSync(r.Context(), info); err != nil {
		handleSystemSettingError(w, r, err, "failed to reset issue sync settings")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetCISync handles GET /api/v1/admin/settings/github_ci_sync: the CI
// sync settings in force, saved or from the environment.
func (h *SystemSettingHandler) GetCISync(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	settings, err := h.settings.GetCISync(r.Context(), info)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to get CI sync settings")
		return
	}
	writeData(w, http.StatusOK, settings)
}

// SetCISync handles PUT /api/v1/admin/settings/github_ci_sync
func (h *SystemSettingHandler) SetCISync(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	req, err := model.ParseCISyncSettings(body)
	if err != nil {
		handleSystemSettingError(w, r, err, "invalid CI sync settings")
		return
	}

	saved, err := h.settings.SetCISync(r.Context(), info, req)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to save CI sync settings")
		return
	}
	writeData(w, http.StatusOK, saved)
}

// ResetCISync handles DELETE /api/v1/admin/settings/github_ci_sync: the
// environment's values apply again. It answers 204 whether or not anything was saved.
func (h *SystemSettingHandler) ResetCISync(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	if err := h.settings.ResetCISync(r.Context(), info); err != nil {
		handleSystemSettingError(w, r, err, "failed to reset CI sync settings")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetServerLogRetention handles GET /api/v1/admin/settings/server_log_retention:
// the server log's retention in force, saved or from the environment.
func (h *SystemSettingHandler) GetServerLogRetention(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	retention, err := h.settings.GetServerLogRetention(r.Context(), info)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to get server log retention")
		return
	}
	writeData(w, http.StatusOK, retention)
}

// SetServerLogRetention handles PUT /api/v1/admin/settings/server_log_retention
func (h *SystemSettingHandler) SetServerLogRetention(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	req, err := model.ParseServerLogRetention(body)
	if err != nil {
		handleSystemSettingError(w, r, err, "invalid server log retention")
		return
	}

	saved, err := h.settings.SetServerLogRetention(r.Context(), info, req)
	if err != nil {
		handleSystemSettingError(w, r, err, "failed to save server log retention")
		return
	}
	writeData(w, http.StatusOK, saved)
}

// ResetServerLogRetention handles DELETE /api/v1/admin/settings/server_log_retention:
// the environment's values apply again. It answers 204 whether or not anything was saved.
func (h *SystemSettingHandler) ResetServerLogRetention(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	if err := h.settings.ResetServerLogRetention(r.Context(), info); err != nil {
		handleSystemSettingError(w, r, err, "failed to reset server log retention")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// validOAuthProviders is the set of allowed OAuth provider names.
var validOAuthProviders = map[string]bool{
	model.OAuthProviderDiscord:   true,
	model.OAuthProviderGoogle:    true,
	model.OAuthProviderGitHub:    true,
	model.OAuthProviderMicrosoft: true,
}

// GetOAuthConfig handles GET /api/v1/admin/settings/oauth_config/{provider}
func (h *SystemSettingHandler) GetOAuthConfig(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	provider := chi.URLParam(r, "provider")
	if !validOAuthProviders[provider] {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid oauth provider")
		return
	}

	settingKey := model.OAuthConfigSettingKey(provider)
	setting, err := h.settings.Get(r.Context(), info, settingKey)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			writeData(w, http.StatusOK, &model.OAuthProviderConfig{})
			return
		}
		handleSystemSettingError(w, r, err, "failed to get oauth config")
		return
	}

	var cfg model.OAuthProviderConfig
	if err := json.Unmarshal(setting.Value, &cfg); err != nil {
		log.Ctx(r.Context()).Error().Err(err).Msg("failed to parse oauth config")
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	// Mask the client secret
	if cfg.ClientSecret != "" {
		cfg.ClientSecret = model.PasswordMask
	}

	writeData(w, http.StatusOK, cfg)
}

// SetOAuthConfig handles PUT /api/v1/admin/settings/oauth_config/{provider}
func (h *SystemSettingHandler) SetOAuthConfig(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	provider := chi.URLParam(r, "provider")
	if !validOAuthProviders[provider] {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid oauth provider")
		return
	}

	var cfg model.OAuthProviderConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}

	if err := cfg.Validate(); err != nil {
		handleSystemSettingError(w, r, err, "oauth config validation failed")
		return
	}

	settingKey := model.OAuthConfigSettingKey(provider)

	// Handle client secret: if masked or empty, preserve the existing encrypted value
	if cfg.ClientSecret == "" || cfg.ClientSecret == model.PasswordMask {
		existing, err := h.settings.Get(r.Context(), info, settingKey)
		if err == nil {
			var existingCfg model.OAuthProviderConfig
			if err := json.Unmarshal(existing.Value, &existingCfg); err == nil {
				cfg.ClientSecret = existingCfg.ClientSecret
			}
		}
	} else {
		// Encrypt the new client secret
		encrypted, err := h.encryptor.Encrypt(cfg.ClientSecret)
		if err != nil {
			log.Ctx(r.Context()).Error().Err(err).Msg("failed to encrypt oauth client secret")
			writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
			return
		}
		cfg.ClientSecret = encrypted
	}

	value, err := json.Marshal(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	if _, err := h.settings.Set(r.Context(), info, settingKey, value); err != nil {
		handleSystemSettingError(w, r, err, "failed to save oauth config")
		return
	}

	// Return the config with masked client secret
	if cfg.ClientSecret != "" {
		cfg.ClientSecret = model.PasswordMask
	}
	writeData(w, http.StatusOK, cfg)
}

func handleSystemSettingError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	if errors.Is(err, model.ErrNotFound) {
		writeError(w, http.StatusNotFound, CodeNotFound, "setting not found")
		return
	}
	if errors.Is(err, model.ErrForbidden) {
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
		return
	}
	if errors.Is(err, model.ErrValidation) {
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
		return
	}
	log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
	writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
}
