// Package modelprovider is Weaver's client for the model its own checks call:
// it loads and decrypts the model_provider system setting and makes one
// structured-output call, returning typed failures.
package modelprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aidan-bailey/weaver/internal/model"
)

// SettingsReader reads one system setting; model.ErrNotFound means it is unset.
type SettingsReader interface {
	Get(ctx context.Context, key string) (*model.SystemSetting, error)
}

// Decryptor decrypts a stored secret (crypto.Encryptor).
type Decryptor interface {
	Decrypt(encoded string) (string, error)
}

var (
	// ErrNotConfigured means the setting is missing or holds no API key.
	ErrNotConfigured = errors.New("model provider is not configured")
	// ErrKeyUnreadable means the stored key does not decrypt, for instance
	// after the server secret changed. An admin has to save the key again.
	ErrKeyUnreadable = errors.New("model provider key cannot be decrypted")
)

// Config is the stored setting with the key in clear. Never log it.
type Config struct{ Provider, Model, BaseURL, APIKey string }

// LoadConfig reads the model_provider setting and decrypts its key.
func LoadConfig(ctx context.Context, settings SettingsReader, dec Decryptor) (Config, error) {
	setting, err := settings.Get(ctx, model.SettingModelProvider)
	if errors.Is(err, model.ErrNotFound) {
		return Config{}, ErrNotConfigured
	}
	if err != nil {
		return Config{}, fmt.Errorf("reading the model provider setting: %w", err)
	}
	var stored model.ModelProviderConfig
	if err := json.Unmarshal(setting.Value, &stored); err != nil {
		return Config{}, fmt.Errorf("parsing the model provider setting: %w", err)
	}
	stored = stored.Normalized()
	if stored.APIKey == "" {
		return Config{}, ErrNotConfigured
	}
	key, err := dec.Decrypt(stored.APIKey)
	if err != nil {
		// The cause is dropped on purpose: the caller needs to know the key is
		// unreadable, and nothing derived from the ciphertext belongs in an error.
		return Config{}, ErrKeyUnreadable
	}
	return Config{Provider: stored.Provider, Model: stored.Model, BaseURL: stored.BaseURL, APIKey: key}, nil
}
