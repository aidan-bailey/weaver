package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestModelProviderConfig_Normalized(t *testing.T) {
	got := ModelProviderConfig{Provider: "", Model: "  ", BaseURL: " https://gw.example/ ", APIKey: " x "}.Normalized()
	want := ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "https://gw.example/", APIKey: " x "}
	if got != want {
		t.Errorf("Normalized() = %+v, want %+v", got, want)
	}

	kept := ModelProviderConfig{Provider: " anthropic ", Model: " m ", BaseURL: ""}.Normalized()
	if kept.Provider != "anthropic" || kept.Model != "m" {
		t.Errorf("Normalized() did not trim set fields: %+v", kept)
	}
}

func TestModelProviderConfig_Validate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     ModelProviderConfig
		wantKey string
	}{
		{"default model, no base url", ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5"}, ""},
		{"bedrock-style model, http stub", ModelProviderConfig{Provider: "anthropic", Model: "us.anthropic.claude-haiku-5-5-v1:0", BaseURL: "http://model-stub:8080"}, ""},
		{"gateway model with slash and at", ModelProviderConfig{Provider: "anthropic", Model: "team/claude-haiku@prod", BaseURL: "https://gw.example/anthropic/"}, ""},
		{"other provider", ModelProviderConfig{Provider: "openai", Model: "claude-haiku-5-5"}, "model_provider_provider_invalid"},
		{"model with space", ModelProviderConfig{Provider: "anthropic", Model: "claude haiku"}, "model_provider_model_invalid"},
		{"model leading dash", ModelProviderConfig{Provider: "anthropic", Model: "-claude"}, "model_provider_model_invalid"},
		{"model too long", ModelProviderConfig{Provider: "anthropic", Model: strings.Repeat("a", 101)}, "model_provider_model_invalid"},
		{"model at the limit", ModelProviderConfig{Provider: "anthropic", Model: strings.Repeat("a", 100)}, ""},
		{"url without scheme", ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "gw.example"}, "model_provider_base_url_invalid"},
		{"url with ftp scheme", ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "ftp://gw.example"}, "model_provider_base_url_invalid"},
		{"url with userinfo", ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "https://user:pw@gw.example"}, "model_provider_base_url_invalid"},
		{"url with query", ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "https://gw.example/?k=v"}, "model_provider_base_url_invalid"},
		{"url with fragment", ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "https://gw.example/#x"}, "model_provider_base_url_invalid"},
		{"url with empty fragment", ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "https://gw.example/#"}, "model_provider_base_url_invalid"},
		{"url with empty query", ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "https://gw.example/?"}, "model_provider_base_url_invalid"},
		{"url with port but no hostname", ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "https://:8080"}, "model_provider_base_url_invalid"},
		{"url without host", ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "https://"}, "model_provider_base_url_invalid"},
		{"url too long", ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "https://gw.example/" + strings.Repeat("a", 500)}, "model_provider_base_url_invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if tt.wantKey == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate() = nil, want key %q", tt.wantKey)
			}
			if !errors.Is(err, ErrValidation) {
				t.Errorf("error %v does not wrap ErrValidation", err)
			}
			if key, _ := ErrorKey(err); key != tt.wantKey {
				t.Errorf("ErrorKey = %q, want %q", key, tt.wantKey)
			}
		})
	}
}

func TestModelProviderConfig_Validate_IgnoresAPIKey(t *testing.T) {
	cfg := ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", APIKey: "not a valid key \n"}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate() = %v, want nil: the key is checked by ValidateModelProviderKey", err)
	}
}

func TestValidateModelProviderKey(t *testing.T) {
	if err := ValidateModelProviderKey("sk-ant-api03-abc_DEF-123"); err != nil {
		t.Errorf("a plain key was rejected: %v", err)
	}
	if err := ValidateModelProviderKey(strings.Repeat("k", 512)); err != nil {
		t.Errorf("a 512-byte key was rejected: %v", err)
	}
	bad := map[string]string{
		"empty":        "",
		"space":        "sk ant",
		"newline":      "sk-ant\n123",
		"tab":          "sk-ant\t",
		"mask":         "••••••••x",
		"nul":          "sk-\x00",
		"unicode room": "sk-ant x",
		"too long":     strings.Repeat("k", 513),
		"invalid utf8": "sk-\xff",
		"cut utf8":     "\xc3",
	}
	for name, key := range bad {
		t.Run(name, func(t *testing.T) {
			err := ValidateModelProviderKey(key)
			if err == nil {
				t.Fatalf("ValidateModelProviderKey(%q) = nil, want an error", key)
			}
			if !errors.Is(err, ErrValidation) {
				t.Errorf("error %v does not wrap ErrValidation", err)
			}
			if k, _ := ErrorKey(err); k != "model_provider_key_invalid" {
				t.Errorf("ErrorKey = %q, want model_provider_key_invalid", k)
			}
			if key != "" && strings.Contains(err.Error(), key) {
				t.Errorf("error message %q repeats the key", err.Error())
			}
		})
	}
}

// The handler and the service raise these, and the web app looks the key up.
// Each call builds its own error, since a KeyedError's Params can be written.
func TestModelProviderErrorConstructors(t *testing.T) {
	cases := map[string]struct {
		make     func() *KeyedError
		key, msg string
	}{
		"key required":  {ErrModelProviderKeyRequired, "model_provider_key_required", "Enter the API key."},
		"generic write": {ErrModelProviderGenericWrite, "model_provider_generic_write", "The model provider is saved and removed through its own settings card."},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := c.make()
			if !errors.Is(err, ErrValidation) {
				t.Errorf("error %v does not wrap ErrValidation", err)
			}
			if k, _ := ErrorKey(err); k != c.key {
				t.Errorf("ErrorKey = %q, want %q", k, c.key)
			}
			if !strings.HasPrefix(err.Error(), c.msg+":") {
				t.Errorf("message = %q, want it to start with %q", err.Error(), c.msg)
			}
			if c.make() == err {
				t.Error("two calls returned the same error")
			}
		})
	}
}

func TestMaskModelProviderValue(t *testing.T) {
	t.Run("masks the key", func(t *testing.T) {
		got := MaskModelProviderValue(json.RawMessage(`{"provider":"anthropic","model":"m","base_url":"","api_key":"Q0lQSEVS"}`))
		var cfg ModelProviderConfig
		if err := json.Unmarshal(got, &cfg); err != nil {
			t.Fatalf("result is not JSON: %v", err)
		}
		want := ModelProviderConfig{Provider: "anthropic", Model: "m", APIKey: PasswordMask}
		if cfg != want {
			t.Errorf("got %+v, want %+v", cfg, want)
		}
		if bytes.Contains(got, []byte("Q0lQSEVS")) {
			t.Errorf("ciphertext leaked: %s", got)
		}
	})

	t.Run("an empty key stays empty", func(t *testing.T) {
		got := MaskModelProviderValue(json.RawMessage(`{"provider":"anthropic","model":"m","base_url":"","api_key":""}`))
		var cfg ModelProviderConfig
		if err := json.Unmarshal(got, &cfg); err != nil {
			t.Fatalf("result is not JSON: %v", err)
		}
		if cfg.APIKey != "" {
			t.Errorf("APIKey = %q, want empty", cfg.APIKey)
		}
	})

	t.Run("a missing key stays empty", func(t *testing.T) {
		got := MaskModelProviderValue(json.RawMessage(`{"provider":"anthropic"}`))
		var cfg ModelProviderConfig
		if err := json.Unmarshal(got, &cfg); err != nil {
			t.Fatalf("result is not JSON: %v", err)
		}
		if cfg.APIKey != "" {
			t.Errorf("APIKey = %q, want empty", cfg.APIKey)
		}
	})

	t.Run("not an object comes back as {}", func(t *testing.T) {
		for _, in := range []string{`"oops"`, `null`, `{bad`, ``, `[]`, `  null `, `12`} {
			got := MaskModelProviderValue(json.RawMessage(in))
			if string(got) != `{}` {
				t.Errorf("MaskModelProviderValue(%q) = %s, want {}", in, got)
			}
		}
	})
}
