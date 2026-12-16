package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aidan-bailey/weaver/internal/crypto"
	"github.com/aidan-bailey/weaver/internal/email"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

const modelProviderPath = "/api/v1/admin/settings/model_provider"

// modelProviderRouter wires the routes main.go registers, the generic /{key}
// routes included and after /model_provider, so a static path that lost to
// /{key} would show here. It also returns the handler for the tests that call
// a generic handler directly.
func modelProviderRouter(t *testing.T) (http.Handler, *mockSystemSettingRepo, *crypto.Encryptor, *SystemSettingHandler) {
	t.Helper()
	repo := newMockSystemSettingRepo()
	svc := service.NewSystemSettingService(repo)
	enc := testEncryptor(t)
	h := NewSystemSettingHandler(svc, enc, email.NewSender(enc, repo), testMaxUploadSize)

	r := chi.NewRouter()
	r.Route("/api/v1/admin/settings", func(r chi.Router) {
		r.Get("/", h.List)
		r.Route("/model_provider", func(r chi.Router) {
			r.Get("/", h.GetModelProvider)
			r.Put("/", h.SetModelProvider)
			r.Delete("/", h.DeleteModelProvider)
		})
		r.Route("/{key}", func(r chi.Router) {
			r.Get("/", h.Get)
			r.Put("/", h.Set)
			r.Delete("/", h.Delete)
		})
	})
	return r, repo, enc, h
}

func mpDo(r http.Handler, method, body string, ctx context.Context) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, modelProviderPath, strings.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func mpPut(r http.Handler, body string, ctx context.Context) *httptest.ResponseRecorder {
	return mpDo(r, http.MethodPut, body, ctx)
}

func mpGet(r http.Handler, ctx context.Context) *httptest.ResponseRecorder {
	return mpDo(r, http.MethodGet, "", ctx)
}

func mpStored(t *testing.T, repo *mockSystemSettingRepo) model.ModelProviderConfig {
	t.Helper()
	s, ok := repo.settings[model.SettingModelProvider]
	if !ok {
		t.Fatal("no model_provider stored")
	}
	var cfg model.ModelProviderConfig
	if err := json.Unmarshal(s.Value, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

type mpData struct {
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	BaseURL       string `json:"base_url"`
	APIKey        string `json:"api_key"`
	KeyUnreadable bool   `json:"key_unreadable"`
}

func mpDecode(t *testing.T, w *httptest.ResponseRecorder, wantStatus int) mpData {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d: %s", w.Code, wantStatus, w.Body.String())
	}
	var resp struct {
		Data mpData `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("body %s: %v", w.Body.String(), err)
	}
	return resp.Data
}

func mpErrorKey(t *testing.T, w *httptest.ResponseRecorder, wantStatus int) string {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d: %s", w.Code, wantStatus, w.Body.String())
	}
	var resp struct {
		Error struct {
			ErrorKey string `json:"error_key"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("body %s: %v", w.Body.String(), err)
	}
	return resp.Error.ErrorKey
}

func mpDecrypt(t *testing.T, enc *crypto.Encryptor, ciphertext string) string {
	t.Helper()
	plain, err := enc.Decrypt(ciphertext)
	if err != nil {
		t.Fatalf("stored key does not decrypt: %v", err)
	}
	return plain
}

const mpFirstSave = `{"provider":"anthropic","model":"claude-haiku-5-5","base_url":"","api_key":"sk-ant-test-1"}`

func TestModelProvider_GetDefaults(t *testing.T) {
	r, _, _, _ := modelProviderRouter(t)
	d := mpDecode(t, mpGet(r, sysAdminCtx()), http.StatusOK)
	if d != (mpData{Provider: "anthropic", Model: "claude-haiku-5-5"}) {
		t.Fatalf("defaults = %+v", d)
	}
}

func TestModelProvider_PutStoresCiphertext(t *testing.T) {
	r, repo, enc, _ := modelProviderRouter(t)
	w := mpPut(r, mpFirstSave, sysAdminCtx())
	d := mpDecode(t, w, http.StatusOK)
	if d.APIKey != model.PasswordMask || d.KeyUnreadable {
		t.Fatalf("response = %+v", d)
	}
	stored := mpStored(t, repo)
	if stored.APIKey == "sk-ant-test-1" || mpDecrypt(t, enc, stored.APIKey) != "sk-ant-test-1" {
		t.Fatalf("stored key = %q", stored.APIKey)
	}
	if body := w.Body.String(); strings.Contains(body, "sk-ant-test-1") || strings.Contains(body, stored.APIKey) {
		t.Fatalf("response leaks the key: %s", body)
	}
	if d := mpDecode(t, mpGet(r, sysAdminCtx()), http.StatusOK); d.APIKey != model.PasswordMask {
		t.Fatalf("GET after save = %+v", d)
	}
}

func TestModelProvider_PutKeepsKey(t *testing.T) {
	r, repo, _, _ := modelProviderRouter(t)
	mpDecode(t, mpPut(r, mpFirstSave, sysAdminCtx()), http.StatusOK)
	first := mpStored(t, repo).APIKey

	mpDecode(t, mpPut(r, `{"model":"claude-sonnet-5-5","api_key":"••••••••"}`, sysAdminCtx()), http.StatusOK)
	if got := mpStored(t, repo); got.APIKey != first || got.Model != "claude-sonnet-5-5" {
		t.Fatalf("after mask: %+v", got)
	}
	mpDecode(t, mpPut(r, `{"model":"claude-opus-5-5","api_key":""}`, sysAdminCtx()), http.StatusOK)
	if got := mpStored(t, repo); got.APIKey != first || got.Model != "claude-opus-5-5" {
		t.Fatalf("after empty: %+v", got)
	}
}

func TestModelProvider_PutReplacesKey(t *testing.T) {
	r, repo, enc, _ := modelProviderRouter(t)
	mpDecode(t, mpPut(r, mpFirstSave, sysAdminCtx()), http.StatusOK)
	mpDecode(t, mpPut(r, `{"api_key":"sk-ant-test-2"}`, sysAdminCtx()), http.StatusOK)
	if got := mpDecrypt(t, enc, mpStored(t, repo).APIKey); got != "sk-ant-test-2" {
		t.Fatalf("stored key = %q", got)
	}
}

func TestModelProvider_PutTrimsKey(t *testing.T) {
	r, repo, enc, _ := modelProviderRouter(t)
	mpDecode(t, mpPut(r, "{\"api_key\":\"  sk-ant-test-1\\n\"}", sysAdminCtx()), http.StatusOK)
	if got := mpDecrypt(t, enc, mpStored(t, repo).APIKey); got != "sk-ant-test-1" {
		t.Fatalf("stored key = %q", got)
	}
}

func TestModelProvider_PutWithoutKeyWhenNoneStored(t *testing.T) {
	for _, key := range []string{"", "••••••••"} {
		r, repo, _, _ := modelProviderRouter(t)
		w := mpPut(r, `{"api_key":"`+key+`"}`, sysAdminCtx())
		if got := mpErrorKey(t, w, http.StatusBadRequest); got != "model_provider_key_required" {
			t.Fatalf("key %q: error_key = %q", key, got)
		}
		if _, ok := repo.settings[model.SettingModelProvider]; ok {
			t.Fatalf("key %q: a refused save stored the setting", key)
		}
	}
}

func TestModelProvider_PutValidation(t *testing.T) {
	cases := []struct{ name, body, key string }{
		{"provider", `{"provider":"openai","api_key":"sk-ant-test-1"}`, "model_provider_provider_invalid"},
		{"model", `{"model":"a b","api_key":"sk-ant-test-1"}`, "model_provider_model_invalid"},
		{"base_url", `{"base_url":"ftp://x","api_key":"sk-ant-test-1"}`, "model_provider_base_url_invalid"},
		{"key with space", `{"api_key":"sk ant"}`, "model_provider_key_invalid"},
		{"key with mask prefix", `{"api_key":"••••••••x"}`, "model_provider_key_invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, repo, _, _ := modelProviderRouter(t)
			if got := mpErrorKey(t, mpPut(r, tc.body, sysAdminCtx()), http.StatusBadRequest); got != tc.key {
				t.Fatalf("error_key = %q, want %q", got, tc.key)
			}
			if _, ok := repo.settings[model.SettingModelProvider]; ok {
				t.Fatal("a refused save stored the setting")
			}
		})
	}
	t.Run("not json", func(t *testing.T) {
		r, repo, _, _ := modelProviderRouter(t)
		if w := mpPut(r, `not json`, sysAdminCtx()); w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", w.Code)
		}
		if _, ok := repo.settings[model.SettingModelProvider]; ok {
			t.Fatal("a refused save stored the setting")
		}
	})
}

func TestModelProvider_PutDefaultsBlankFields(t *testing.T) {
	r, repo, _, _ := modelProviderRouter(t)
	mpDecode(t, mpPut(r, `{"api_key":"sk-ant-test-1"}`, sysAdminCtx()), http.StatusOK)
	if got := mpStored(t, repo); got.Provider != "anthropic" || got.Model != "claude-haiku-5-5" {
		t.Fatalf("stored = %+v", got)
	}
}

func storeUnreadableModelProvider(repo *mockSystemSettingRepo) {
	raw, _ := json.Marshal(model.ModelProviderConfig{Provider: "anthropic", Model: "claude-haiku-5-5", APIKey: "not-ciphertext"})
	repo.settings[model.SettingModelProvider] = &model.SystemSetting{Key: model.SettingModelProvider, Value: raw}
}

func TestModelProvider_GetUnreadableKey(t *testing.T) {
	r, repo, _, _ := modelProviderRouter(t)
	storeUnreadableModelProvider(repo)
	w := mpGet(r, sysAdminCtx())
	d := mpDecode(t, w, http.StatusOK)
	if d.APIKey != "" || !d.KeyUnreadable {
		t.Fatalf("response = %+v", d)
	}
	if strings.Contains(w.Body.String(), "not-ciphertext") {
		t.Fatalf("response leaks the stored value: %s", w.Body.String())
	}
}

func TestModelProvider_PutKeepingUnreadableKey(t *testing.T) {
	r, repo, enc, _ := modelProviderRouter(t)
	storeUnreadableModelProvider(repo)

	// Both ways of keeping the stored key: an empty one, and the mask the form sends back.
	for _, kept := range []string{"", model.PasswordMask} {
		if got := mpErrorKey(t, mpPut(r, `{"api_key":"`+kept+`"}`, sysAdminCtx()), http.StatusBadRequest); got != "model_provider_key_required" {
			t.Fatalf("api_key %q: error_key = %q", kept, got)
		}
	}
	d := mpDecode(t, mpPut(r, `{"api_key":"sk-ant-test-1"}`, sysAdminCtx()), http.StatusOK)
	if d.APIKey != model.PasswordMask || d.KeyUnreadable {
		t.Fatalf("response = %+v", d)
	}
	if got := mpDecrypt(t, enc, mpStored(t, repo).APIKey); got != "sk-ant-test-1" {
		t.Fatalf("stored key = %q", got)
	}
}

func TestModelProvider_Delete(t *testing.T) {
	r, repo, _, _ := modelProviderRouter(t)
	mpDecode(t, mpPut(r, mpFirstSave, sysAdminCtx()), http.StatusOK)

	if w := mpDo(r, http.MethodDelete, "", sysAdminCtx()); w.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d: %s", w.Code, w.Body.String())
	}
	if _, ok := repo.settings[model.SettingModelProvider]; ok {
		t.Fatal("setting still stored after delete")
	}
	if d := mpDecode(t, mpGet(r, sysAdminCtx()), http.StatusOK); d != (mpData{Provider: "anthropic", Model: "claude-haiku-5-5"}) {
		t.Fatalf("GET after delete = %+v", d)
	}
	if w := mpDo(r, http.MethodDelete, "", sysAdminCtx()); w.Code != http.StatusNoContent {
		t.Fatalf("second delete status = %d", w.Code)
	}
}

func TestModelProvider_NonAdmin(t *testing.T) {
	r, repo, _, _ := modelProviderRouter(t)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		body := ""
		if method == http.MethodPut {
			body = mpFirstSave
		}
		if w := mpDo(r, method, body, sysUserCtx()); w.Code != http.StatusForbidden {
			t.Fatalf("%s as user: status = %d, want 403", method, w.Code)
		}
		if w := mpDo(r, method, body, context.Background()); w.Code != http.StatusUnauthorized {
			t.Fatalf("%s without auth: status = %d, want 401", method, w.Code)
		}
	}
	if _, ok := repo.settings[model.SettingModelProvider]; ok {
		t.Fatal("a refused call stored the setting")
	}
}

func TestModelProvider_GenericReadMasks(t *testing.T) {
	r, repo, _, h := modelProviderRouter(t)
	mpDecode(t, mpPut(r, mpFirstSave, sysAdminCtx()), http.StatusOK)
	ciphertext := mpStored(t, repo).APIKey

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil).WithContext(sysAdminCtx())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d", w.Code)
	}
	if strings.Contains(w.Body.String(), ciphertext) {
		t.Fatalf("list leaks the ciphertext: %s", w.Body.String())
	}
	var list struct {
		Data []struct {
			Key   string `json:"key"`
			Value mpData `json:"value"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range list.Data {
		if e.Key == model.SettingModelProvider {
			found = true
			if e.Value.APIKey != model.PasswordMask {
				t.Fatalf("list api_key = %q", e.Value.APIKey)
			}
		}
	}
	if !found {
		t.Fatal("list has no model_provider entry")
	}

	gw := httptest.NewRecorder()
	h.Get(gw, httptest.NewRequest(http.MethodGet, modelProviderPath, nil).
		WithContext(withChiParam(sysAdminCtx(), "key", model.SettingModelProvider)))
	if gw.Code != http.StatusOK || strings.Contains(gw.Body.String(), ciphertext) {
		t.Fatalf("generic get: status %d, body %s", gw.Code, gw.Body.String())
	}
	var one struct {
		Data struct {
			Value mpData `json:"value"`
		} `json:"data"`
	}
	if err := json.Unmarshal(gw.Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if one.Data.Value.APIKey != model.PasswordMask {
		t.Fatalf("generic get api_key = %q", one.Data.Value.APIKey)
	}
}

func TestModelProvider_GenericWriteRefused(t *testing.T) {
	r, repo, _, h := modelProviderRouter(t)
	mpDecode(t, mpPut(r, mpFirstSave, sysAdminCtx()), http.StatusOK)
	before := string(repo.settings[model.SettingModelProvider].Value)
	ctx := withChiParam(sysAdminCtx(), "key", model.SettingModelProvider)

	sw := httptest.NewRecorder()
	h.Set(sw, httptest.NewRequest(http.MethodPut, modelProviderPath,
		strings.NewReader(`{"value":{"provider":"anthropic","model":"x","api_key":"plain"}}`)).WithContext(ctx))
	if got := mpErrorKey(t, sw, http.StatusBadRequest); got != "model_provider_generic_write" {
		t.Fatalf("Set error_key = %q", got)
	}
	dw := httptest.NewRecorder()
	h.Delete(dw, httptest.NewRequest(http.MethodDelete, modelProviderPath, nil).WithContext(ctx))
	if got := mpErrorKey(t, dw, http.StatusBadRequest); got != "model_provider_generic_write" {
		t.Fatalf("Delete error_key = %q", got)
	}
	if got := string(repo.settings[model.SettingModelProvider].Value); got != before {
		t.Fatalf("stored value changed: %s", got)
	}
}
