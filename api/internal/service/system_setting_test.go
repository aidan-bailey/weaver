package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/modelprovider"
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

// --- Test helpers ---

func newTestSystemSettingService() (*SystemSettingService, *mockSystemSettingRepo) {
	repo := newMockSystemSettingRepo()
	svc := NewSystemSettingService(repo)
	return svc, repo
}

func adminInfo() *model.AuthInfo {
	return &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "admin@test.com",
		GlobalRole: model.RoleAdmin,
	}
}

func userInfo() *model.AuthInfo {
	return &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "user@test.com",
		GlobalRole: model.RoleUser,
	}
}

// --- Tests ---

func TestSystemSettingSet(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	ctx := context.Background()

	setting, err := svc.Set(ctx, adminInfo(), "brand_name", json.RawMessage(`"MyBrand"`))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if setting.Key != "brand_name" {
		t.Fatalf("expected key brand_name, got %s", setting.Key)
	}
	if string(setting.Value) != `"MyBrand"` {
		t.Fatalf("expected value \"MyBrand\", got %s", string(setting.Value))
	}
}

func TestSystemSettingSet_NonAdmin(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	ctx := context.Background()

	_, err := svc.Set(ctx, userInfo(), "brand_name", json.RawMessage(`"MyBrand"`))
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestSystemSettingSet_NilAuth(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	ctx := context.Background()

	_, err := svc.Set(ctx, nil, "brand_name", json.RawMessage(`"MyBrand"`))
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestSystemSettingGet(t *testing.T) {
	svc, repo := newTestSystemSettingService()
	ctx := context.Background()

	repo.settings["brand_name"] = &model.SystemSetting{
		Key:       "brand_name",
		Value:     json.RawMessage(`"MyBrand"`),
		UpdatedAt: time.Now(),
	}

	setting, err := svc.Get(ctx, adminInfo(), "brand_name")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if string(setting.Value) != `"MyBrand"` {
		t.Fatalf("expected value \"MyBrand\", got %s", string(setting.Value))
	}
}

func TestSystemSettingGet_NotFound(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	ctx := context.Background()

	_, err := svc.Get(ctx, adminInfo(), "nonexistent")
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestSystemSettingGet_NonAdmin(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	ctx := context.Background()

	_, err := svc.Get(ctx, userInfo(), "brand_name")
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestSystemSettingList(t *testing.T) {
	svc, repo := newTestSystemSettingService()
	ctx := context.Background()

	repo.settings["brand_name"] = &model.SystemSetting{Key: "brand_name", Value: json.RawMessage(`"MyBrand"`), UpdatedAt: time.Now()}
	repo.settings["other"] = &model.SystemSetting{Key: "other", Value: json.RawMessage(`"val"`), UpdatedAt: time.Now()}

	settings, err := svc.List(ctx, adminInfo())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(settings) != 2 {
		t.Fatalf("expected 2 settings, got %d", len(settings))
	}
}

func TestSystemSettingList_NonAdmin(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	ctx := context.Background()

	_, err := svc.List(ctx, userInfo())
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestSystemSettingDelete(t *testing.T) {
	svc, repo := newTestSystemSettingService()
	ctx := context.Background()

	repo.settings["brand_name"] = &model.SystemSetting{Key: "brand_name", Value: json.RawMessage(`"MyBrand"`), UpdatedAt: time.Now()}

	err := svc.Delete(ctx, adminInfo(), "brand_name")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(repo.settings) != 0 {
		t.Fatal("expected settings to be empty")
	}
}

func TestSystemSettingDelete_NotFound(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	ctx := context.Background()

	err := svc.Delete(ctx, adminInfo(), "nonexistent")
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestSystemSettingDelete_NonAdmin(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	ctx := context.Background()

	err := svc.Delete(ctx, userInfo(), "brand_name")
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestSystemSettingGetPublic(t *testing.T) {
	svc, repo := newTestSystemSettingService()
	ctx := context.Background()

	repo.settings["brand_name"] = &model.SystemSetting{Key: "brand_name", Value: json.RawMessage(`"MyBrand"`), UpdatedAt: time.Now()}
	repo.settings["secret"] = &model.SystemSetting{Key: "secret", Value: json.RawMessage(`"hidden"`), UpdatedAt: time.Now()}

	result, err := svc.GetPublic(ctx)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(result) != 1 {
		t.Fatalf("expected 1 public setting, got %d", len(result))
	}

	if string(result["brand_name"]) != `"MyBrand"` {
		t.Fatalf("expected brand_name to be \"MyBrand\", got %s", string(result["brand_name"]))
	}

	if _, ok := result["secret"]; ok {
		t.Fatal("secret should not be in public settings")
	}
}

func TestSystemSettingGetPublic_Empty(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	ctx := context.Background()

	result, err := svc.GetPublic(ctx)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(result) != 0 {
		t.Fatalf("expected 0 public settings, got %d", len(result))
	}
}

func TestSystemSettingUpsert(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	ctx := context.Background()
	info := adminInfo()

	// Set initial value
	_, err := svc.Set(ctx, info, "brand_name", json.RawMessage(`"Brand1"`))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	// Update value
	setting, err := svc.Set(ctx, info, "brand_name", json.RawMessage(`"Brand2"`))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if string(setting.Value) != `"Brand2"` {
		t.Fatalf("expected value \"Brand2\", got %s", string(setting.Value))
	}
}

func TestSystemSettingService_OnChange(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	var gotKey string
	var gotValue json.RawMessage
	svc.SetOnChange(func(_ context.Context, key string, value json.RawMessage) {
		gotKey, gotValue = key, value
	})
	if _, err := svc.Set(context.Background(), adminInfo(), model.SettingAssistantEnabled, json.RawMessage(`false`)); err != nil {
		t.Fatal(err)
	}
	if gotKey != model.SettingAssistantEnabled || string(gotValue) != "false" {
		t.Fatalf("hook got %q %s", gotKey, gotValue)
	}
	// A rejected Set does not call the hook.
	gotKey = ""
	if _, err := svc.Set(context.Background(), &model.AuthInfo{GlobalRole: model.RoleUser}, model.SettingAssistantEnabled, json.RawMessage(`true`)); err == nil {
		t.Fatal("non-admin Set should fail")
	}
	if gotKey != "" {
		t.Fatal("hook called for a rejected Set")
	}
}

// --- CI sync setting ---

func newCISyncSettingService() (*SystemSettingService, *mockSystemSettingRepo) {
	svc, repo := newTestSystemSettingService()
	svc.SetCISyncReader(NewCISyncSettingsReader(repo, ciSyncDefaults, zerolog.Nop()))
	return svc, repo
}

func TestSystemSettingCISync_NonAdminForbiddenAndWritesNothing(t *testing.T) {
	svc, repo := newCISyncSettingService()
	ctx := context.Background()
	saveCISyncSetting(repo, ciSyncSavedJSON)

	for name, info := range map[string]*model.AuthInfo{"user": userInfo(), "nil": nil} {
		if _, err := svc.GetCISync(ctx, info); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: GetCISync error = %v, want ErrForbidden", name, err)
		}
		if _, err := svc.SetCISync(ctx, info, ciSyncDefaults); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: SetCISync error = %v, want ErrForbidden", name, err)
		}
		if err := svc.ResetCISync(ctx, info); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: ResetCISync error = %v, want ErrForbidden", name, err)
		}
	}
	if got := string(repo.settings[model.SettingGitHubCISync].Value); got != ciSyncSavedJSON {
		t.Errorf("the saved setting is now %s, want it untouched", got)
	}
}

func TestSystemSettingCISync_SetGetReset(t *testing.T) {
	svc, repo := newCISyncSettingService()
	ctx := context.Background()

	got, err := svc.GetCISync(ctx, adminInfo())
	if err != nil || got != ciSyncDefaults {
		t.Fatalf("GetCISync before saving = %+v, %v; want the defaults", got, err)
	}
	if saved, err := svc.SetCISync(ctx, adminInfo(), ciSyncSaved); err != nil || saved != ciSyncSaved {
		t.Fatalf("SetCISync = %+v, %v; want %+v", saved, err, ciSyncSaved)
	}
	if raw := string(repo.settings[model.SettingGitHubCISync].Value); raw != ciSyncSavedJSON {
		t.Errorf("stored %s", raw)
	}
	if got, err := svc.GetCISync(ctx, adminInfo()); err != nil || got != ciSyncSaved {
		t.Fatalf("GetCISync after saving = %+v, %v; want %+v", got, err, ciSyncSaved)
	}
	for i := 0; i < 2; i++ { // the second time nothing is saved
		if err := svc.ResetCISync(ctx, adminInfo()); err != nil {
			t.Fatalf("ResetCISync #%d: %v", i+1, err)
		}
		if _, ok := repo.settings[model.SettingGitHubCISync]; ok {
			t.Error("ResetCISync left the setting saved")
		}
		if got, err := svc.GetCISync(ctx, adminInfo()); err != nil || got != ciSyncDefaults {
			t.Fatalf("GetCISync after reset = %+v, %v; want the defaults", got, err)
		}
	}
}

func TestSystemSettingCISync_GetWithoutReaderIsAnError(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	if _, err := svc.GetCISync(context.Background(), adminInfo()); err == nil {
		t.Fatal("GetCISync without a reader returned no error")
	}
}

// SetCISync's json.Marshal error branch has no test: CISyncSettings.MarshalJSON
// encodes a struct of one bool and three int64s, which json.Marshal cannot fail
// on for any value, so no input reaches the branch.
func TestSystemSettingCISync_SetRejectsInvalid(t *testing.T) {
	svc, repo := newCISyncSettingService()
	ctx := context.Background()
	bad := model.CISyncSettings{Enabled: true, Interval: time.Minute, ActiveInterval: 2 * time.Minute, AnonInterval: 30 * time.Minute}
	if _, err := svc.SetCISync(ctx, adminInfo(), bad); !errors.Is(err, model.ErrValidation) {
		t.Errorf("SetCISync error = %v, want ErrValidation", err)
	}
	// The generic setter must hold the same line.
	for name, raw := range map[string]string{
		"interval 14":           `{"enabled":true,"interval_seconds":14,"active_interval_seconds":5,"anon_interval_seconds":1800}`,
		"active above interval": `{"enabled":true,"interval_seconds":60,"active_interval_seconds":61,"anon_interval_seconds":1800}`,
		"missing field":         `{"enabled":true,"interval_seconds":60,"anon_interval_seconds":1800}`,
		"not an object":         `true`,
	} {
		if _, err := svc.Set(ctx, adminInfo(), model.SettingGitHubCISync, json.RawMessage(raw)); !errors.Is(err, model.ErrValidation) {
			t.Errorf("Set(%s) error = %v, want ErrValidation", name, err)
		}
	}
	if len(repo.settings) != 0 {
		t.Errorf("a rejected value was saved: %v", repo.settings)
	}
}

// --- Issue sync setting ---

func newIssueSyncSettingService() (*SystemSettingService, *mockSystemSettingRepo) {
	svc, repo := newTestSystemSettingService()
	svc.SetIssueSyncReader(NewIssueSyncSettingsReader(repo, issueSyncDefaults, zerolog.Nop()))
	return svc, repo
}

func TestSystemSettingIssueSync_NonAdminForbiddenAndWritesNothing(t *testing.T) {
	svc, repo := newIssueSyncSettingService()
	ctx := context.Background()
	saved := `{"enabled":false,"interval_seconds":600,"anon_interval_seconds":3600}`
	saveIssueSyncSetting(repo, saved)

	for name, info := range map[string]*model.AuthInfo{"user": userInfo(), "nil": nil} {
		if _, err := svc.GetIssueSync(ctx, info); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: GetIssueSync error = %v, want ErrForbidden", name, err)
		}
		if _, err := svc.SetIssueSync(ctx, info, issueSyncDefaults); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: SetIssueSync error = %v, want ErrForbidden", name, err)
		}
		if err := svc.ResetIssueSync(ctx, info); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: ResetIssueSync error = %v, want ErrForbidden", name, err)
		}
	}
	if got := string(repo.settings[model.SettingGitHubIssueSync].Value); got != saved {
		t.Errorf("the saved setting is now %s, want it untouched", got)
	}
}

func TestSystemSettingIssueSync_SetGetReset(t *testing.T) {
	svc, repo := newIssueSyncSettingService()
	ctx := context.Background()

	got, err := svc.GetIssueSync(ctx, adminInfo())
	if err != nil || got != issueSyncDefaults {
		t.Fatalf("GetIssueSync before saving = %+v, %v; want the defaults", got, err)
	}

	want := model.IssueSyncSettings{Enabled: false, Interval: 10 * time.Minute, AnonInterval: time.Hour}
	if saved, err := svc.SetIssueSync(ctx, adminInfo(), want); err != nil || saved != want {
		t.Fatalf("SetIssueSync = %+v, %v; want %+v", saved, err, want)
	}
	if raw := string(repo.settings[model.SettingGitHubIssueSync].Value); raw != `{"enabled":false,"interval_seconds":600,"anon_interval_seconds":3600}` {
		t.Errorf("stored %s", raw)
	}
	if got, err := svc.GetIssueSync(ctx, adminInfo()); err != nil || got != want {
		t.Fatalf("GetIssueSync after saving = %+v, %v; want %+v", got, err, want)
	}

	if err := svc.ResetIssueSync(ctx, adminInfo()); err != nil {
		t.Fatalf("ResetIssueSync: %v", err)
	}
	if _, ok := repo.settings[model.SettingGitHubIssueSync]; ok {
		t.Error("ResetIssueSync left the setting saved")
	}
	if got, err := svc.GetIssueSync(ctx, adminInfo()); err != nil || got != issueSyncDefaults {
		t.Fatalf("GetIssueSync after reset = %+v, %v; want the defaults", got, err)
	}
}

func TestSystemSettingIssueSync_ResetWithNothingSavedIsNotAnError(t *testing.T) {
	svc, _ := newIssueSyncSettingService()
	if err := svc.ResetIssueSync(context.Background(), adminInfo()); err != nil {
		t.Fatalf("ResetIssueSync = %v, want nil", err)
	}
}

func TestSystemSettingIssueSync_GetWithoutReaderIsAnError(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	if _, err := svc.GetIssueSync(context.Background(), adminInfo()); err == nil {
		t.Fatal("GetIssueSync without a reader returned no error")
	}
}

func TestSystemSettingIssueSync_SetRejectsInvalid(t *testing.T) {
	svc, repo := newIssueSyncSettingService()
	ctx := context.Background()
	bad := model.IssueSyncSettings{Enabled: true, Interval: 30 * time.Second, AnonInterval: 30 * time.Minute}
	if _, err := svc.SetIssueSync(ctx, adminInfo(), bad); !errors.Is(err, model.ErrValidation) {
		t.Errorf("SetIssueSync error = %v, want ErrValidation", err)
	}
	// The generic setter must hold the same line: it is how a client or a
	// script could otherwise store a value the worker cannot use.
	for name, raw := range map[string]string{
		"interval 30s":  `{"enabled":true,"interval_seconds":30,"anon_interval_seconds":1800}`,
		"missing field": `{"enabled":true,"interval_seconds":300}`,
		"not an object": `true`,
	} {
		if _, err := svc.Set(ctx, adminInfo(), model.SettingGitHubIssueSync, json.RawMessage(raw)); !errors.Is(err, model.ErrValidation) {
			t.Errorf("Set(%s) error = %v, want ErrValidation", name, err)
		}
	}
	if len(repo.settings) != 0 {
		t.Errorf("a rejected value was saved: %v", repo.settings)
	}
	ok := json.RawMessage(`{"enabled":true,"interval_seconds":60,"anon_interval_seconds":86400}`)
	if _, err := svc.Set(ctx, adminInfo(), model.SettingGitHubIssueSync, ok); err != nil {
		t.Errorf("Set of a valid value: %v", err)
	}
}

// --- Model provider ---

func TestSetModelProvider_RequiresAdmin(t *testing.T) {
	svc, repo := newTestSystemSettingService()
	ctx := context.Background()

	if _, err := svc.SetModelProvider(ctx, userInfo(), model.ModelProviderConfig{APIKey: "ciphertext"}); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("SetModelProvider: got %v, want ErrForbidden", err)
	}
	if _, _, err := svc.GetModelProvider(ctx, userInfo()); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("GetModelProvider: got %v, want ErrForbidden", err)
	}
	if err := svc.DeleteModelProvider(ctx, userInfo()); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("DeleteModelProvider: got %v, want ErrForbidden", err)
	}
	if _, ok := repo.settings[model.SettingModelProvider]; ok {
		t.Fatal("a refused call stored the setting")
	}
}

func TestSetModelProvider_EmptyKeyRefused(t *testing.T) {
	svc, repo := newTestSystemSettingService()

	_, err := svc.SetModelProvider(context.Background(), adminInfo(), model.ModelProviderConfig{APIKey: ""})
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("got %v, want ErrValidation", err)
	}
	if k, _ := model.ErrorKey(err); k != "model_provider_key_required" {
		t.Fatalf("error key = %q, want model_provider_key_required", k)
	}
	if _, ok := repo.settings[model.SettingModelProvider]; ok {
		t.Fatal("a refused call stored the setting")
	}
}

func TestModelProvider_GenericSetAndDeleteRefused(t *testing.T) {
	svc, repo := newTestSystemSettingService()
	ctx := context.Background()
	if _, err := svc.SetModelProvider(ctx, adminInfo(), model.ModelProviderConfig{APIKey: "ciphertext"}); err != nil {
		t.Fatal(err)
	}
	before := string(repo.settings[model.SettingModelProvider].Value)

	_, err := svc.Set(ctx, adminInfo(), model.SettingModelProvider, json.RawMessage(`{"api_key":"x"}`))
	if k, _ := model.ErrorKey(err); k != "model_provider_generic_write" {
		t.Fatalf("Set: error key = %q (%v)", k, err)
	}
	err = svc.Delete(ctx, adminInfo(), model.SettingModelProvider)
	if k, _ := model.ErrorKey(err); k != "model_provider_generic_write" {
		t.Fatalf("Delete: error key = %q (%v)", k, err)
	}
	if got := string(repo.settings[model.SettingModelProvider].Value); got != before {
		t.Fatalf("stored value changed: %s", got)
	}
}

func TestGetModelProvider_DefaultsAndCorruptRow(t *testing.T) {
	svc, repo := newTestSystemSettingService()
	ctx := context.Background()

	cfg, stored, err := svc.GetModelProvider(ctx, adminInfo())
	if err != nil || stored || cfg.Provider != model.ModelProviderAnthropic || cfg.Model != model.DefaultModelProviderModel {
		t.Fatalf("nothing stored: cfg=%+v stored=%v err=%v", cfg, stored, err)
	}

	repo.settings[model.SettingModelProvider] = &model.SystemSetting{Key: model.SettingModelProvider, Value: json.RawMessage(`"junk"`)}
	cfg, stored, err = svc.GetModelProvider(ctx, adminInfo())
	if err != nil || !stored || cfg.APIKey != "" || cfg.Model != model.DefaultModelProviderModel {
		t.Fatalf("corrupt row: cfg=%+v stored=%v err=%v", cfg, stored, err)
	}
}

// --- Server log retention setting ---

func newServerLogRetentionSettingService() (*SystemSettingService, *mockSystemSettingRepo) {
	svc, repo := newTestSystemSettingService()
	svc.SetServerLogRetentionReader(NewServerLogRetentionReader(repo, serverLogRetentionDefaults, zerolog.Nop()))
	return svc, repo
}

func TestSystemSettingServerLogRetention_NonAdminForbiddenAndWritesNothing(t *testing.T) {
	svc, repo := newServerLogRetentionSettingService()
	ctx := context.Background()
	saved := `{"max_age_days":7,"max_size_mb":64}`
	saveServerLogRetention(repo, saved)

	for name, info := range map[string]*model.AuthInfo{"user": userInfo(), "nil": nil} {
		if _, err := svc.GetServerLogRetention(ctx, info); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: GetServerLogRetention error = %v, want ErrForbidden", name, err)
		}
		if _, err := svc.SetServerLogRetention(ctx, info, serverLogRetentionDefaults); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: SetServerLogRetention error = %v, want ErrForbidden", name, err)
		}
		if err := svc.ResetServerLogRetention(ctx, info); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: ResetServerLogRetention error = %v, want ErrForbidden", name, err)
		}
	}
	if got := string(repo.settings[model.SettingServerLogRetention].Value); got != saved {
		t.Errorf("stored setting = %s, want %s untouched", got, saved)
	}
}

func TestSystemSettingServerLogRetention_SetGetReset(t *testing.T) {
	svc, repo := newServerLogRetentionSettingService()
	ctx := context.Background()

	got, err := svc.GetServerLogRetention(ctx, adminInfo())
	if err != nil || got != serverLogRetentionDefaults {
		t.Fatalf("GetServerLogRetention before saving = %+v, %v; want the defaults", got, err)
	}

	want := model.ServerLogRetention{MaxAgeDays: 7, MaxSizeMB: 64}
	if saved, err := svc.SetServerLogRetention(ctx, adminInfo(), want); err != nil || saved != want {
		t.Fatalf("SetServerLogRetention = %+v, %v; want %+v", saved, err, want)
	}
	if raw := string(repo.settings[model.SettingServerLogRetention].Value); raw != `{"max_age_days":7,"max_size_mb":64}` {
		t.Errorf("stored value = %s", raw)
	}
	if got, err := svc.GetServerLogRetention(ctx, adminInfo()); err != nil || got != want {
		t.Fatalf("GetServerLogRetention after saving = %+v, %v; want %+v", got, err, want)
	}

	if err := svc.ResetServerLogRetention(ctx, adminInfo()); err != nil {
		t.Fatalf("ResetServerLogRetention: %v", err)
	}
	if _, ok := repo.settings[model.SettingServerLogRetention]; ok {
		t.Error("ResetServerLogRetention left the setting saved")
	}
	if err := svc.ResetServerLogRetention(ctx, adminInfo()); err != nil {
		t.Fatalf("ResetServerLogRetention with nothing saved: %v", err)
	}
	if got, err := svc.GetServerLogRetention(ctx, adminInfo()); err != nil || got != serverLogRetentionDefaults {
		t.Fatalf("GetServerLogRetention after reset = %+v, %v; want the defaults", got, err)
	}
}

func TestSystemSettingServerLogRetention_SetRejectsInvalid(t *testing.T) {
	for name, v := range map[string]model.ServerLogRetention{
		"age 0":   {MaxAgeDays: 0, MaxSizeMB: 1024},
		"size 8":  {MaxAgeDays: 30, MaxSizeMB: 8},
		"age big": {MaxAgeDays: 3651, MaxSizeMB: 1024},
	} {
		t.Run(name, func(t *testing.T) {
			svc, repo := newServerLogRetentionSettingService()
			if _, err := svc.SetServerLogRetention(context.Background(), adminInfo(), v); !errors.Is(err, model.ErrValidation) {
				t.Fatalf("SetServerLogRetention(%+v) error = %v, want ErrValidation", v, err)
			}
			if len(repo.settings) != 0 {
				t.Errorf("a rejected value was saved: %v", repo.settings)
			}
		})
	}
}

func TestSystemSettingSet_GenericKeyValidatesServerLogRetention(t *testing.T) {
	svc, repo := newServerLogRetentionSettingService()
	for _, raw := range []string{`{"max_age_days":0,"max_size_mb":1024}`, `{"max_age_days":30}`, `"x"`} {
		_, err := svc.Set(context.Background(), adminInfo(), "server_log_retention", json.RawMessage(raw))
		if !errors.Is(err, model.ErrValidation) {
			t.Errorf("Set(%s) error = %v, want ErrValidation", raw, err)
		}
	}
	if len(repo.settings) != 0 {
		t.Errorf("a rejected value was saved: %v", repo.settings)
	}
	if _, err := svc.Set(context.Background(), adminInfo(), "server_log_retention", json.RawMessage(`{"max_age_days":30,"max_size_mb":1024}`)); err != nil {
		t.Fatalf("Set with a valid value: %v", err)
	}
}

// A service built without the retention reader (a test or tool wiring) says so
// rather than panicking on a nil reader.
func TestSystemSettingGetServerLogRetention_NoReaderIsAnError(t *testing.T) {
	svc, _ := newTestSystemSettingService()
	if _, err := svc.GetServerLogRetention(context.Background(), adminInfo()); err == nil ||
		errors.Is(err, model.ErrForbidden) || errors.Is(err, model.ErrValidation) {
		t.Fatalf("GetServerLogRetention without a reader error = %v, want a plain configuration error", err)
	}
}

// failingUpsertSettingRepo refuses every write, as a database that is down does.
type failingUpsertSettingRepo struct{ *mockSystemSettingRepo }

func (failingUpsertSettingRepo) Upsert(context.Context, *model.SystemSetting) error {
	return errors.New("database is down")
}

func TestSystemSettingSetServerLogRetention_StoreFailureIsReturned(t *testing.T) {
	repo := failingUpsertSettingRepo{newMockSystemSettingRepo()}
	svc := NewSystemSettingService(repo)
	svc.SetServerLogRetentionReader(NewServerLogRetentionReader(repo, serverLogRetentionDefaults, zerolog.Nop()))

	got, err := svc.SetServerLogRetention(context.Background(), adminInfo(), model.ServerLogRetention{MaxAgeDays: 7, MaxSizeMB: 64})
	if err == nil || errors.Is(err, model.ErrValidation) {
		t.Fatalf("SetServerLogRetention error = %v, want the store's failure", err)
	}
	if got != (model.ServerLogRetention{}) {
		t.Errorf("SetServerLogRetention returned %+v with its error, want the zero value", got)
	}
}

// feature_assistant_waiting sends chat text to the model provider, so it
// cannot be switched on before a provider key is saved.
func TestSystemSettingService_Set_AssistantWaitingNeedsProvider(t *testing.T) {
	ctx := context.Background()
	refused := func(t *testing.T, svc *SystemSettingService, repo *mockSystemSettingRepo) {
		t.Helper()
		_, err := svc.Set(ctx, adminInfo(), model.SettingFeatureAssistantWaiting, json.RawMessage(`true`))
		var keyed *model.KeyedError
		if !errors.Is(err, model.ErrValidation) || !errors.As(err, &keyed) || keyed.Key != "feature_assistant_waiting_needs_provider" {
			t.Fatalf("err = %v, want keyed feature_assistant_waiting_needs_provider", err)
		}
		if _, ok := repo.settings[model.SettingFeatureAssistantWaiting]; ok {
			t.Fatal("a refused value was stored")
		}
	}

	t.Run("no check set", func(t *testing.T) {
		svc, repo := newTestSystemSettingService()
		refused(t, svc, repo)
	})
	t.Run("provider not configured", func(t *testing.T) {
		svc, repo := newTestSystemSettingService()
		svc.SetModelProviderCheck(func(context.Context) error { return modelprovider.ErrNotConfigured })
		refused(t, svc, repo)
	})
	t.Run("provider configured", func(t *testing.T) {
		svc, repo := newTestSystemSettingService()
		svc.SetModelProviderCheck(func(context.Context) error { return nil })
		if _, err := svc.Set(ctx, adminInfo(), model.SettingFeatureAssistantWaiting, json.RawMessage(`true`)); err != nil {
			t.Fatalf("Set: %v", err)
		}
		if got := string(repo.settings[model.SettingFeatureAssistantWaiting].Value); got != "true" {
			t.Fatalf("stored %s, want true", got)
		}
	})
	t.Run("off is stored whatever the check says", func(t *testing.T) {
		svc, repo := newTestSystemSettingService()
		svc.SetModelProviderCheck(func(context.Context) error { return modelprovider.ErrNotConfigured })
		if _, err := svc.Set(ctx, adminInfo(), model.SettingFeatureAssistantWaiting, json.RawMessage(`false`)); err != nil {
			t.Fatalf("Set: %v", err)
		}
		if got := string(repo.settings[model.SettingFeatureAssistantWaiting].Value); got != "false" {
			t.Fatalf("stored %s, want false", got)
		}
	})
}

func TestSystemSettingService_GetPublic_IncludesAssistantWaiting(t *testing.T) {
	svc, repo := newTestSystemSettingService()
	repo.settings[model.SettingFeatureAssistantWaiting] = &model.SystemSetting{
		Key: model.SettingFeatureAssistantWaiting, Value: json.RawMessage(`true`),
	}
	got, err := svc.GetPublic(context.Background())
	if err != nil {
		t.Fatalf("GetPublic: %v", err)
	}
	if string(got[model.SettingFeatureAssistantWaiting]) != "true" {
		t.Fatalf("public settings = %v, want feature_assistant_waiting true", got)
	}
}
