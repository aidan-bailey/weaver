package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

const validCISyncJSON = `{"enabled":true,"interval_seconds":60,"active_interval_seconds":15,"anon_interval_seconds":1800}`

func TestCISyncSettings_JSONRoundTrip(t *testing.T) {
	want := CISyncSettings{Enabled: true, Interval: time.Minute, ActiveInterval: 15 * time.Second, AnonInterval: 30 * time.Minute}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != validCISyncJSON {
		t.Fatalf("marshalled %s", raw)
	}
	got, err := ParseCISyncSettings(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
}

func TestParseCISyncSettings(t *testing.T) {
	got, err := ParseCISyncSettings(json.RawMessage(validCISyncJSON))
	if err != nil {
		t.Fatalf("a valid object: %v", err)
	}
	want := CISyncSettings{Enabled: true, Interval: 60 * time.Second, ActiveInterval: 15 * time.Second, AnonInterval: 1800 * time.Second}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	missing := map[string]string{
		"enabled":                 `{"interval_seconds":60,"active_interval_seconds":15,"anon_interval_seconds":1800}`,
		"interval_seconds":        `{"enabled":true,"active_interval_seconds":15,"anon_interval_seconds":1800}`,
		"active_interval_seconds": `{"enabled":true,"interval_seconds":60,"anon_interval_seconds":1800}`,
		"anon_interval_seconds":   `{"enabled":true,"interval_seconds":60,"active_interval_seconds":15}`,
	}
	for field, raw := range missing {
		t.Run("missing "+field, func(t *testing.T) {
			_, err := ParseCISyncSettings(json.RawMessage(raw))
			if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), field) {
				t.Fatalf("error = %v, want ErrValidation naming %s", err, field)
			}
		})
	}

	rejects := map[string]string{
		"empty object":        `{}`,
		"fractional second":   `{"enabled":true,"interval_seconds":60.5,"active_interval_seconds":15,"anon_interval_seconds":1800}`,
		"fractional active":   `{"enabled":true,"interval_seconds":60,"active_interval_seconds":15.5,"anon_interval_seconds":1800}`,
		"string interval":     `{"enabled":true,"interval_seconds":"60","active_interval_seconds":15,"anon_interval_seconds":1800}`,
		"null active":         `{"enabled":true,"interval_seconds":60,"active_interval_seconds":null,"anon_interval_seconds":1800}`,
		"string enabled":      `{"enabled":"yes","interval_seconds":60,"active_interval_seconds":15,"anon_interval_seconds":1800}`,
		"null":                `null`,
		"array":               `[]`,
		"trailing garbage":    validCISyncJSON + ` x`,
		"second value":        validCISyncJSON + `{}`,
		"overflowing seconds": `{"enabled":true,"interval_seconds":9223372037,"active_interval_seconds":15,"anon_interval_seconds":1800}`,
		"overflowing active":  `{"enabled":true,"interval_seconds":60,"active_interval_seconds":-9223372037,"anon_interval_seconds":1800}`,
		"overflowing anon":    `{"enabled":true,"interval_seconds":60,"active_interval_seconds":15,"anon_interval_seconds":9223372336}`,
		"not json":            `nope`,
		"empty":               ``,
	}
	for name, raw := range rejects {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseCISyncSettings(json.RawMessage(raw)); !errors.Is(err, ErrValidation) {
				t.Fatalf("ParseCISyncSettings(%s) error = %v, want ErrValidation", raw, err)
			}
		})
	}
}

func TestParseCISyncSettings_DoesNotValidateRange(t *testing.T) {
	got, err := ParseCISyncSettings(json.RawMessage(`{"enabled":false,"interval_seconds":0,"active_interval_seconds":1,"anon_interval_seconds":2}`))
	if err != nil {
		t.Fatalf("a well-formed value outside the range is Validate's to reject: %v", err)
	}
	if got.Enabled || got.Interval != 0 || got.ActiveInterval != time.Second || got.AnonInterval != 2*time.Second {
		t.Fatalf("got %+v", got)
	}
}

func TestCISyncSettings_Validate(t *testing.T) {
	s := func(interval, active, anon time.Duration) CISyncSettings {
		return CISyncSettings{Enabled: true, Interval: interval, ActiveInterval: active, AnonInterval: anon}
	}
	sec := time.Second
	cases := []struct {
		name string
		s    CISyncSettings
		ok   bool
	}{
		{"defaults", s(60*sec, 15*sec, 1800*sec), true},
		{"interval 14", s(14*sec, 5*sec, 1800*sec), false},
		{"interval 15", s(15*sec, 5*sec, 1800*sec), true},
		{"interval 86400", s(86400*sec, 15*sec, 1800*sec), true},
		{"interval 86401", s(86401*sec, 15*sec, 1800*sec), false},
		{"active 4", s(60*sec, 4*sec, 1800*sec), false},
		{"active 5", s(60*sec, 5*sec, 1800*sec), true},
		{"active 3600", s(86400*sec, 3600*sec, 1800*sec), true},
		{"active 3601", s(86400*sec, 3601*sec, 1800*sec), false},
		{"active 61 with interval 60", s(60*sec, 61*sec, 1800*sec), false},
		{"active 60 with interval 60", s(60*sec, 60*sec, 1800*sec), true},
		{"anon 59", s(60*sec, 15*sec, 59*sec), false},
		{"anon 60", s(60*sec, 15*sec, 60*sec), true},
		{"anon 86400", s(60*sec, 15*sec, 86400*sec), true},
		{"anon 86401", s(60*sec, 15*sec, 86401*sec), false},
		{"interval not whole seconds", s(60500*time.Millisecond, 15*sec, 1800*sec), false},
		{"active not whole seconds", s(60*sec, 15500*time.Millisecond, 1800*sec), false},
		{"anon not whole seconds", s(60*sec, 15*sec, 1800500*time.Millisecond), false},
		{"zero", s(0, 0, 0), false},
		{"negative", s(-time.Minute, 15*sec, 1800*sec), false},
		{"off still checks the intervals", CISyncSettings{Enabled: false, Interval: 10 * sec, ActiveInterval: 5 * sec, AnonInterval: 1800 * sec}, false},
		{"off with valid intervals", CISyncSettings{Enabled: false, Interval: 60 * sec, ActiveInterval: 15 * sec, AnonInterval: 1800 * sec}, true},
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

func TestParseCISyncSettings_NamesTheFirstFieldOutOfRange(t *testing.T) {
	huge := int64(math.MaxInt64/int64(time.Second)) + 1
	cases := []struct {
		name  string
		raw   string
		field string
	}{
		{"all three", fmt.Sprintf(`{"enabled":true,"interval_seconds":%d,"active_interval_seconds":%d,"anon_interval_seconds":%d}`, huge, huge, huge), "interval_seconds"},
		{"the last two", fmt.Sprintf(`{"enabled":true,"interval_seconds":60,"active_interval_seconds":%d,"anon_interval_seconds":%d}`, huge, -huge), "active_interval_seconds"},
		{"the first and last", fmt.Sprintf(`{"enabled":true,"interval_seconds":%d,"active_interval_seconds":15,"anon_interval_seconds":%d}`, -huge, huge), "interval_seconds"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// A map's iteration order is random, so one run could name the
			// first field by chance; many runs cannot.
			for range 200 {
				_, err := ParseCISyncSettings(json.RawMessage(c.raw))
				if !errors.Is(err, ErrValidation) || !strings.HasSuffix(err.Error(), ": "+c.field+" is out of range") {
					t.Fatalf("error = %v, want ErrValidation naming %s", err, c.field)
				}
			}
		})
	}
}
