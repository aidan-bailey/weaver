package model

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// SettingModelProvider is the system_settings key holding the ModelProviderConfig.
	SettingModelProvider = "model_provider"
	// ModelProviderAnthropic is the only provider the setting accepts.
	ModelProviderAnthropic = "anthropic"
	// DefaultModelProviderModel is the model used when the setting names none.
	DefaultModelProviderModel = "claude-haiku-5-5"

	modelProviderMaxBaseURLBytes = 500
	modelProviderMaxKeyBytes     = 512
)

var modelProviderModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/-]{0,99}$`)

// ModelProviderConfig is the value of the model_provider system setting: the
// model that Weaver's own checks call. APIKey holds crypto.Encryptor
// ciphertext at rest and is never returned in clear (see MaskModelProviderValue).
type ModelProviderConfig struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	BaseURL  string `json:"base_url"`
	APIKey   string `json:"api_key"`
}

// Normalized trims every field but APIKey (which holds ciphertext) and falls
// back to the defaults for a blank provider or model.
func (c ModelProviderConfig) Normalized() ModelProviderConfig {
	c.Provider = strings.TrimSpace(c.Provider)
	c.Model = strings.TrimSpace(c.Model)
	c.BaseURL = strings.TrimSpace(c.BaseURL)
	if c.Provider == "" {
		c.Provider = ModelProviderAnthropic
	}
	if c.Model == "" {
		c.Model = DefaultModelProviderModel
	}
	return c
}

// Validate checks the provider, model and base URL of a normalized config. It
// does not look at APIKey: ValidateModelProviderKey checks a key before it is
// encrypted.
func (c ModelProviderConfig) Validate() error {
	if c.Provider != ModelProviderAnthropic {
		return NewKeyedError(ErrValidation, "model_provider_provider_invalid",
			"The model provider must be anthropic.", nil)
	}
	if !modelProviderModelPattern.MatchString(c.Model) {
		return NewKeyedError(ErrValidation, "model_provider_model_invalid",
			"The model name can hold letters, digits and . _ : @ / - only, up to 100 characters.", nil)
	}
	if c.BaseURL != "" && !validModelProviderBaseURL(c.BaseURL) {
		return NewKeyedError(ErrValidation, "model_provider_base_url_invalid",
			"The base URL must be an http or https address with no sign-in, query or fragment.", nil)
	}
	return nil
}

func validModelProviderBaseURL(raw string) bool {
	if len(raw) > modelProviderMaxBaseURLBytes || strings.ContainsAny(raw, "?#") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Hostname() != "" && u.User == nil
}

// ValidateModelProviderKey checks a plaintext API key: 1 to 512 bytes of valid
// UTF-8 with no whitespace, control character or password-mask bullet. It does
// not trim; the caller does. The error never carries the key.
func ValidateModelProviderKey(key string) error {
	// A range over invalid UTF-8 yields U+FFFD, which no check below rejects.
	if key == "" || len(key) > modelProviderMaxKeyBytes || !utf8.ValidString(key) {
		return errModelProviderKeyInvalid()
	}
	for _, r := range key {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '•' {
			return errModelProviderKeyInvalid()
		}
	}
	return nil
}

func errModelProviderKeyInvalid() error {
	return NewKeyedError(ErrValidation, "model_provider_key_invalid",
		"The API key can't contain spaces or line breaks. Paste the key on its own.", nil)
}

// ErrModelProviderKeyRequired is the error for a model provider saved with no
// API key, new or kept. It is a function, not a variable, because a
// KeyedError's Params map can be written by whoever holds it.
func ErrModelProviderKeyRequired() *KeyedError {
	return NewKeyedError(ErrValidation, "model_provider_key_required", "Enter the API key.", nil)
}

// ErrModelProviderGenericWrite is the error for a write or delete of the model
// provider setting through the generic settings routes: the setting holds a
// ciphertext key that only its own route may write.
func ErrModelProviderGenericWrite() *KeyedError {
	return NewKeyedError(ErrValidation, "model_provider_generic_write",
		"The model provider is saved and removed through its own settings card.", nil)
}

// MaskModelProviderValue returns the stored setting value with a non-empty
// api_key replaced by PasswordMask. A value that is not a JSON object comes
// back as {}, never as the input, so a corrupt row cannot leak through a read.
func MaskModelProviderValue(raw json.RawMessage) json.RawMessage {
	empty := json.RawMessage(`{}`)
	if !bytes.HasPrefix(bytes.TrimLeft(raw, " \t\r\n"), []byte("{")) {
		return empty
	}
	var cfg ModelProviderConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return empty
	}
	if cfg.APIKey != "" {
		cfg.APIKey = PasswordMask
	}
	out, err := json.Marshal(cfg)
	if err != nil {
		return empty
	}
	return out
}
