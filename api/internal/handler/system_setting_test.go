package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/crypto"
	"github.com/aidan-bailey/weaver/internal/email"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/modelprovider"
	"github.com/aidan-bailey/weaver/internal/service"
)

// --- Mock repository ---

type mockSystemSettingRepo struct {
	settings map[string]*model.SystemSetting
}

func newMockSystemSettingRepo() *mockSystemSettingRepo {
	return &mockSystemSettingRepo{settings: make(map[string]*model.SystemSetting)}
}

func (m *mockSystemSettingRepo) Upsert(_ context.Context, s *model.SystemSetting) error {
	m.settings[s.Key] = &model.SystemSetting{
		Key:       s.Key,
		Value:     s.Value,
		UpdatedAt: time.Now(),
	}
	return nil
}

func (m *mockSystemSettingRepo) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	s, ok := m.settings[key]
	if !ok {
		return nil, model.ErrNotFound
	}
	return s, nil
}

func (m *mockSystemSettingRepo) List(_ context.Context) ([]model.SystemSetting, error) {
	var result []model.SystemSetting
	for _, s := range m.settings {
		result = append(result, *s)
	}
	return result, nil
}

func (m *mockSystemSettingRepo) Delete(_ context.Context, key string) error {
	if _, ok := m.settings[key]; !ok {
		return model.ErrNotFound
	}
	delete(m.settings, key)
	return nil
}

// --- Test setup ---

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

// testMaxUploadSize is the attachment cap the handler under test publishes.
const testMaxUploadSize = int64(25 * 1024 * 1024)

func systemSettingTestSetup(t *testing.T) (*SystemSettingHandler, *mockSystemSettingRepo) {
	t.Helper()
	repo := newMockSystemSettingRepo()
	svc := service.NewSystemSettingService(repo)
	enc := testEncryptor(t)
	sender := email.NewSender(enc, repo)
	h := NewSystemSettingHandler(svc, enc, sender, testMaxUploadSize)
	return h, repo
}

func sysAdminCtx() context.Context {
	return model.ContextWithAuthInfo(context.Background(), &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "admin@test.com",
		GlobalRole: model.RoleAdmin,
	})
}

func sysUserCtx() context.Context {
	return model.ContextWithAuthInfo(context.Background(), &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "user@test.com",
		GlobalRole: model.RoleUser,
	})
}

// --- Tests ---

func TestSystemSettingListHandler(t *testing.T) {
	h, repo := systemSettingTestSetup(t)
	repo.settings["brand_name"] = &model.SystemSetting{Key: "brand_name", Value: json.RawMessage(`"MyBrand"`), UpdatedAt: time.Now()}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	req = req.WithContext(sysAdminCtx())
	w := httptest.NewRecorder()

	h.List(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data, ok := resp["data"].([]interface{})
	if !ok {
		t.Fatal("expected data array in response")
	}
	if len(data) != 1 {
		t.Fatalf("expected 1 setting, got %d", len(data))
	}
}

func TestSystemSettingListHandler_Forbidden(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	req = req.WithContext(sysUserCtx())
	w := httptest.NewRecorder()

	h.List(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSystemSettingGetHandler(t *testing.T) {
	h, repo := systemSettingTestSetup(t)
	repo.settings["brand_name"] = &model.SystemSetting{Key: "brand_name", Value: json.RawMessage(`"MyBrand"`), UpdatedAt: time.Now()}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings/brand_name", nil)
	ctx := sysAdminCtx()
	ctx = withChiParam(ctx, "key", "brand_name")
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Get(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	if data["key"] != "brand_name" {
		t.Fatalf("expected key brand_name, got %v", data["key"])
	}
}

func TestSystemSettingGetHandler_NotFound(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings/nonexistent", nil)
	ctx := sysAdminCtx()
	ctx = withChiParam(ctx, "key", "nonexistent")
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Get(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSystemSettingSetHandler(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	body := `{"value":"MyBrand"}`
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/brand_name", bytes.NewBufferString(body))
	ctx := sysAdminCtx()
	ctx = withChiParam(ctx, "key", "brand_name")
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Set(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	if data["key"] != "brand_name" {
		t.Fatalf("expected key brand_name, got %v", data["key"])
	}
}

// The assistant's model and effort become claude's argv on the runner, so a
// bad value is refused with its own key when an admin saves it.
func TestSystemSettingSetHandler_AssistantModelSettings(t *testing.T) {
	cases := []struct {
		key, body string
		status    int
		errKey    string
	}{
		{"assistant_effort", `{"value":"high"}`, http.StatusOK, ""},
		{"assistant_effort", `{"value":"turbo"}`, http.StatusBadRequest, "assistant_effort_invalid"},
		{"assistant_effort", `{"value":"HIGH"}`, http.StatusBadRequest, "assistant_effort_invalid"},
		{"assistant_effort", `{"value":3}`, http.StatusBadRequest, "assistant_effort_invalid"},
		{"assistant_model", `{"value":"claude-opus-5-5"}`, http.StatusOK, ""},
		{"assistant_model", `{"value":"-rm"}`, http.StatusBadRequest, "assistant_model_invalid"},
		{"assistant_model", `{"value":""}`, http.StatusBadRequest, "assistant_model_invalid"},
		{"assistant_temp_effort", `{"value":"high"}`, http.StatusOK, ""},
		{"assistant_temp_effort", `{"value":"turbo"}`, http.StatusBadRequest, "assistant_temp_effort_invalid"},
		{"assistant_temp_model", `{"value":"haiku"}`, http.StatusOK, ""},
		{"assistant_temp_model", `{"value":"-rm"}`, http.StatusBadRequest, "assistant_temp_model_invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.key+" "+tc.body, func(t *testing.T) {
			h, repo := systemSettingTestSetup(t)
			req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/"+tc.key, bytes.NewBufferString(tc.body))
			req = req.WithContext(withChiParam(sysAdminCtx(), "key", tc.key))
			w := httptest.NewRecorder()

			h.Set(w, req)

			if w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			stored, ok := repo.settings[tc.key]
			if tc.errKey == "" {
				var sent struct {
					Value json.RawMessage `json:"value"`
				}
				_ = json.Unmarshal([]byte(tc.body), &sent)
				if !ok || string(stored.Value) != string(sent.Value) {
					t.Fatalf("stored %v, want %s", stored, sent.Value)
				}
				return
			}
			var resp struct {
				Error struct {
					ErrorKey string `json:"error_key"`
				} `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Error.ErrorKey != tc.errKey {
				t.Fatalf("error_key %q, want %q (%v): %s", resp.Error.ErrorKey, tc.errKey, err, w.Body.String())
			}
			if ok {
				t.Fatalf("a refused value was stored: %s", stored.Value)
			}
		})
	}
}

// assistant_auth picks the credential a claude process starts with, so only
// its two values are stored.
func TestSystemSettingSetHandler_AssistantAuth(t *testing.T) {
	cases := []struct {
		body   string
		status int
	}{
		{`{"value":"subscription"}`, http.StatusOK},
		{`{"value":"api_key"}`, http.StatusOK},
		{`{"value":"API_KEY"}`, http.StatusBadRequest},
		{`{"value":""}`, http.StatusBadRequest},
		{`{"value":1}`, http.StatusBadRequest},
		{`{"value":null}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.body, func(t *testing.T) {
			h, repo := systemSettingTestSetup(t)
			req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/assistant_auth", bytes.NewBufferString(tc.body))
			req = req.WithContext(withChiParam(sysAdminCtx(), "key", "assistant_auth"))
			w := httptest.NewRecorder()

			h.Set(w, req)

			if w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			stored, ok := repo.settings["assistant_auth"]
			if tc.status == http.StatusOK {
				var sent struct {
					Value json.RawMessage `json:"value"`
				}
				_ = json.Unmarshal([]byte(tc.body), &sent)
				if !ok || string(stored.Value) != string(sent.Value) {
					t.Fatalf("stored %v, want %s", stored, sent.Value)
				}
				return
			}
			var resp struct {
				Error struct {
					ErrorKey string `json:"error_key"`
				} `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Error.ErrorKey != "assistant_auth_invalid" {
				t.Fatalf("error_key %q, want assistant_auth_invalid (%v): %s", resp.Error.ErrorKey, err, w.Body.String())
			}
			if ok {
				t.Fatalf("a refused value was stored: %s", stored.Value)
			}
		})
	}
}

func TestSystemSettingSetHandler_Forbidden(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	body := `{"value":"MyBrand"}`
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/brand_name", bytes.NewBufferString(body))
	ctx := sysUserCtx()
	ctx = withChiParam(ctx, "key", "brand_name")
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Set(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSystemSettingSetHandler_EmptyValue(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	body := `{}`
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/brand_name", bytes.NewBufferString(body))
	ctx := sysAdminCtx()
	ctx = withChiParam(ctx, "key", "brand_name")
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Set(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSystemSettingDeleteHandler(t *testing.T) {
	h, repo := systemSettingTestSetup(t)
	repo.settings["brand_name"] = &model.SystemSetting{Key: "brand_name", Value: json.RawMessage(`"MyBrand"`), UpdatedAt: time.Now()}

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/settings/brand_name", nil)
	ctx := sysAdminCtx()
	ctx = withChiParam(ctx, "key", "brand_name")
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Delete(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSystemSettingDeleteHandler_NotFound(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/settings/nonexistent", nil)
	ctx := sysAdminCtx()
	ctx = withChiParam(ctx, "key", "nonexistent")
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Delete(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSystemSettingGetPublicHandler(t *testing.T) {
	h, repo := systemSettingTestSetup(t)
	repo.settings["brand_name"] = &model.SystemSetting{Key: "brand_name", Value: json.RawMessage(`"MyBrand"`), UpdatedAt: time.Now()}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/public", nil)
	w := httptest.NewRecorder()

	h.GetPublic(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	if data["brand_name"] != "MyBrand" {
		t.Fatalf("expected brand_name MyBrand, got %v", data["brand_name"])
	}
}

func TestSystemSettingGetPublicHandler_IncludesMaxUploadSize(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/public", nil)
	w := httptest.NewRecorder()

	h.GetPublic(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	got, ok := data[model.SettingMaxUploadSize].(float64)
	if !ok {
		t.Fatalf("expected %s to be a number, got %T", model.SettingMaxUploadSize, data[model.SettingMaxUploadSize])
	}
	if int64(got) != testMaxUploadSize {
		t.Fatalf("expected max_upload_size %d, got %d", testMaxUploadSize, int64(got))
	}
}

func TestSystemSettingGetPublicHandler_NoAuth(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	// No auth context - should still work
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/public", nil)
	w := httptest.NewRecorder()

	h.GetPublic(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

// --- SMTP handler tests ---

func TestGetSMTP_DefaultWhenNotConfigured(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings/smtp_config", nil)
	req = req.WithContext(sysAdminCtx())
	w := httptest.NewRecorder()

	h.GetSMTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Data model.SMTPConfig `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)

	if resp.Data.SMTPPort != 587 {
		t.Errorf("expected default smtp_port 587, got %d", resp.Data.SMTPPort)
	}
	if resp.Data.IMAPPort != 993 {
		t.Errorf("expected default imap_port 993, got %d", resp.Data.IMAPPort)
	}
	if resp.Data.Encryption != model.SMTPEncryptionSTARTTLS {
		t.Errorf("expected default encryption starttls, got %s", resp.Data.Encryption)
	}
}

func TestSetSMTP_SaveAndMaskPassword(t *testing.T) {
	h, repo := systemSettingTestSetup(t)

	cfg := model.SMTPConfig{
		Enabled:     true,
		SMTPHost:    "smtp.example.com",
		SMTPPort:    587,
		Username:    "user@example.com",
		Password:    "secret123",
		Encryption:  "starttls",
		FromAddress: "noreply@example.com",
		FromName:    "Test",
	}
	body, _ := json.Marshal(cfg)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/smtp_config", bytes.NewBuffer(body))
	req = req.WithContext(sysAdminCtx())
	w := httptest.NewRecorder()

	h.SetSMTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	// Response should have masked password
	var resp struct {
		Data model.SMTPConfig `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Data.Password != model.PasswordMask {
		t.Errorf("expected masked password in response, got %q", resp.Data.Password)
	}

	// Stored value should have encrypted password (not plaintext)
	stored := repo.settings[model.SettingSMTPConfig]
	if stored == nil {
		t.Fatal("smtp_config not stored in repo")
	}
	var storedCfg model.SMTPConfig
	json.Unmarshal(stored.Value, &storedCfg)
	if storedCfg.Password == "secret123" {
		t.Error("password should be encrypted in storage, not plaintext")
	}
	if storedCfg.Password == "" {
		t.Error("encrypted password should not be empty")
	}
}

func TestSetSMTP_PreservesExistingPassword(t *testing.T) {
	h, repo := systemSettingTestSetup(t)

	// First save with real password
	enc := testEncryptor(t)
	encrypted, _ := enc.Encrypt("original-pass")
	existing := model.SMTPConfig{
		Enabled:     true,
		SMTPHost:    "smtp.example.com",
		SMTPPort:    587,
		Username:    "user@example.com",
		Password:    encrypted,
		Encryption:  "starttls",
		FromAddress: "noreply@example.com",
	}
	raw, _ := json.Marshal(existing)
	repo.settings[model.SettingSMTPConfig] = &model.SystemSetting{Key: model.SettingSMTPConfig, Value: raw, UpdatedAt: time.Now()}

	// Update with masked password (should preserve original)
	cfg := model.SMTPConfig{
		Enabled:     true,
		SMTPHost:    "smtp.new.com",
		SMTPPort:    587,
		Username:    "user@example.com",
		Password:    model.PasswordMask,
		Encryption:  "starttls",
		FromAddress: "noreply@example.com",
	}
	body, _ := json.Marshal(cfg)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/smtp_config", bytes.NewBuffer(body))
	req = req.WithContext(sysAdminCtx())
	w := httptest.NewRecorder()

	h.SetSMTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	// Verify password was preserved
	stored := repo.settings[model.SettingSMTPConfig]
	var storedCfg model.SMTPConfig
	json.Unmarshal(stored.Value, &storedCfg)
	if storedCfg.Password != encrypted {
		t.Error("password should be preserved when masked value is sent")
	}
	// Verify host was updated
	if storedCfg.SMTPHost != "smtp.new.com" {
		t.Errorf("expected updated host smtp.new.com, got %s", storedCfg.SMTPHost)
	}
}

func TestSetSMTP_ValidationError(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	// Enabled but missing required fields
	cfg := model.SMTPConfig{
		Enabled: true,
		// Missing smtp_host, username, from_address, etc.
		SMTPPort:   587,
		Encryption: "starttls",
	}
	body, _ := json.Marshal(cfg)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/smtp_config", bytes.NewBuffer(body))
	req = req.WithContext(sysAdminCtx())
	w := httptest.NewRecorder()

	h.SetSMTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSetSMTP_DisabledSkipsValidation(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	// Disabled - should save even with empty fields
	cfg := model.SMTPConfig{Enabled: false}
	body, _ := json.Marshal(cfg)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/smtp_config", bytes.NewBuffer(body))
	req = req.WithContext(sysAdminCtx())
	w := httptest.NewRecorder()

	h.SetSMTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestGetSMTP_MasksPassword(t *testing.T) {
	h, repo := systemSettingTestSetup(t)

	enc := testEncryptor(t)
	encrypted, _ := enc.Encrypt("secret-pass")
	cfg := model.SMTPConfig{
		Enabled:     true,
		SMTPHost:    "smtp.example.com",
		SMTPPort:    587,
		Username:    "user",
		Password:    encrypted,
		Encryption:  "starttls",
		FromAddress: "test@example.com",
	}
	raw, _ := json.Marshal(cfg)
	repo.settings[model.SettingSMTPConfig] = &model.SystemSetting{Key: model.SettingSMTPConfig, Value: raw, UpdatedAt: time.Now()}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings/smtp_config", nil)
	req = req.WithContext(sysAdminCtx())
	w := httptest.NewRecorder()

	h.GetSMTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Data model.SMTPConfig `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Data.Password != model.PasswordMask {
		t.Errorf("expected masked password, got %q", resp.Data.Password)
	}
	if resp.Data.SMTPHost != "smtp.example.com" {
		t.Errorf("expected smtp host, got %q", resp.Data.SMTPHost)
	}
}

func TestTestSMTP_Forbidden(t *testing.T) {
	h, _ := systemSettingTestSetup(t)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/settings/smtp_config/test", nil)
	req = req.WithContext(sysUserCtx())
	w := httptest.NewRecorder()

	h.TestSMTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSystemSettingGetPublicHandler_LoomEnabled(t *testing.T) {
	for _, on := range []bool{false, true} {
		h, _ := systemSettingTestSetup(t)
		h.SetLoomEnabled(on)
		if on {
			h.SetLoomWebURL("http://loom.localhost:7420")
		}

		w := httptest.NewRecorder()
		h.GetPublic(w, httptest.NewRequest(http.MethodGet, "/api/v1/settings/public", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		var resp map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		data := resp["data"].(map[string]interface{})
		if data["loom_enabled"] != on {
			t.Fatalf("SetLoomEnabled(%v): loom_enabled = %v", on, data["loom_enabled"])
		}
		wantURL := ""
		if on {
			wantURL = "http://loom.localhost:7420"
		}
		if data["loom_web_url"] != wantURL {
			t.Fatalf("loom_web_url = %v, want %q", data["loom_web_url"], wantURL)
		}
	}
}

func TestGetPublic_CodeIntelligenceAvailable(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  bool
		want bool
	}{{"default", false, false}, {"configured", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := systemSettingTestSetup(t)
			if tc.set {
				h.SetCodeIntelligenceAvailable(true)
			}
			w := httptest.NewRecorder()
			h.GetPublic(w, httptest.NewRequest(http.MethodGet, "/api/v1/settings/public", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
			}
			var resp map[string]interface{}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			data := resp["data"].(map[string]interface{})
			got, present := data["code_intelligence_available"]
			if !present || got != tc.want {
				t.Fatalf("code_intelligence_available = %v (present %v), want %v", got, present, tc.want)
			}
		})
	}
}

func TestGetPublic_CodeGraphAvailable(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  bool
		want bool
	}{{"default", false, false}, {"configured", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := systemSettingTestSetup(t)
			if tc.set {
				h.SetCodeGraphAvailable(true)
			}
			w := httptest.NewRecorder()
			h.GetPublic(w, httptest.NewRequest(http.MethodGet, "/api/v1/settings/public", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
			}
			var resp map[string]interface{}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			data := resp["data"].(map[string]interface{})
			got, present := data["code_graph_available"]
			if !present || got != tc.want {
				t.Fatalf("code_graph_available = %v (present %v), want %v", got, present, tc.want)
			}
		})
	}
}

func TestSystemSettingHandler_PublicAssistantAvailable(t *testing.T) {
	for name, fn := range map[string]func(context.Context) bool{
		"available": func(context.Context) bool { return true },
		"nil":       nil,
	} {
		h, _ := systemSettingTestSetup(t)
		if fn != nil {
			h.SetAssistantAvailable(fn)
		}
		w := httptest.NewRecorder()
		h.GetPublic(w, httptest.NewRequest(http.MethodGet, "/api/v1/settings/public", nil))
		var resp map[string]map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if got, want := resp["data"]["assistant_available"], fn != nil; got != want {
			t.Fatalf("%s: assistant_available = %v, want %v", name, got, want)
		}
	}
}

// --- CI sync setting ---

const (
	ciSyncPath       = "/api/v1/admin/settings/github_ci_sync"
	ciSyncDefaultsJS = `{"enabled":true,"interval_seconds":60,"active_interval_seconds":15,"anon_interval_seconds":1800}`
	ciSyncSavedJS    = `{"enabled":false,"interval_seconds":600,"active_interval_seconds":30,"anon_interval_seconds":3600}`
)

// ciSyncRouter wires the routes main.go registers, the generic /{key} routes
// included, so a static path that lost to /{key} would show here.
func ciSyncRouter(t *testing.T) (http.Handler, *mockSystemSettingRepo) {
	t.Helper()
	repo := newMockSystemSettingRepo()
	svc := service.NewSystemSettingService(repo)
	svc.SetCISyncReader(service.NewCISyncSettingsReader(repo,
		model.CISyncSettings{Enabled: true, Interval: time.Minute, ActiveInterval: 15 * time.Second, AnonInterval: 30 * time.Minute}, zerolog.Nop()))
	enc := testEncryptor(t)
	h := NewSystemSettingHandler(svc, enc, email.NewSender(enc, repo), testMaxUploadSize)

	r := chi.NewRouter()
	r.Route("/api/v1/admin/settings", func(r chi.Router) {
		r.Route("/github_ci_sync", func(r chi.Router) {
			r.Get("/", h.GetCISync)
			r.Put("/", h.SetCISync)
			r.Delete("/", h.ResetCISync)
		})
		r.Route("/{key}", func(r chi.Router) {
			r.Get("/", h.Get)
			r.Put("/", h.Set)
			r.Delete("/", h.Delete)
		})
	})
	return r, repo
}

func serveCISync(r http.Handler, method, path, body string, ctx context.Context) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestCISyncSettings_GetReturnsDefaultsWhenNothingSaved(t *testing.T) {
	r, _ := ciSyncRouter(t)
	assertSettingData(t, serveCISync(r, http.MethodGet, ciSyncPath, "", sysAdminCtx()), http.StatusOK, ciSyncDefaultsJS)
}

func TestCISyncSettings_PutSavesAndGetReturnsIt(t *testing.T) {
	r, repo := ciSyncRouter(t)
	assertSettingData(t, serveCISync(r, http.MethodPut, ciSyncPath, ciSyncSavedJS, sysAdminCtx()), http.StatusOK, ciSyncSavedJS)
	assertSettingData(t, serveCISync(r, http.MethodGet, ciSyncPath, "", sysAdminCtx()), http.StatusOK, ciSyncSavedJS)
	if got := string(repo.settings[model.SettingGitHubCISync].Value); got != ciSyncSavedJS {
		t.Errorf("stored %s, want %s", got, ciSyncSavedJS)
	}
}

func TestCISyncSettings_PutRejectsInvalid(t *testing.T) {
	cases := map[string]string{
		"interval 14":             `{"enabled":true,"interval_seconds":14,"active_interval_seconds":5,"anon_interval_seconds":1800}`,
		"interval 86401":          `{"enabled":true,"interval_seconds":86401,"active_interval_seconds":15,"anon_interval_seconds":1800}`,
		"active 4":                `{"enabled":true,"interval_seconds":60,"active_interval_seconds":4,"anon_interval_seconds":1800}`,
		"active above interval":   `{"enabled":true,"interval_seconds":60,"active_interval_seconds":61,"anon_interval_seconds":1800}`,
		"anon 59":                 `{"enabled":true,"interval_seconds":60,"active_interval_seconds":15,"anon_interval_seconds":59}`,
		"missing enabled":         `{"interval_seconds":60,"active_interval_seconds":15,"anon_interval_seconds":1800}`,
		"missing interval":        `{"enabled":true,"active_interval_seconds":15,"anon_interval_seconds":1800}`,
		"missing active interval": `{"enabled":true,"interval_seconds":60,"anon_interval_seconds":1800}`,
		"missing anon":            `{"enabled":true,"interval_seconds":60,"active_interval_seconds":15}`,
		"fractional second":       `{"enabled":true,"interval_seconds":60.5,"active_interval_seconds":15,"anon_interval_seconds":1800}`,
		"not an object":           `[]`,
		"not json":                `nope`,
		"empty body":              ``,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			r, repo := ciSyncRouter(t)
			w := serveCISync(r, http.MethodPut, ciSyncPath, body, sysAdminCtx())
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), CodeValidationError) {
				t.Fatalf("status = %d, body %s; want 400 %s", w.Code, w.Body.String(), CodeValidationError)
			}
			if len(repo.settings) != 0 {
				t.Errorf("a rejected value was saved: %v", repo.settings)
			}
		})
	}
}

func TestCISyncSettings_GenericPutRejectsInvalid(t *testing.T) {
	repo := newMockSystemSettingRepo()
	enc := testEncryptor(t)
	h := NewSystemSettingHandler(service.NewSystemSettingService(repo), enc, email.NewSender(enc, repo), testMaxUploadSize)
	// Only the generic route: the setting cannot be saved invalid through it.
	r := chi.NewRouter()
	r.Put("/api/v1/admin/settings/{key}", h.Set)

	for name, value := range map[string]string{
		"active above interval": `{"enabled":true,"interval_seconds":60,"active_interval_seconds":61,"anon_interval_seconds":1800}`,
		"interval 14":           `{"enabled":true,"interval_seconds":14,"active_interval_seconds":5,"anon_interval_seconds":1800}`,
		"missing field":         `{"enabled":true,"interval_seconds":60,"anon_interval_seconds":1800}`,
	} {
		t.Run(name, func(t *testing.T) {
			w := serveCISync(r, http.MethodPut, ciSyncPath, `{"value":`+value+`}`, sysAdminCtx())
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), CodeValidationError) {
				t.Fatalf("status = %d, body %s; want 400 %s", w.Code, w.Body.String(), CodeValidationError)
			}
			if len(repo.settings) != 0 {
				t.Errorf("a rejected value was saved: %v", repo.settings)
			}
		})
	}
	valid := `{"value":` + ciSyncSavedJS + `}`
	if w := serveCISync(r, http.MethodPut, ciSyncPath, valid, sysAdminCtx()); w.Code != http.StatusOK {
		t.Fatalf("a valid value: status = %d, body %s", w.Code, w.Body.String())
	}
}

func TestCISyncSettings_DeleteReturnsToDefaults(t *testing.T) {
	r, repo := ciSyncRouter(t)
	serveCISync(r, http.MethodPut, ciSyncPath, ciSyncSavedJS, sysAdminCtx())

	for i := 0; i < 2; i++ { // the second time nothing is saved
		if w := serveCISync(r, http.MethodDelete, ciSyncPath, "", sysAdminCtx()); w.Code != http.StatusNoContent {
			t.Fatalf("DELETE #%d status = %d: %s", i+1, w.Code, w.Body.String())
		}
		if len(repo.settings) != 0 {
			t.Fatalf("setting still saved: %v", repo.settings)
		}
		assertSettingData(t, serveCISync(r, http.MethodGet, ciSyncPath, "", sysAdminCtx()), http.StatusOK, ciSyncDefaultsJS)
	}
}

func TestCISyncSettings_NonAdminForbidden(t *testing.T) {
	r, repo := ciSyncRouter(t)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if w := serveCISync(r, method, ciSyncPath, ciSyncSavedJS, sysUserCtx()); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), CodeForbidden) {
			t.Errorf("%s status = %d, body %s; want 403 %s", method, w.Code, w.Body.String(), CodeForbidden)
		}
	}
	if len(repo.settings) != 0 {
		t.Errorf("a forbidden request saved %v", repo.settings)
	}
}

func TestCISyncSettings_UnauthenticatedIs401(t *testing.T) {
	r, _ := ciSyncRouter(t)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if w := serveCISync(r, method, ciSyncPath, "", context.Background()); w.Code != http.StatusUnauthorized {
			t.Errorf("%s status = %d, want 401", method, w.Code)
		}
	}
}

func TestCISyncSettings_PutBodyReadErrorIs400(t *testing.T) {
	r, repo := ciSyncRouter(t)
	req := httptest.NewRequest(http.MethodPut, ciSyncPath, iotest.ErrReader(errors.New("connection reset"))).WithContext(sysAdminCtx())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	// The message tells this branch from the parse failure an empty body would
	// give, which is also a 400.
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), CodeValidationError) || !strings.Contains(w.Body.String(), "invalid request body") {
		t.Fatalf("status = %d, body %s; want 400 %s \"invalid request body\"", w.Code, w.Body.String(), CodeValidationError)
	}
	if len(repo.settings) != 0 {
		t.Errorf("a body that failed to read saved %v", repo.settings)
	}
}

// --- Issue sync setting ---

const (
	issueSyncPath       = "/api/v1/admin/settings/github_issue_sync"
	issueSyncDefaultsJS = `{"enabled":true,"interval_seconds":300,"anon_interval_seconds":1800}`
)

// issueSyncRouter wires the routes main.go registers, the generic /{key}
// routes included, so a static path that lost to /{key} would show here.
func issueSyncRouter(t *testing.T) (http.Handler, *mockSystemSettingRepo) {
	t.Helper()
	repo := newMockSystemSettingRepo()
	svc := service.NewSystemSettingService(repo)
	svc.SetIssueSyncReader(service.NewIssueSyncSettingsReader(repo,
		model.IssueSyncSettings{Enabled: true, Interval: 5 * time.Minute, AnonInterval: 30 * time.Minute}, zerolog.Nop()))
	enc := testEncryptor(t)
	h := NewSystemSettingHandler(svc, enc, email.NewSender(enc, repo), testMaxUploadSize)

	r := chi.NewRouter()
	r.Route("/api/v1/admin/settings", func(r chi.Router) {
		r.Route("/github_issue_sync", func(r chi.Router) {
			r.Get("/", h.GetIssueSync)
			r.Put("/", h.SetIssueSync)
			r.Delete("/", h.ResetIssueSync)
		})
		r.Route("/{key}", func(r chi.Router) {
			r.Get("/", h.Get)
			r.Put("/", h.Set)
			r.Delete("/", h.Delete)
		})
	})
	return r, repo
}

func serveIssueSync(r http.Handler, method, body string, ctx context.Context) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, issueSyncPath, strings.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func assertSettingData(t *testing.T, w *httptest.ResponseRecorder, wantStatus int, wantData string) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d: %s", w.Code, wantStatus, w.Body.String())
	}
	var resp struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("body %s: %v", w.Body.String(), err)
	}
	var got, want any
	if err := json.Unmarshal(resp.Data, &got); err != nil {
		t.Fatalf("data %s: %v", resp.Data, err)
	}
	_ = json.Unmarshal([]byte(wantData), &want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("data = %s, want %s", resp.Data, wantData)
	}
}

func TestIssueSyncSettings_GetReturnsDefaultsWhenNothingSaved(t *testing.T) {
	r, _ := issueSyncRouter(t)
	assertSettingData(t, serveIssueSync(r, http.MethodGet, "", sysAdminCtx()), http.StatusOK, issueSyncDefaultsJS)
}

func TestIssueSyncSettings_PutSavesAndGetReturnsIt(t *testing.T) {
	r, repo := issueSyncRouter(t)
	saved := `{"enabled":false,"interval_seconds":600,"anon_interval_seconds":3600}`
	assertSettingData(t, serveIssueSync(r, http.MethodPut, saved, sysAdminCtx()), http.StatusOK, saved)
	assertSettingData(t, serveIssueSync(r, http.MethodGet, "", sysAdminCtx()), http.StatusOK, saved)
	if got := string(repo.settings[model.SettingGitHubIssueSync].Value); got != saved {
		t.Errorf("stored %s, want %s", got, saved)
	}
}

func TestIssueSyncSettings_PutRejectsInvalid(t *testing.T) {
	cases := map[string]string{
		"interval 59":          `{"enabled":true,"interval_seconds":59,"anon_interval_seconds":1800}`,
		"anon interval 86401":  `{"enabled":true,"interval_seconds":300,"anon_interval_seconds":86401}`,
		"missing enabled":      `{"interval_seconds":300,"anon_interval_seconds":1800}`,
		"missing interval":     `{"enabled":true,"anon_interval_seconds":1800}`,
		"missing anon":         `{"enabled":true,"interval_seconds":300}`,
		"interval as a string": `{"enabled":true,"interval_seconds":"300","anon_interval_seconds":1800}`,
		"not an object":        `[]`,
		"not json":             `nope`,
		"empty body":           ``,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			r, repo := issueSyncRouter(t)
			w := serveIssueSync(r, http.MethodPut, body, sysAdminCtx())
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), CodeValidationError) {
				t.Fatalf("status = %d, body %s; want 400 %s", w.Code, w.Body.String(), CodeValidationError)
			}
			if len(repo.settings) != 0 {
				t.Errorf("a rejected value was saved: %v", repo.settings)
			}
		})
	}
}

func TestIssueSyncSettings_DeleteReturnsToDefaults(t *testing.T) {
	r, repo := issueSyncRouter(t)
	serveIssueSync(r, http.MethodPut, `{"enabled":false,"interval_seconds":600,"anon_interval_seconds":3600}`, sysAdminCtx())

	for i := 0; i < 2; i++ { // the second time nothing is saved
		if w := serveIssueSync(r, http.MethodDelete, "", sysAdminCtx()); w.Code != http.StatusNoContent {
			t.Fatalf("DELETE #%d status = %d: %s", i+1, w.Code, w.Body.String())
		}
		if len(repo.settings) != 0 {
			t.Fatalf("setting still saved: %v", repo.settings)
		}
		assertSettingData(t, serveIssueSync(r, http.MethodGet, "", sysAdminCtx()), http.StatusOK, issueSyncDefaultsJS)
	}
}

func TestIssueSyncSettings_NonAdminForbidden(t *testing.T) {
	r, repo := issueSyncRouter(t)
	body := `{"enabled":false,"interval_seconds":600,"anon_interval_seconds":3600}`
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if w := serveIssueSync(r, method, body, sysUserCtx()); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), CodeForbidden) {
			t.Errorf("%s status = %d, body %s; want 403 %s", method, w.Code, w.Body.String(), CodeForbidden)
		}
	}
	if len(repo.settings) != 0 {
		t.Errorf("a forbidden request saved %v", repo.settings)
	}
}

func TestIssueSyncSettings_UnauthenticatedIs401(t *testing.T) {
	r, _ := issueSyncRouter(t)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if w := serveIssueSync(r, method, "", context.Background()); w.Code != http.StatusUnauthorized {
			t.Errorf("%s status = %d, want 401", method, w.Code)
		}
	}
}

// --- Server log retention setting ---

const (
	serverLogRetentionPath       = "/api/v1/admin/settings/server_log_retention"
	serverLogRetentionDefaultsJS = `{"max_age_days":30,"max_size_mb":1024}`
)

// serverLogRetentionRouter wires the routes main.go registers, the generic
// /{key} routes included, so a static path that lost to /{key} would show here.
func serverLogRetentionRouter(t *testing.T) (http.Handler, *mockSystemSettingRepo) {
	t.Helper()
	repo := newMockSystemSettingRepo()
	svc := service.NewSystemSettingService(repo)
	svc.SetServerLogRetentionReader(service.NewServerLogRetentionReader(repo,
		model.ServerLogRetention{MaxAgeDays: 30, MaxSizeMB: 1024}, zerolog.Nop()))
	enc := testEncryptor(t)
	h := NewSystemSettingHandler(svc, enc, email.NewSender(enc, repo), testMaxUploadSize)

	r := chi.NewRouter()
	r.Route("/api/v1/admin/settings", func(r chi.Router) {
		r.Route("/server_log_retention", func(r chi.Router) {
			r.Get("/", h.GetServerLogRetention)
			r.Put("/", h.SetServerLogRetention)
			r.Delete("/", h.ResetServerLogRetention)
		})
		r.Route("/{key}", func(r chi.Router) {
			r.Get("/", h.Get)
			r.Put("/", h.Set)
			r.Delete("/", h.Delete)
		})
	})
	return r, repo
}

func serveServerLogRetention(r http.Handler, method, body string, ctx context.Context) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, serverLogRetentionPath, strings.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestServerLogRetention_GetReturnsDefaultsWhenNothingSaved(t *testing.T) {
	r, _ := serverLogRetentionRouter(t)
	assertSettingData(t, serveServerLogRetention(r, http.MethodGet, "", sysAdminCtx()), http.StatusOK, serverLogRetentionDefaultsJS)
}

func TestServerLogRetention_PutSavesAndGetReturnsIt(t *testing.T) {
	r, repo := serverLogRetentionRouter(t)
	saved := `{"max_age_days":7,"max_size_mb":64}`
	assertSettingData(t, serveServerLogRetention(r, http.MethodPut, saved, sysAdminCtx()), http.StatusOK, saved)
	assertSettingData(t, serveServerLogRetention(r, http.MethodGet, "", sysAdminCtx()), http.StatusOK, saved)
	if got := string(repo.settings[model.SettingServerLogRetention].Value); got != saved {
		t.Errorf("stored %s, want %s", got, saved)
	}
}

func TestServerLogRetention_PutRejectsInvalid(t *testing.T) {
	cases := map[string]string{
		"age 0":           `{"max_age_days":0,"max_size_mb":1024}`,
		"age 3651":        `{"max_age_days":3651,"max_size_mb":1024}`,
		"size 8":          `{"max_age_days":30,"max_size_mb":8}`,
		"size 1048577":    `{"max_age_days":30,"max_size_mb":1048577}`,
		"missing age":     `{"max_size_mb":1024}`,
		"missing size":    `{"max_age_days":30}`,
		"age as a string": `{"max_age_days":"30","max_size_mb":1024}`,
		"age fractional":  `{"max_age_days":1.5,"max_size_mb":1024}`,
		"unknown field":   `{"max_age_days":30,"max_size_mb":1024,"x":1}`,
		"not an object":   `[]`,
		"not json":        `nope`,
		"empty body":      ``,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			r, repo := serverLogRetentionRouter(t)
			w := serveServerLogRetention(r, http.MethodPut, body, sysAdminCtx())
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), CodeValidationError) {
				t.Fatalf("status = %d, body %s; want 400 %s", w.Code, w.Body.String(), CodeValidationError)
			}
			if len(repo.settings) != 0 {
				t.Errorf("a rejected value was saved: %v", repo.settings)
			}
		})
	}
}

func TestServerLogRetention_DeleteReturnsToDefaults(t *testing.T) {
	r, repo := serverLogRetentionRouter(t)
	serveServerLogRetention(r, http.MethodPut, `{"max_age_days":7,"max_size_mb":64}`, sysAdminCtx())

	for i := 0; i < 2; i++ { // the second time nothing is saved
		if w := serveServerLogRetention(r, http.MethodDelete, "", sysAdminCtx()); w.Code != http.StatusNoContent {
			t.Fatalf("DELETE #%d status = %d: %s", i+1, w.Code, w.Body.String())
		}
		if len(repo.settings) != 0 {
			t.Fatalf("setting still saved: %v", repo.settings)
		}
		assertSettingData(t, serveServerLogRetention(r, http.MethodGet, "", sysAdminCtx()), http.StatusOK, serverLogRetentionDefaultsJS)
	}
}

func TestServerLogRetention_NonAdminForbidden(t *testing.T) {
	r, repo := serverLogRetentionRouter(t)
	body := `{"max_age_days":7,"max_size_mb":64}`
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if w := serveServerLogRetention(r, method, body, sysUserCtx()); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), CodeForbidden) {
			t.Errorf("%s status = %d, body %s; want 403 %s", method, w.Code, w.Body.String(), CodeForbidden)
		}
	}
	if len(repo.settings) != 0 {
		t.Errorf("a forbidden request saved %v", repo.settings)
	}
}

func TestServerLogRetention_UnauthenticatedIs401(t *testing.T) {
	r, repo := serverLogRetentionRouter(t)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if w := serveServerLogRetention(r, method, `{"max_age_days":7,"max_size_mb":64}`, context.Background()); w.Code != http.StatusUnauthorized {
			t.Errorf("%s status = %d, want 401", method, w.Code)
		}
	}
	if len(repo.settings) != 0 {
		t.Errorf("an unauthenticated request saved %v", repo.settings)
	}
}

// failingSettingRepo fails every read and write, as a database that is down
// does; the handler answers 500 without leaking the cause.
type failingSettingRepo struct{ *mockSystemSettingRepo }

func (failingSettingRepo) Upsert(context.Context, *model.SystemSetting) error {
	return errors.New("database is down: secret-detail")
}
func (failingSettingRepo) Get(context.Context, string) (*model.SystemSetting, error) {
	return nil, errors.New("database is down: secret-detail")
}
func (failingSettingRepo) Delete(context.Context, string) error {
	return errors.New("database is down: secret-detail")
}

func TestServerLogRetention_StoreFailureIs500WithoutTheCause(t *testing.T) {
	repo := failingSettingRepo{newMockSystemSettingRepo()}
	svc := service.NewSystemSettingService(repo)
	svc.SetServerLogRetentionReader(service.NewServerLogRetentionReader(repo,
		model.ServerLogRetention{MaxAgeDays: 30, MaxSizeMB: 1024}, zerolog.Nop()))
	enc := testEncryptor(t)
	h := NewSystemSettingHandler(svc, enc, email.NewSender(enc, repo), testMaxUploadSize)
	r := chi.NewRouter()
	r.Get("/api/v1/admin/settings/server_log_retention", h.GetServerLogRetention)
	r.Put("/api/v1/admin/settings/server_log_retention", h.SetServerLogRetention)
	r.Delete("/api/v1/admin/settings/server_log_retention", h.ResetServerLogRetention)

	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		w := serveServerLogRetention(r, method, `{"max_age_days":7,"max_size_mb":64}`, sysAdminCtx())
		if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "secret-detail") {
			t.Errorf("%s status = %d, body %s; want 500 without the cause", method, w.Code, w.Body.String())
		}
	}
}

// erroringBody fails the first read, as a client that hangs up mid-request does.
type erroringBody struct{}

func (erroringBody) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestServerLogRetention_UnreadableBodyIs400(t *testing.T) {
	r, repo := serverLogRetentionRouter(t)
	req := httptest.NewRequest(http.MethodPut, serverLogRetentionPath, erroringBody{}).WithContext(sysAdminCtx())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), CodeValidationError) {
		t.Fatalf("status = %d, body %s; want 400 %s", w.Code, w.Body.String(), CodeValidationError)
	}
	if len(repo.settings) != 0 {
		t.Errorf("an unreadable request saved %v", repo.settings)
	}
}

// assistant_context7 decides whether a claude process can reach Context7, so
// only a JSON boolean is stored.
func TestSystemSettingSetHandler_AssistantContext7(t *testing.T) {
	cases := []struct {
		body   string
		status int
	}{
		{`{"value":true}`, http.StatusOK},
		{`{"value":false}`, http.StatusOK},
		{`{"value":"true"}`, http.StatusBadRequest},
		{`{"value":1}`, http.StatusBadRequest},
		{`{"value":null}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.body, func(t *testing.T) {
			h, repo := systemSettingTestSetup(t)
			req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/assistant_context7", bytes.NewBufferString(tc.body))
			req = req.WithContext(withChiParam(sysAdminCtx(), "key", "assistant_context7"))
			w := httptest.NewRecorder()

			h.Set(w, req)

			if w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			stored, ok := repo.settings["assistant_context7"]
			if tc.status == http.StatusOK {
				var sent struct {
					Value json.RawMessage `json:"value"`
				}
				_ = json.Unmarshal([]byte(tc.body), &sent)
				if !ok || string(stored.Value) != string(sent.Value) {
					t.Fatalf("stored %v, want %s", stored, sent.Value)
				}
				return
			}
			var resp struct {
				Error struct {
					ErrorKey string `json:"error_key"`
				} `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Error.ErrorKey != "assistant_context7_invalid" {
				t.Fatalf("error_key %q, want assistant_context7_invalid (%v): %s", resp.Error.ErrorKey, err, w.Body.String())
			}
			if ok {
				t.Fatalf("a refused value was stored: %s", stored.Value)
			}
		})
	}
}

// feature_assistant_waiting sends chat text to the model provider, so the
// generic admin PUT refuses it until a provider key is saved.
func TestSystemSettingHandler_Set_AssistantWaitingWithoutProvider(t *testing.T) {
	repo := newMockSystemSettingRepo()
	svc := service.NewSystemSettingService(repo)
	svc.SetModelProviderCheck(func(context.Context) error { return modelprovider.ErrNotConfigured })
	enc := testEncryptor(t)
	h := NewSystemSettingHandler(svc, enc, email.NewSender(enc, repo), testMaxUploadSize)

	const key = "feature_assistant_waiting"
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/"+key, bytes.NewBufferString(`{"value":true}`))
	req = req.WithContext(withChiParam(sysAdminCtx(), "key", key))
	w := httptest.NewRecorder()

	h.Set(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Error struct {
			ErrorKey string `json:"error_key"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Error.ErrorKey != "feature_assistant_waiting_needs_provider" {
		t.Fatalf("error_key %q (%v): %s", resp.Error.ErrorKey, err, w.Body.String())
	}
	if _, ok := repo.settings[key]; ok {
		t.Fatal("a refused value was stored")
	}
}

// assistant_max_chats and assistant_run_concurrency are read live by the
// assistant, so only a whole number from 1 to 16 is stored; deleting one
// returns it to its default.
func TestSystemSettingSetHandler_AssistantLimits(t *testing.T) {
	cases := []struct {
		body   string
		status int
	}{
		{`{"value":1}`, http.StatusOK},
		{`{"value":16}`, http.StatusOK},
		{`{"value":0}`, http.StatusBadRequest},
		{`{"value":17}`, http.StatusBadRequest},
		{`{"value":2.5}`, http.StatusBadRequest},
		{`{"value":"4"}`, http.StatusBadRequest},
		{`{"value":null}`, http.StatusBadRequest},
	}
	for _, key := range []string{"assistant_max_chats", "assistant_run_concurrency"} {
		for _, tc := range cases {
			t.Run(key+" "+tc.body, func(t *testing.T) {
				h, repo := systemSettingTestSetup(t)
				req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/"+key, bytes.NewBufferString(tc.body))
				req = req.WithContext(withChiParam(sysAdminCtx(), "key", key))
				w := httptest.NewRecorder()

				h.Set(w, req)

				if w.Code != tc.status {
					t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
				}
				stored, ok := repo.settings[key]
				if tc.status == http.StatusOK {
					var sent struct {
						Value json.RawMessage `json:"value"`
					}
					_ = json.Unmarshal([]byte(tc.body), &sent)
					if !ok || string(stored.Value) != string(sent.Value) {
						t.Fatalf("stored %v, want %s", stored, sent.Value)
					}

					// Clearing it: the generic delete removes the row.
					req = httptest.NewRequest(http.MethodDelete, "/api/v1/admin/settings/"+key, nil)
					req = req.WithContext(withChiParam(sysAdminCtx(), "key", key))
					w = httptest.NewRecorder()
					h.Delete(w, req)
					if w.Code != http.StatusNoContent {
						t.Fatalf("delete: status %d: %s", w.Code, w.Body.String())
					}
					if _, ok := repo.settings[key]; ok {
						t.Fatal("delete left the setting stored")
					}
					return
				}
				var resp struct {
					Error struct {
						ErrorKey string `json:"error_key"`
					} `json:"error"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Error.ErrorKey != "assistant_limit_invalid" {
					t.Fatalf("error_key %q, want assistant_limit_invalid (%v): %s", resp.Error.ErrorKey, err, w.Body.String())
				}
				if ok {
					t.Fatalf("a refused value was stored: %s", stored.Value)
				}
			})
		}
	}
}
