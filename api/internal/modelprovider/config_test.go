package modelprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/crypto"
	"github.com/aidan-bailey/weaver/internal/model"
)

type mapSettings struct {
	values map[string]json.RawMessage
	err    error
}

func (m mapSettings) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	if m.err != nil {
		return nil, m.err
	}
	v, ok := m.values[key]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.SystemSetting{Key: key, Value: v}, nil
}

func testEncryptor(t *testing.T) *crypto.Encryptor {
	t.Helper()
	key, err := crypto.DeriveKey("test-secret-key-that-is-long-enough-32chars")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := crypto.NewEncryptor(key)
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

// stored returns a settings reader holding a model_provider value with the
// given plain fields and apiKey as the stored (already encrypted) key.
func stored(t *testing.T, model_, apiKey string) mapSettings {
	t.Helper()
	raw, err := json.Marshal(map[string]string{
		"provider": "anthropic", "model": model_, "base_url": "http://stub:8080", "api_key": apiKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	return mapSettings{values: map[string]json.RawMessage{model.SettingModelProvider: raw}}
}

func TestLoadConfig(t *testing.T) {
	enc := testEncryptor(t)
	ct, err := enc.Encrypt("sk-ant-test-1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(context.Background(), stored(t, "claude-haiku-5-5", ct), enc)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	want := Config{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "http://stub:8080", APIKey: "sk-ant-test-1"}
	if got != want {
		t.Errorf("LoadConfig = %+v, want %+v", got, want)
	}
}

func TestLoadConfig_NotConfigured(t *testing.T) {
	enc := testEncryptor(t)
	for name, settings := range map[string]SettingsReader{
		"no setting":    mapSettings{values: map[string]json.RawMessage{}},
		"empty api key": stored(t, "claude-haiku-5-5", ""),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := LoadConfig(context.Background(), settings, enc)
			if !errors.Is(err, ErrNotConfigured) {
				t.Fatalf("err = %v, want ErrNotConfigured", err)
			}
			if got != (Config{}) {
				t.Errorf("Config = %+v, want zero", got)
			}
		})
	}
}

func TestLoadConfig_UnreadableKey(t *testing.T) {
	got, err := LoadConfig(context.Background(), stored(t, "", "not-ciphertext"), testEncryptor(t))
	if !errors.Is(err, ErrKeyUnreadable) {
		t.Fatalf("err = %v, want ErrKeyUnreadable", err)
	}
	if errors.Is(err, ErrNotConfigured) {
		t.Error("err is also ErrNotConfigured")
	}
	if got != (Config{}) {
		t.Errorf("Config = %+v, want zero", got)
	}
}

func TestLoadConfig_ReaderError(t *testing.T) {
	boom := errors.New("database down")
	_, err := LoadConfig(context.Background(), mapSettings{err: boom}, testEncryptor(t))
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap the reader's error", err)
	}
	if errors.Is(err, ErrNotConfigured) || errors.Is(err, ErrKeyUnreadable) {
		t.Error("a reader error must be neither sentinel")
	}
}

func TestLoadConfig_BadJSON(t *testing.T) {
	for _, raw := range []string{`"a string"`, `[1,2]`, `42`} {
		settings := mapSettings{values: map[string]json.RawMessage{model.SettingModelProvider: json.RawMessage(raw)}}
		_, err := LoadConfig(context.Background(), settings, testEncryptor(t))
		if err == nil || errors.Is(err, ErrNotConfigured) || errors.Is(err, ErrKeyUnreadable) {
			t.Errorf("value %s: err = %v, want a non-sentinel error", raw, err)
		}
	}
}

func TestLoadConfig_DefaultsModel(t *testing.T) {
	enc := testEncryptor(t)
	ct, err := enc.Encrypt("sk-ant-test-1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(context.Background(), stored(t, "", ct), enc)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got.Model != "claude-haiku-5-5" {
		t.Errorf("Model = %q, want the default", got.Model)
	}
}

func TestConfigAndClient_NeverPrintTheKey(t *testing.T) {
	cfg := Config{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "https://gw.example", APIKey: testKey}
	client := New(cfg)

	for name, v := range map[string]any{"Config": cfg, "*Config": &cfg, "*Client": client, "Client": *client} {
		t.Run(name, func(t *testing.T) {
			text := fmt.Sprintf("%v %+v %#v %s", v, v, v, v)
			if strings.Contains(text, testKey) {
				t.Errorf("formatted value carries the key: %s", text)
			}
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), testKey) {
				t.Errorf("JSON carries the key: %s", raw)
			}
		})
	}

	t.Run("Config keeps the other fields and marks the key", func(t *testing.T) {
		text := fmt.Sprintf("%+v", cfg)
		for _, want := range []string{"anthropic", "claude-haiku-5-5", "https://gw.example", "[redacted]"} {
			if !strings.Contains(text, want) {
				t.Errorf("%q lacks %q", text, want)
			}
		}
		raw, _ := json.Marshal(cfg)
		var got map[string]string
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got["model"] != "claude-haiku-5-5" || got["api_key"] != "[redacted]" {
			t.Errorf("JSON = %s", raw)
		}
	})

	t.Run("an empty key prints as empty", func(t *testing.T) {
		raw, _ := json.Marshal(Config{Model: "m"})
		var got map[string]string
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got["api_key"] != "" {
			t.Errorf("JSON = %s", raw)
		}
	})
}
