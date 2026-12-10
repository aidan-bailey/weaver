package model

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestIssueSyncSettings_JSONRoundTrip(t *testing.T) {
	want := IssueSyncSettings{Enabled: true, Interval: 5 * time.Minute, AnonInterval: 30 * time.Minute}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"enabled":true,"interval_seconds":300,"anon_interval_seconds":1800}` {
		t.Fatalf("marshalled %s", raw)
	}
	got, err := ParseIssueSyncSettings(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
}

func TestParseIssueSyncSettings_Rejects(t *testing.T) {
	cases := map[string]string{
		"empty object":        `{}`,
		"no enabled":          `{"interval_seconds":300,"anon_interval_seconds":1800}`,
		"no interval":         `{"enabled":true,"anon_interval_seconds":1800}`,
		"no anon interval":    `{"enabled":true,"interval_seconds":300}`,
		"string interval":     `{"enabled":true,"interval_seconds":"300","anon_interval_seconds":1800}`,
		"fractional interval": `{"enabled":true,"interval_seconds":300.5,"anon_interval_seconds":1800}`,
		"null interval":       `{"enabled":true,"interval_seconds":null,"anon_interval_seconds":1800}`,
		"null enabled":        `{"enabled":null,"interval_seconds":300,"anon_interval_seconds":1800}`,
		"string enabled":      `{"enabled":"yes","interval_seconds":300,"anon_interval_seconds":1800}`,
		"null":                `null`,
		"array":               `[]`,
		"string":              `"on"`,
		"trailing garbage":    `{"enabled":true,"interval_seconds":300,"anon_interval_seconds":1800} x`,
		"second value":        `{"enabled":true,"interval_seconds":300,"anon_interval_seconds":1800}{}`,
		"overflowing seconds": `{"enabled":true,"interval_seconds":9223372037,"anon_interval_seconds":1800}`,
		"overflow wraps":      `{"enabled":true,"interval_seconds":9223372336,"anon_interval_seconds":1800}`,
		"not json":            `nope`,
		"empty":               ``,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseIssueSyncSettings(json.RawMessage(raw)); !errors.Is(err, ErrValidation) {
				t.Fatalf("ParseIssueSyncSettings(%s) error = %v, want ErrValidation", raw, err)
			}
		})
	}
}

func TestParseIssueSyncSettings_DoesNotValidateRange(t *testing.T) {
	got, err := ParseIssueSyncSettings(json.RawMessage(`{"enabled":false,"interval_seconds":0,"anon_interval_seconds":1}`))
	if err != nil {
		t.Fatalf("a well-formed value outside the range is Validate's to reject: %v", err)
	}
	if got.Enabled || got.Interval != 0 || got.AnonInterval != time.Second {
		t.Fatalf("got %+v", got)
	}
}

func TestIssueSyncSettings_Validate(t *testing.T) {
	ok := func(interval, anon time.Duration) IssueSyncSettings {
		return IssueSyncSettings{Enabled: true, Interval: interval, AnonInterval: anon}
	}
	valid := 5 * time.Minute
	cases := []struct {
		name string
		s    IssueSyncSettings
		ok   bool
	}{
		{"both in range", ok(valid, valid), true},
		{"lower bound", ok(time.Minute, time.Minute), true},
		{"upper bound", ok(24*time.Hour, 24*time.Hour), true},
		{"interval 59s", ok(59*time.Second, valid), false},
		{"interval 86401s", ok(86401*time.Second, valid), false},
		{"anon interval 59s", ok(valid, 59*time.Second), false},
		{"anon interval 86401s", ok(valid, 86401*time.Second), false},
		{"interval not whole seconds", ok(90500*time.Millisecond, valid), false},
		{"anon interval not whole seconds", ok(valid, 90500*time.Millisecond), false},
		{"zero", ok(0, 0), false},
		{"negative", ok(-time.Minute, valid), false},
		{"off still checks the intervals", IssueSyncSettings{Enabled: false, Interval: 30 * time.Second, AnonInterval: valid}, false},
		{"off with valid intervals", IssueSyncSettings{Enabled: false, Interval: valid, AnonInterval: valid}, true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.s.Validate()
			if tt.ok && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if !tt.ok && !errors.Is(err, ErrValidation) {
				t.Fatalf("Validate() = %v, want ErrValidation", err)
			}
		})
	}
}
