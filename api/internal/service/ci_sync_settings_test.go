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

var ciSyncDefaults = model.CISyncSettings{Enabled: true, Interval: time.Minute, ActiveInterval: 15 * time.Second, AnonInterval: 30 * time.Minute}

const ciSyncSavedJSON = `{"enabled":false,"interval_seconds":600,"active_interval_seconds":30,"anon_interval_seconds":3600}`

var ciSyncSaved = model.CISyncSettings{Enabled: false, Interval: 10 * time.Minute, ActiveInterval: 30 * time.Second, AnonInterval: time.Hour}

func saveCISyncSetting(repo *mockSystemSettingRepo, raw string) {
	repo.settings[model.SettingGitHubCISync] = &model.SystemSetting{Key: model.SettingGitHubCISync, Value: json.RawMessage(raw)}
}

func TestCISyncSettingsReader_Effective(t *testing.T) {
	t.Run("nothing saved reads as the defaults", func(t *testing.T) {
		r := NewCISyncSettingsReader(newMockSystemSettingRepo(), ciSyncDefaults, zerolog.Nop())
		got, err := r.Effective(context.Background())
		if err != nil || got != ciSyncDefaults {
			t.Fatalf("Effective() = %+v, %v; want the defaults", got, err)
		}
	})

	t.Run("a saved valid value wins", func(t *testing.T) {
		repo := newMockSystemSettingRepo()
		saveCISyncSetting(repo, ciSyncSavedJSON)
		got, err := NewCISyncSettingsReader(repo, ciSyncDefaults, zerolog.Nop()).Effective(context.Background())
		if err != nil || got != ciSyncSaved {
			t.Fatalf("Effective() = %+v, %v; want %+v", got, err, ciSyncSaved)
		}
	})

	t.Run("a saved invalid row reads as the defaults with a warning", func(t *testing.T) {
		for name, raw := range map[string]string{
			"interval below the range": `{"enabled":true,"interval_seconds":1,"active_interval_seconds":5,"anon_interval_seconds":1800}`,
			"active above interval":    `{"enabled":true,"interval_seconds":60,"active_interval_seconds":61,"anon_interval_seconds":1800}`,
			"a field missing":          `{"enabled":true,"interval_seconds":60,"anon_interval_seconds":1800}`,
			"a string":                 `"on"`,
		} {
			t.Run(name, func(t *testing.T) {
				repo := newMockSystemSettingRepo()
				saveCISyncSetting(repo, raw)
				var buf bytes.Buffer
				got, err := NewCISyncSettingsReader(repo, ciSyncDefaults, zerolog.New(&buf)).Effective(context.Background())
				if err != nil || got != ciSyncDefaults {
					t.Fatalf("Effective() = %+v, %v; want the defaults and no error", got, err)
				}
				lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
				if len(lines) != 1 || !strings.Contains(lines[0], `"level":"warn"`) || !strings.Contains(lines[0], model.SettingGitHubCISync) {
					t.Fatalf("log = %q, want one warn line naming %s", buf.String(), model.SettingGitHubCISync)
				}
			})
		}
	})

	t.Run("a read error is returned", func(t *testing.T) {
		boom := errors.New("db down")
		r := NewCISyncSettingsReader(settingGetFails{newMockSystemSettingRepo(), boom}, ciSyncDefaults, zerolog.Nop())
		got, err := r.Effective(context.Background())
		if !errors.Is(err, boom) || got != (model.CISyncSettings{}) {
			t.Fatalf("Effective() = %+v, %v; want the zero value and an error wrapping the read error", got, err)
		}
	})
}
