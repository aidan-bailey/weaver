package service

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/aidan-bailey/weaver/internal/webpush"
)

func TestEllipsize_NeverSplitsACharacter(t *testing.T) {
	tests := []struct {
		name string
		in   string
		max  int
	}{
		{"emoji, four bytes each", strings.Repeat("🙂", 150), 100},
		{"Arabic, two bytes each", strings.Repeat("قرار", 60), 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ellipsize(tt.in, tt.max)
			if n := utf8.RuneCountInString(got); n != tt.max {
				t.Errorf("cut to %d characters, got %d", tt.max, n)
			}
			if !strings.HasSuffix(got, "…") {
				t.Errorf("a cut text ends in an ellipsis, got %q", got[len(got)-8:])
			}
			if !utf8.ValidString(got) {
				t.Errorf("the cut text is not valid UTF-8")
			}
			payload, err := webpush.Payload(webpush.Notification{Title: got, Body: got, Navigate: "https://w.example", Tag: "t"})
			if err != nil || !json.Valid(payload) {
				t.Errorf("payload is not valid JSON (err %v): %s", err, payload)
			}
		})
	}

	exact := strings.Repeat("é", 100)
	if got := ellipsize(exact, 100); got != exact {
		t.Errorf("exactly 100 characters changed: %q", got)
	}
	over := strings.Repeat("é", 101)
	got := ellipsize(over, 100)
	if utf8.RuneCountInString(got) != 100 || got != strings.Repeat("é", 99)+"…" {
		t.Errorf("101 characters cut to %q", got)
	}
	if got := ellipsize("", 100); got != "" {
		t.Errorf("empty text became %q", got)
	}
}

func TestTestNotification(t *testing.T) {
	n := testNotification("de", "Acme", "https://w.example")
	want := webpush.Notification{
		Title:    "Acme",
		Body:     "Benachrichtigungen sind für dieses Gerät aktiviert.",
		Navigate: "https://w.example/user/feed",
		Tag:      "test",
	}
	if n != want {
		t.Errorf("testNotification = %+v, want %+v", n, want)
	}

	long := testNotification("en", strings.Repeat("B", 150), "https://w.example")
	if utf8.RuneCountInString(long.Title) != 100 || !strings.HasSuffix(long.Title, "…") {
		t.Errorf("a long brand is cut to 100 characters, got %d: %q", utf8.RuneCountInString(long.Title), long.Title)
	}
	if long.Body != "Notifications are on for this device." {
		t.Errorf("body = %q", long.Body)
	}
}
