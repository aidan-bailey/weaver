package model

import (
	"encoding/json"
	"fmt"
	"time"
)

// Well-known system setting keys.
const (
	SettingMaxProjectsPerUser   = "max_projects_per_user"
	SettingMaxNamespacesPerUser = "max_namespaces_per_user"
	SettingDefaultTypeWorkflows = "default_type_workflows"
	SettingSMTPConfig           = "smtp_config"

	// SettingMaxUploadSize is published with the public settings but is sourced
	// from the MAX_UPLOAD_SIZE env config, not the settings table.
	SettingMaxUploadSize = "max_upload_size"

	// Authentication settings
	SettingAuthEmailLoginEnabled        = "auth_email_login_enabled"
	SettingAuthEmailRegistrationEnabled = "auth_email_registration_enabled"
	SettingAuthDiscordEnabled           = "auth_discord_enabled"
	SettingAuthGoogleEnabled            = "auth_google_enabled"
	SettingAuthGitHubEnabled            = "auth_github_enabled"
	SettingAuthMicrosoftEnabled         = "auth_microsoft_enabled"
	// SettingAuthOAuthRegistrationEnabled lets a first OAuth login create an
	// account. Unset means allowed, as before the setting existed.
	SettingAuthOAuthRegistrationEnabled = "auth_oauth_registration_enabled"

	// OAuth provider ordering (JSON array of provider names, e.g. ["discord","google","github"])
	SettingOAuthProviderOrder = "oauth_provider_order"

	// OAuth provider configuration
	SettingOAuthDiscordConfig   = "oauth_discord_config"
	SettingOAuthGoogleConfig    = "oauth_google_config"
	SettingOAuthGitHubConfig    = "oauth_github_config"
	SettingOAuthMicrosoftConfig = "oauth_microsoft_config"

	// Deny lists (JSON arrays of strings)
	SettingReservedNamespaceSlugs = "reserved_namespace_slugs"
	SettingReservedProjectKeys    = "reserved_project_keys"

	// Feature flags
	SettingFeatureStatsTimeline  = "feature_stats_timeline"
	SettingFeatureSemanticSearch = "feature_semantic_search"
	// SettingFeatureAssistantWaiting turns on the model provider's judgement of
	// agent chats (waiting on you, done, stopped). It needs a provider key.
	SettingFeatureAssistantWaiting = "feature_assistant_waiting"
	SettingOllamaAvailable         = "ollama_available"
	SettingGraphitiAvailable       = "graphiti_available"
	SettingNamespacesEnabled       = "namespaces_enabled"
	// SettingAssistantEnabled turns the AI assistant panel on (with ASSISTANT_URL set).
	SettingAssistantEnabled = "assistant_enabled"
	// SettingAssistantModel and SettingAssistantEffort (JSON strings) are the
	// model and effort new assistant processes start with; unset means the
	// runner's ASSISTANT_MODEL and ASSISTANT_EFFORT.
	SettingAssistantModel  = "assistant_model"
	SettingAssistantEffort = "assistant_effort"
	// SettingAssistantTempModel and SettingAssistantTempEffort (JSON strings)
	// are what a temp chat's process starts with; unset means sonnet at high,
	// whatever the main settings and the runner's defaults say.
	SettingAssistantTempModel  = "assistant_temp_model"
	SettingAssistantTempEffort = "assistant_temp_effort"
	// SettingAssistantAuth (a JSON string) chooses the credential new claude
	// processes use: "subscription" (the default, and what unset means) or
	// "api_key" (ASSISTANT_ANTHROPIC_API_KEY on the assistant container).
	SettingAssistantAuth = "assistant_auth"
	// SettingAssistantContext7 (a JSON bool; unset means off) gives new
	// assistant processes Context7's library docs lookups, run without asking.
	SettingAssistantContext7 = "assistant_context7"
	// SettingAssistantMaxChats (a JSON integer, AssistantLimitMin to
	// AssistantLimitMax) is how many live claude processes one user may hold;
	// unset means DefaultAssistantMaxChats. Read on each send that needs a
	// process.
	SettingAssistantMaxChats = "assistant_max_chats"
	// SettingAssistantRunConcurrency (a JSON integer, AssistantLimitMin to
	// AssistantLimitMax) is how many unattended runs go at once, across all
	// users; unset means ASSISTANT_RUN_CONCURRENCY, else 2. Read on each
	// dispatcher pass.
	SettingAssistantRunConcurrency = "assistant_run_concurrency"
)

// The range of assistant_max_chats and assistant_run_concurrency, and the
// chat limit's default.
const (
	AssistantLimitMin        = 1
	AssistantLimitMax        = 16
	DefaultAssistantMaxChats = 4
)

// SMTPEncryption constants for the Encryption field of SMTPConfig.
const (
	SMTPEncryptionSTARTTLS = "starttls"
	SMTPEncryptionTLS      = "tls"
	SMTPEncryptionNone     = "none"
)

// PasswordMask is the placeholder returned in API responses instead of the real password.
const PasswordMask = "\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022"

// SMTPConfig holds SMTP and IMAP configuration stored as a system setting.
type SMTPConfig struct {
	Enabled     bool   `json:"enabled"`
	SMTPHost    string `json:"smtp_host"`
	SMTPPort    int    `json:"smtp_port"`
	IMAPHost    string `json:"imap_host"`
	IMAPPort    int    `json:"imap_port"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	Encryption  string `json:"encryption"` // "starttls", "tls", "none"
	FromAddress string `json:"from_address"`
	FromName    string `json:"from_name"`
}

// Validate checks that all required fields are present when SMTP is enabled.
func (c *SMTPConfig) Validate() error {
	if !c.Enabled {
		return nil
	}
	if c.SMTPHost == "" {
		return fmt.Errorf("%w: smtp_host is required when enabled", ErrValidation)
	}
	if c.SMTPPort <= 0 || c.SMTPPort > 65535 {
		return fmt.Errorf("%w: smtp_port must be between 1 and 65535", ErrValidation)
	}
	if c.Username == "" {
		return fmt.Errorf("%w: username is required when enabled", ErrValidation)
	}
	if c.FromAddress == "" {
		return fmt.Errorf("%w: from_address is required when enabled", ErrValidation)
	}
	switch c.Encryption {
	case SMTPEncryptionSTARTTLS, SMTPEncryptionTLS, SMTPEncryptionNone:
		// valid
	default:
		return fmt.Errorf("%w: encryption must be one of: starttls, tls, none", ErrValidation)
	}
	return nil
}

// OAuthProviderConfig holds OAuth provider credentials stored as a system setting.
// The enabled/disabled state is stored separately in auth_*_enabled settings.
// The redirect URI is derived automatically from BaseURL + "/auth/{provider}/callback".
type OAuthProviderConfig struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// Validate checks that all required fields are present.
func (c *OAuthProviderConfig) Validate() error {
	if c.ClientID == "" {
		return fmt.Errorf("%w: client_id is required", ErrValidation)
	}
	if c.ClientSecret == "" {
		return fmt.Errorf("%w: client_secret is required", ErrValidation)
	}
	return nil
}

// OAuthConfigSettingKey returns the system setting key for a given provider name.
func OAuthConfigSettingKey(provider string) string {
	switch provider {
	case OAuthProviderDiscord:
		return SettingOAuthDiscordConfig
	case OAuthProviderGoogle:
		return SettingOAuthGoogleConfig
	case OAuthProviderGitHub:
		return SettingOAuthGitHubConfig
	case OAuthProviderMicrosoft:
		return SettingOAuthMicrosoftConfig
	default:
		return ""
	}
}

// OAuthEnabledSettingKey returns the auth_*_enabled setting key for an OAuth
// provider name, or empty string for an unknown provider.
func OAuthEnabledSettingKey(provider string) string {
	switch provider {
	case OAuthProviderDiscord:
		return SettingAuthDiscordEnabled
	case OAuthProviderGoogle:
		return SettingAuthGoogleEnabled
	case OAuthProviderGitHub:
		return SettingAuthGitHubEnabled
	case OAuthProviderMicrosoft:
		return SettingAuthMicrosoftEnabled
	default:
		return ""
	}
}

// OAuthEnabledToConfigKey maps an auth_*_enabled setting key to its corresponding
// oauth_*_config setting key. Returns empty string for non-OAuth enabled keys.
func OAuthEnabledToConfigKey(enabledKey string) string {
	switch enabledKey {
	case SettingAuthDiscordEnabled:
		return SettingOAuthDiscordConfig
	case SettingAuthGoogleEnabled:
		return SettingOAuthGoogleConfig
	case SettingAuthGitHubEnabled:
		return SettingOAuthGitHubConfig
	case SettingAuthMicrosoftEnabled:
		return SettingOAuthMicrosoftConfig
	default:
		return ""
	}
}

// DefaultMaxProjectsPerUser is the fallback when the setting is not configured.
const DefaultMaxProjectsPerUser = 5

// DefaultMaxNamespacesPerUser is the fallback when the setting is not configured.
const DefaultMaxNamespacesPerUser = 1

// SystemSetting stores a global key-value setting (not scoped to any user or project).
type SystemSetting struct {
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt time.Time       `json:"updated_at"`
}
