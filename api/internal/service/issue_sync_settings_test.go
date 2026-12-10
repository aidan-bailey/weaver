package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

var issueSyncDefaults = model.IssueSyncSettings{Enabled: true, Interval: 5 * time.Minute, AnonInterval: 30 * time.Minute}

// settingGetFails is a settings repository whose Get fails with err.
type settingGetFails struct {
	*mockSystemSettingRepo
	err error
}

func (s settingGetFails) Get(context.Context, string) (*model.SystemSetting, error) {
	return nil, s.err
}

func saveIssueSyncSetting(repo *mockSystemSettingRepo, raw string) {
	repo.settings[model.SettingGitHubIssueSync] = &model.SystemSetting{Key: model.SettingGitHubIssueSync, Value: json.RawMessage(raw)}
}

func TestIssueSyncSettingsReader_DefaultsWhenNothingSaved(t *testing.T) {
	r := NewIssueSyncSettingsReader(newMockSystemSettingRepo(), issueSyncDefaults, zerolog.Nop())
	got, err := r.Effective(context.Background())
	if err != nil || got != issueSyncDefaults {
		t.Fatalf("Effective() = %+v, %v; want the defaults", got, err)
	}
}

func TestIssueSyncSettingsReader_SavedWins(t *testing.T) {
	repo := newMockSystemSettingRepo()
	saveIssueSyncSetting(repo, `{"enabled":false,"interval_seconds":600,"anon_interval_seconds":3600}`)
	r := NewIssueSyncSettingsReader(repo, issueSyncDefaults, zerolog.Nop())
	got, err := r.Effective(context.Background())
	want := model.IssueSyncSettings{Enabled: false, Interval: 10 * time.Minute, AnonInterval: time.Hour}
	if err != nil || got != want {
		t.Fatalf("Effective() = %+v, %v; want %+v", got, err, want)
	}
}

func TestIssueSyncSettingsReader_InvalidStoredValueReadsAsDefaults(t *testing.T) {
	for name, raw := range map[string]string{
		"interval below the range": `{"enabled":true,"interval_seconds":0,"anon_interval_seconds":1800}`,
		"a string":                 `"on"`,
		"an empty object":          `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			repo := newMockSystemSettingRepo()
			saveIssueSyncSetting(repo, raw)
			var buf bytes.Buffer
			r := NewIssueSyncSettingsReader(repo, issueSyncDefaults, zerolog.New(&buf))
			got, err := r.Effective(context.Background())
			if err != nil || got != issueSyncDefaults {
				t.Fatalf("Effective() = %+v, %v; want the defaults and no error", got, err)
			}
			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			if len(lines) != 1 || !strings.Contains(lines[0], `"level":"warn"`) || !strings.Contains(lines[0], model.SettingGitHubIssueSync) {
				t.Fatalf("log = %q, want one warn line naming %s", buf.String(), model.SettingGitHubIssueSync)
			}
		})
	}
}

func TestIssueSyncSettingsReader_ReadErrorIsReturned(t *testing.T) {
	boom := errors.New("db down")
	r := NewIssueSyncSettingsReader(settingGetFails{newMockSystemSettingRepo(), boom}, issueSyncDefaults, zerolog.Nop())
	got, err := r.Effective(context.Background())
	if !errors.Is(err, boom) || got != (model.IssueSyncSettings{}) {
		t.Fatalf("Effective() = %+v, %v; want the zero value and an error wrapping the read error", got, err)
	}
}
