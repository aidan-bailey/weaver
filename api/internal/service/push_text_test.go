package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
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

func TestSessionWaitNotification(t *testing.T) {
	since := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	wait := model.DueSessionWait{
		SessionID: uuid.New(), UserID: uuid.New(), Namespace: model.DefaultNamespaceSlug, ProjectKey: "ADEVT", ItemNumber: 1568,
		ItemTitle: "PWA for iPhone 15", Group: "needs_you", WaitReason: "Which database should the migration use?", WaitSince: since,
	}
	const base = "https://w.example"

	got := sessionWaitNotification("en", base, wait)
	want := webpush.Notification{
		Title:    "ADEVT-1568 PWA for iPhone 15",
		Body:     "Which database should the migration use?",
		Navigate: "https://w.example/d/projects/ADEVT/items/1568?tab=agent",
		Tag:      fmt.Sprintf("session:%s:%d", wait.SessionID, since.Unix()),
	}
	if got != want {
		t.Errorf("sessionWaitNotification = %+v, want %+v", got, want)
	}

	other := wait
	other.Namespace = "acme"
	if got := sessionWaitNotification("en", base, other).Navigate; got != "https://w.example/acme/projects/ADEVT/items/1568?tab=agent" {
		t.Errorf("a named namespace navigates to %q", got)
	}

	long := wait
	long.ItemTitle = strings.Repeat("T", 150)
	long.WaitReason = strings.Repeat("R", 300)
	got = sessionWaitNotification("en", base, long)
	if n := utf8.RuneCountInString(got.Title); n != 100 || !strings.HasSuffix(got.Title, "…") || !strings.HasPrefix(got.Title, "ADEVT-1568 TTT") {
		t.Errorf("a long title is cut to 100 characters, got %d: %q", n, got.Title)
	}
	if n := utf8.RuneCountInString(got.Body); n != 200 || !strings.HasSuffix(got.Body, "…") {
		t.Errorf("a long reason is cut to 200 characters, got %d", n)
	}

	for _, tt := range []struct{ name, lang, group, wantBody string }{
		{"needs_you without a reason", "en", "needs_you", "An agent is waiting on you."},
		{"your_turn without a reason", "en", "your_turn", "An agent finished and is waiting for your review."},
		{"German", "de", "needs_you", "Ein Agent wartet auf Sie."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := wait
			w.WaitReason, w.Group = "", tt.group
			if got := sessionWaitNotification(tt.lang, base, w).Body; got != tt.wantBody {
				t.Errorf("body = %q, want %q", got, tt.wantBody)
			}
		})
	}
}

func TestChatWaitNotification(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	wait := model.DueChatWait{
		ConversationID: uuid.New(), UserID: uuid.New(), Namespace: model.DefaultNamespaceSlug, ProjectKey: "ADEVT", ItemNumber: 1568,
		ItemTitle: "PWA for iPhone 15", AgentKey: "assistant", AgentName: "Assistant", Gist: "Which file?", AttentionAt: at,
	}
	const base = "https://w.example"

	got := chatWaitNotification("en", base, wait)
	want := webpush.Notification{
		Title:    "ADEVT-1568 PWA for iPhone 15",
		Body:     "Assistant: Which file?",
		Navigate: "https://w.example/d/projects/ADEVT/items/1568?tab=assistant&agent=assistant",
		Tag:      fmt.Sprintf("chat:%s:%d", wait.ConversationID, at.Unix()),
	}
	if got != want {
		t.Errorf("chatWaitNotification = %+v, want %+v", got, want)
	}

	none := wait
	none.Gist = ""
	if got := chatWaitNotification("en", base, none).Body; got != "Assistant is waiting on your reply." {
		t.Errorf("without a gist the body is %q", got)
	}
	if got := chatWaitNotification("de", base, none).Body; got != "Assistant wartet auf Ihre Antwort." {
		t.Errorf("without a gist, in German, the body is %q", got)
	}

	long := wait
	long.ItemTitle = strings.Repeat("T", 150)
	long.Gist = strings.Repeat("G", 300)
	got = chatWaitNotification("en", base, long)
	if n := utf8.RuneCountInString(got.Title); n != 100 || !strings.HasSuffix(got.Title, "…") {
		t.Errorf("a long title is cut to 100 characters, got %d", n)
	}
	if n := utf8.RuneCountInString(got.Body); n != 200 || !strings.HasSuffix(got.Body, "…") || !strings.HasPrefix(got.Body, "Assistant: GGG") {
		t.Errorf("a long gist cuts the whole body to 200 characters, got %d: %q", n, got.Body)
	}

	other := wait
	other.Namespace, other.AgentKey = "acme", "planner"
	if got := chatWaitNotification("en", base, other).Navigate; got != "https://w.example/acme/projects/ADEVT/items/1568?tab=assistant&agent=planner" {
		t.Errorf("a named namespace and agent navigate to %q", got)
	}
}

func TestApprovalNotification(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 1, 0, 0, time.UTC)
	conv := uuid.New()
	target := model.PushChatTarget{
		UserID: uuid.New(), Namespace: model.DefaultNamespaceSlug, ProjectKey: "ADEVT", ItemNumber: 1568,
		ItemTitle: "PWA for iPhone 15", AgentKey: "assistant", AgentName: "Assistant",
	}
	const base = "https://w.example"

	got := approvalNotification("en", base, target, conv, at)
	want := webpush.Notification{
		Title:    "ADEVT-1568 PWA for iPhone 15",
		Body:     "Assistant is waiting for your approval.",
		Navigate: "https://w.example/d/projects/ADEVT/items/1568?tab=assistant&agent=assistant",
		Tag:      fmt.Sprintf("chat:%s:approval:%d", conv, at.Unix()),
	}
	if got != want {
		t.Errorf("approvalNotification = %+v, want %+v", got, want)
	}
	if got := approvalNotification("de", base, target, conv, at).Body; got != "Assistant wartet auf Ihre Freigabe." {
		t.Errorf("in German the body is %q", got)
	}

	// A verdict's tag and an approval's differ, so a device shows each.
	if verdict := chatWaitNotification("en", base, model.DueChatWait{ConversationID: conv, AttentionAt: at}).Tag; verdict == got.Tag {
		t.Errorf("an approval and a verdict share the tag %q", got.Tag)
	}

	long := target
	long.ItemTitle = strings.Repeat("T", 150)
	long.AgentName = strings.Repeat("A", 300)
	got = approvalNotification("en", base, long, conv, at)
	if n := utf8.RuneCountInString(got.Title); n != 100 || !strings.HasSuffix(got.Title, "…") {
		t.Errorf("a long title is cut to 100 characters, got %d", n)
	}
	if n := utf8.RuneCountInString(got.Body); n != 200 || !strings.HasSuffix(got.Body, "…") {
		t.Errorf("a long agent name cuts the body to 200 characters, got %d", n)
	}

	other := target
	other.Namespace, other.AgentKey = "acme", "planner"
	if got := approvalNotification("en", base, other, conv, at).Navigate; got != "https://w.example/acme/projects/ADEVT/items/1568?tab=assistant&agent=planner" {
		t.Errorf("a named namespace and agent navigate to %q", got)
	}
}
