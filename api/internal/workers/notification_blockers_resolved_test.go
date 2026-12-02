package workers

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestBlockersResolved_Name(t *testing.T) {
	task := &NotificationBlockersResolvedTask{}
	if task.Name() != model.SubjectBlockersResolved || task.Name() != "notification.blockers_resolved" {
		t.Fatalf("expected notification.blockers_resolved, got %s", task.Name())
	}
}

func TestBlockersResolved_SendsToEnabledRecipients(t *testing.T) {
	noRow, keyMissing, optedOut := uuid.New(), uuid.New(), uuid.New()
	projectID := uuid.New()

	users := &mockUserRepo{users: map[uuid.UUID]*model.User{
		noRow:      {ID: noRow, Email: "norow@example.com", DisplayName: "No Row"},
		keyMissing: {ID: keyMissing, Email: "missing@example.com", DisplayName: "Key Missing"},
		optedOut:   {ID: optedOut, Email: "out@example.com", DisplayName: "Opted Out"},
	}}
	settings := &mockUserSettingRepo{settings: map[string]*model.UserSetting{
		settingKey(keyMissing, projectID, "notifications"): {UserID: keyMissing, ProjectID: &projectID, Key: "notifications", Value: json.RawMessage(`{"assigned_to_me":true}`)},
		settingKey(optedOut, projectID, "notifications"):   {UserID: optedOut, ProjectID: &projectID, Key: "notifications", Value: json.RawMessage(`{"blockers_resolved":false}`)},
	}}
	sender := &mockEmailSender{}
	task := NewNotificationBlockersResolvedTask(users, settings, sender, newTestURLBuilder(), zerolog.Nop())

	payload, _ := json.Marshal(model.BlockersResolvedEvent{
		WorkItemID: uuid.New(), ProjectKey: "TP", ProjectID: projectID, ItemNumber: 12, Title: "Ship it",
		BlockerDisplayID: "TP-3", BlockerTitle: "Fix the build", BlockerCategory: model.CategoryDone,
		ActorID: uuid.New(), RecipientIDs: []uuid.UUID{noRow, keyMissing, optedOut},
	})
	if err := task.Execute(context.Background(), payload); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var to []string
	for _, m := range sender.sent {
		to = append(to, m.to)
	}
	slices.Sort(to)
	if want := []string{"missing@example.com", "norow@example.com"}; !slices.Equal(to, want) {
		t.Fatalf("sent to %v, want %v", to, want)
	}
}

func TestBlockersResolved_InvalidPayloadIsDropped(t *testing.T) {
	sender := &mockEmailSender{}
	task := NewNotificationBlockersResolvedTask(&mockUserRepo{users: map[uuid.UUID]*model.User{}}, &mockUserSettingRepo{settings: map[string]*model.UserSetting{}}, sender, newTestURLBuilder(), zerolog.Nop())
	if err := task.Execute(context.Background(), []byte("{not json")); err != nil {
		t.Fatalf("expected nil for an invalid payload, got %v", err)
	}
	if len(sender.sent) != 0 {
		t.Fatalf("expected no email, sent %d", len(sender.sent))
	}
}

func TestBlockersResolved_HiddenBlockerIsNotNamed(t *testing.T) {
	recipient, projectID := uuid.New(), uuid.New()
	users := &mockUserRepo{users: map[uuid.UUID]*model.User{
		recipient: {ID: recipient, Email: "r@example.com", DisplayName: "R"},
	}}
	sender := &mockEmailSender{}
	task := NewNotificationBlockersResolvedTask(users, &mockUserSettingRepo{settings: map[string]*model.UserSetting{}}, sender, newTestURLBuilder(), zerolog.Nop())

	payload, _ := json.Marshal(model.BlockersResolvedEvent{
		WorkItemID: uuid.New(), ProjectKey: "TP", ProjectID: projectID, ItemNumber: 12, Title: "Ship it",
		BlockerCategory: model.CategoryDone, ActorID: uuid.New(), RecipientIDs: []uuid.UUID{recipient},
	})
	if err := task.Execute(context.Background(), payload); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sender.sent) != 1 {
		t.Fatalf("expected 1 email, got %d", len(sender.sent))
	}
	body := sender.sent[0].body
	if strings.Contains(body, "<strong></strong>") || strings.Contains(body, "blocker,") {
		t.Fatalf("email for a hidden blocker still has the named-blocker sentence: %s", body)
	}
	if !strings.Contains(body, "Its last open blocker was closed.") {
		t.Fatalf("email lacks the unnamed-blocker sentence: %s", body)
	}
}
