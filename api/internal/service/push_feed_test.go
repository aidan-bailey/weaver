package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/webpush"
)

// fpSessions is a FeedPushSessions: each call hands out what was queued and records its arguments.
type fpSessions struct {
	due       []model.DueSessionWait
	err       error
	calls     int
	startedBy time.Time
	now       time.Time
}

func (f *fpSessions) ClaimDueWaits(_ context.Context, startedBy, now time.Time) ([]model.DueSessionWait, error) {
	f.calls++
	f.startedBy, f.now = startedBy, now
	out := f.due
	f.due = nil // a claim marks what it returns, so a second call finds nothing
	return out, f.err
}

// fpChats is a FeedPushChats: it hands out what was queued once and records its calls.
type fpChats struct {
	due       []model.DueChatWait
	err       error
	calls     int
	startedBy time.Time
	now       time.Time

	target    *model.PushChatTarget // what PushTarget answers
	targetErr error
	targetFor []uuid.UUID // the conversations PushTarget was asked about
}

func (f *fpChats) PushTarget(_ context.Context, conversationID uuid.UUID) (*model.PushChatTarget, error) {
	f.targetFor = append(f.targetFor, conversationID)
	return f.target, f.targetErr
}

func (f *fpChats) ClaimDueAttention(_ context.Context, startedBy, now time.Time) ([]model.DueChatWait, error) {
	f.calls++
	f.startedBy, f.now = startedBy, now
	out := f.due
	f.due = nil
	return out, f.err
}

type fpSent struct {
	user uuid.UUID
	n    webpush.Notification
}

// fpPusher is a FeedPusher: it records each Notify, answers accepted, and with block set waits for the context to end.
type fpPusher struct {
	mu       sync.Mutex
	sent     []fpSent
	accepted int
	block    bool
}

func (p *fpPusher) Notify(ctx context.Context, userID uuid.UUID, n webpush.Notification) int {
	p.mu.Lock()
	p.sent = append(p.sent, fpSent{userID, n})
	p.mu.Unlock()
	if p.block {
		<-ctx.Done()
		return 0
	}
	return p.accepted
}

func (p *fpPusher) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.sent)
}

var fpNow = time.Date(2026, 12, 17, 9, 1, 0, 0, time.UTC)

func fpWait(reason string) model.DueSessionWait {
	return model.DueSessionWait{
		SessionID: uuid.New(), UserID: uuid.New(), Namespace: "acme", ProjectKey: "ADEVT", ItemNumber: 1568,
		ItemTitle: "PWA for iPhone 15", Group: "needs_you", WaitReason: reason, WaitSince: fpNow.Add(-time.Minute),
	}
}

func newFeedPush(sessions FeedPushSessions, pusher FeedPusher, budget time.Duration) *FeedPushService {
	settings := &pshSettings{lang: map[uuid.UUID]json.RawMessage{}, system: map[string]json.RawMessage{}}
	return NewFeedPushService(FeedPushDeps{
		Sessions: sessions, Push: pusher, UserSettings: settings, SystemSettings: pshSystemSettings{settings},
		BaseURL: pshBase, Now: func() time.Time { return fpNow }, Budget: budget,
	})
}

func TestFeedPush_Check_SendsOnce(t *testing.T) {
	w := fpWait("Which database?")
	sessions := &fpSessions{due: []model.DueSessionWait{w}}
	pusher := &fpPusher{accepted: 1}
	svc := newFeedPush(sessions, pusher, 0)

	if err := svc.Check(context.Background()); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !sessions.startedBy.Equal(fpNow.Add(-PushWaitDelay)) || !sessions.now.Equal(fpNow) {
		t.Errorf("the claim was asked with startedBy %s and now %s, want %s and %s",
			sessions.startedBy, sessions.now, fpNow.Add(-PushWaitDelay), fpNow)
	}
	if len(pusher.sent) != 1 || pusher.sent[0].user != w.UserID {
		t.Fatalf("sent %+v, want one notification for the assignee", pusher.sent)
	}
	if want := sessionWaitNotification("en", pshBase, w); pusher.sent[0].n != want {
		t.Errorf("sent %+v, want %+v", pusher.sent[0].n, want)
	}

	if err := svc.Check(context.Background()); err != nil {
		t.Fatalf("second Check: %v", err)
	}
	if len(pusher.sent) != 1 {
		t.Errorf("the second Check sent %d more", len(pusher.sent)-1)
	}
}

func TestFeedPush_Check_NoDeviceIsNotAnError(t *testing.T) {
	sessions := &fpSessions{due: []model.DueSessionWait{fpWait("")}}
	pusher := &fpPusher{accepted: 0}
	if err := newFeedPush(sessions, pusher, 0).Check(context.Background()); err != nil {
		t.Errorf("Check = %v, want nil when no device took it", err)
	}
	if len(pusher.sent) != 1 {
		t.Errorf("Notify called %d times, want 1", len(pusher.sent))
	}
}

func TestFeedPush_Check_ClaimErrorKeepsItsOwnPrefixOnly(t *testing.T) {
	boom := errors.New("db down")
	// The repository names the claim; Check must not name it a second time.
	sessions := &fpSessions{err: fmt.Errorf("claiming due session waits: %w", boom)}
	chats := &fpChats{err: fmt.Errorf("claiming due chat verdicts: %w", boom)}
	err := newFeedPushWithChats(sessions, chats, &fpPusher{}, json.RawMessage(`true`)).Check(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Check = %v, want it to wrap %v", err, boom)
	}
	for _, prefix := range []string{"claiming due session waits", "claiming due chat verdicts"} {
		if n := strings.Count(err.Error(), prefix); n != 1 {
			t.Errorf("%q appears %d times in %q, want once", prefix, n, err)
		}
	}
}

func TestFeedPush_TrailingSlashBaseURLGivesSingleSlashLinks(t *testing.T) {
	w := fpWait("Which database?")
	pusher := &fpPusher{accepted: 1}
	settings := &pshSettings{lang: map[uuid.UUID]json.RawMessage{}, system: map[string]json.RawMessage{}}
	svc := NewFeedPushService(FeedPushDeps{
		Sessions: &fpSessions{due: []model.DueSessionWait{w}}, Push: pusher,
		UserSettings: settings, SystemSettings: pshSystemSettings{settings},
		BaseURL: pshBase + "/", Now: func() time.Time { return fpNow },
	})
	if err := svc.Check(context.Background()); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(pusher.sent) != 1 {
		t.Fatalf("sent %d, want 1", len(pusher.sent))
	}
	if want := sessionWaitNotification("en", pshBase, w).Navigate; pusher.sent[0].n.Navigate != want {
		t.Errorf("navigate = %q, want %q", pusher.sent[0].n.Navigate, want)
	}
}

func TestFeedPush_Check_ClaimErrorIsReturned(t *testing.T) {
	boom := errors.New("db down")
	sessions := &fpSessions{err: boom}
	pusher := &fpPusher{}
	err := newFeedPush(sessions, pusher, 0).Check(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Check = %v, want it to wrap %v", err, boom)
	}
	if len(pusher.sent) != 0 {
		t.Errorf("Notify called %d times after a failed claim", len(pusher.sent))
	}
}

func TestFeedPush_Check_StopsAtBudget(t *testing.T) {
	sessions := &fpSessions{due: []model.DueSessionWait{fpWait("a"), fpWait("b"), fpWait("c")}}
	pusher := &fpPusher{block: true}
	svc := newFeedPush(sessions, pusher, 50*time.Millisecond)

	start := time.Now()
	err := svc.Check(context.Background())
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("Check took %s with a 50ms budget", elapsed)
	}
	if err == nil || !strings.Contains(err.Error(), "2 claimed waits were not sent") {
		t.Fatalf("Check = %v, want an error naming 2 claimed waits not sent", err)
	}
	if pusher.count() != 1 {
		t.Errorf("Notify called %d times, want 1 (the others dropped once the budget ended)", pusher.count())
	}

	// A later check with a working pusher is not held back by the earlier one.
	working := &fpPusher{accepted: 1}
	svc = newFeedPush(sessions, working, 0)
	sessions.due = []model.DueSessionWait{fpWait("d")}
	if err := svc.Check(context.Background()); err != nil {
		t.Errorf("a later Check = %v, want nil", err)
	}
	if working.count() != 1 {
		t.Errorf("a later Check sent %d, want 1", working.count())
	}
}

func TestFeedPush_Check_NilSessionsAndChats(t *testing.T) {
	pusher := &fpPusher{}
	svc := newFeedPush(nil, pusher, 0)
	if err := svc.Check(context.Background()); err != nil {
		t.Errorf("Check = %v, want nil", err)
	}
	if len(pusher.sent) != 0 {
		t.Errorf("Notify called %d times with nothing to check", len(pusher.sent))
	}
}

func fpChat(gist string) model.DueChatWait {
	return model.DueChatWait{
		ConversationID: uuid.New(), UserID: uuid.New(), Namespace: "acme", ProjectKey: "ADEVT", ItemNumber: 1568,
		ItemTitle: "PWA for iPhone 15", AgentKey: "assistant", AgentName: "Assistant", Gist: gist, AttentionAt: fpNow.Add(-time.Minute),
	}
}

// newFeedPushWithChats is newFeedPush with a chat claimer, and the setting
// feature_assistant_waiting stored as value (nil: missing).
func newFeedPushWithChats(sessions FeedPushSessions, chats FeedPushChats, pusher FeedPusher, value json.RawMessage) *FeedPushService {
	settings := &pshSettings{lang: map[uuid.UUID]json.RawMessage{}, system: map[string]json.RawMessage{}}
	if value != nil {
		settings.system[model.SettingFeatureAssistantWaiting] = value
	}
	return NewFeedPushService(FeedPushDeps{
		Sessions: sessions, Chats: chats, Push: pusher, UserSettings: settings, SystemSettings: pshSystemSettings{settings},
		BaseURL: pshBase, Now: func() time.Time { return fpNow },
	})
}

func TestFeedPush_Check_ChatVerdicts(t *testing.T) {
	w := fpChat("Which file?")
	chats := &fpChats{due: []model.DueChatWait{w}}
	sessions := &fpSessions{due: []model.DueSessionWait{fpWait("Which database?")}}
	pusher := &fpPusher{accepted: 1}
	svc := newFeedPushWithChats(sessions, chats, pusher, json.RawMessage(`true`))

	if err := svc.Check(context.Background()); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !chats.startedBy.Equal(fpNow.Add(-PushWaitDelay)) || !chats.now.Equal(fpNow) {
		t.Errorf("the claim was asked with startedBy %s and now %s, want %s and %s",
			chats.startedBy, chats.now, fpNow.Add(-PushWaitDelay), fpNow)
	}
	if len(pusher.sent) != 2 {
		t.Fatalf("sent %d notifications, want the session's and the chat's: %+v", len(pusher.sent), pusher.sent)
	}
	got := pusher.sent[1]
	if got.user != w.UserID {
		t.Errorf("the chat's notification went to %s, want its owner %s", got.user, w.UserID)
	}
	if want := chatWaitNotification("en", pshBase, w); got.n != want {
		t.Errorf("sent %+v, want %+v", got.n, want)
	}

	if err := svc.Check(context.Background()); err != nil {
		t.Fatalf("second Check: %v", err)
	}
	if len(pusher.sent) != 2 {
		t.Errorf("the second Check sent %d more", len(pusher.sent)-2)
	}
}

func TestFeedPush_Check_ChatVerdictsOffClaimsNothing(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value json.RawMessage
	}{
		{"off", json.RawMessage(`false`)},
		{"missing", nil},
		{"unreadable", json.RawMessage(`"yes"`)},
		{"not JSON", json.RawMessage(`{`)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chats := &fpChats{due: []model.DueChatWait{fpChat("Which file?")}}
			pusher := &fpPusher{accepted: 1}
			svc := newFeedPushWithChats(nil, chats, pusher, tt.value)
			if err := svc.Check(context.Background()); err != nil {
				t.Fatalf("Check: %v", err)
			}
			if chats.calls != 0 {
				t.Errorf("ClaimDueAttention was called %d times with the setting %s", chats.calls, tt.name)
			}
			if len(pusher.sent) != 0 {
				t.Errorf("sent %d notifications", len(pusher.sent))
			}
		})
	}
}

func TestFeedPush_Check_OneClaimFailingDoesNotStopTheOther(t *testing.T) {
	boom := errors.New("sessions down")
	sessions := &fpSessions{err: boom}
	w := fpChat("")
	chats := &fpChats{due: []model.DueChatWait{w}}
	pusher := &fpPusher{accepted: 1}
	err := newFeedPushWithChats(sessions, chats, pusher, json.RawMessage(`true`)).Check(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Check = %v, want it to wrap %v", err, boom)
	}
	if len(pusher.sent) != 1 || pusher.sent[0].user != w.UserID {
		t.Errorf("sent %+v, want the chat's notification despite the failed session claim", pusher.sent)
	}

	// And the other way round: the chat claim fails, the session still sends.
	bang := errors.New("chats down")
	sessions = &fpSessions{due: []model.DueSessionWait{fpWait("x")}}
	chats = &fpChats{err: bang}
	pusher = &fpPusher{accepted: 1}
	err = newFeedPushWithChats(sessions, chats, pusher, json.RawMessage(`true`)).Check(context.Background())
	if !errors.Is(err, bang) {
		t.Fatalf("Check = %v, want it to wrap %v", err, bang)
	}
	if len(pusher.sent) != 1 {
		t.Errorf("sent %d, want the session's notification despite the failed chat claim", len(pusher.sent))
	}
}

func TestFeedPush_Check_BudgetCountsBothKinds(t *testing.T) {
	sessions := &fpSessions{due: []model.DueSessionWait{fpWait("a"), fpWait("b")}}
	chats := &fpChats{due: []model.DueChatWait{fpChat("c"), fpChat("d")}}
	pusher := &fpPusher{block: true}
	settings := &pshSettings{lang: map[uuid.UUID]json.RawMessage{}, system: map[string]json.RawMessage{model.SettingFeatureAssistantWaiting: json.RawMessage(`true`)}}
	svc := NewFeedPushService(FeedPushDeps{
		Sessions: sessions, Chats: chats, Push: pusher, UserSettings: settings, SystemSettings: pshSystemSettings{settings},
		BaseURL: pshBase, Now: func() time.Time { return fpNow }, Budget: 50 * time.Millisecond,
	})
	err := svc.Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "3 claimed waits were not sent") {
		t.Fatalf("Check = %v, want an error naming 3 claimed waits not sent (one of four was sent)", err)
	}
}

func TestFeedPush_ApprovalWaiting_Sends(t *testing.T) {
	conv := uuid.New()
	target := model.PushChatTarget{
		UserID: uuid.New(), Namespace: "acme", ProjectKey: "ADEVT", ItemNumber: 1568,
		ItemTitle: "PWA for iPhone 15", AgentKey: "planner", AgentName: "Planner",
	}
	chats := &fpChats{target: &target}
	pusher := &fpPusher{accepted: 1}
	// Neither Sessions nor the setting feature_assistant_waiting: the Feed lists approvals either way.
	svc := newFeedPushWithChats(nil, chats, pusher, json.RawMessage(`false`))

	svc.ApprovalWaiting(context.Background(), conv)

	if len(chats.targetFor) != 1 || chats.targetFor[0] != conv {
		t.Fatalf("PushTarget was asked about %v, want the conversation %s", chats.targetFor, conv)
	}
	if len(pusher.sent) != 1 || pusher.sent[0].user != target.UserID {
		t.Fatalf("sent %+v, want one notification for the owner", pusher.sent)
	}
	got := pusher.sent[0].n
	if got.Body != "Planner is waiting for your approval." {
		t.Errorf("body = %q", got.Body)
	}
	if want := "https://w.example/acme/projects/ADEVT/items/1568?tab=assistant&agent=planner"; got.Navigate != want {
		t.Errorf("navigate = %q, want %q", got.Navigate, want)
	}
	if want := fmt.Sprintf("chat:%s:approval:%d", conv, fpNow.Unix()); got.Tag != want {
		t.Errorf("tag = %q, want %q", got.Tag, want)
	}
	if want := approvalNotification("en", pshBase, target, conv, fpNow); got != want {
		t.Errorf("sent %+v, want %+v", got, want)
	}
}

func TestFeedPush_ApprovalWaiting_NoTargetIsQuiet(t *testing.T) {
	var logged bytes.Buffer
	ctx := zerolog.New(&logged).Level(zerolog.DebugLevel).WithContext(context.Background())
	chats := &fpChats{targetErr: fmt.Errorf("assistant conversation: %w", model.ErrNotFound)}
	pusher := &fpPusher{accepted: 1}
	newFeedPushWithChats(nil, chats, pusher, nil).ApprovalWaiting(ctx, uuid.New())

	if len(pusher.sent) != 0 {
		t.Errorf("sent %+v for a chat with no target", pusher.sent)
	}
	for _, level := range []string{`"level":"error"`, `"level":"warn"`} {
		if strings.Contains(logged.String(), level) {
			t.Errorf("a missing target logged %s: %s", level, logged.String())
		}
	}
}

func TestFeedPush_ApprovalWaiting_LookupErrorIsLoggedNotSent(t *testing.T) {
	var logged bytes.Buffer
	ctx := zerolog.New(&logged).WithContext(context.Background())
	chats := &fpChats{targetErr: errors.New("db down")}
	pusher := &fpPusher{accepted: 1}
	newFeedPushWithChats(nil, chats, pusher, nil).ApprovalWaiting(ctx, uuid.New())

	if len(pusher.sent) != 0 {
		t.Errorf("sent %+v after a failed lookup", pusher.sent)
	}
	if !strings.Contains(logged.String(), `"level":"warn"`) || !strings.Contains(logged.String(), "db down") {
		t.Errorf("a failed lookup was logged as %q, want a warning naming the error", logged.String())
	}
}

func TestFeedPush_ApprovalWaiting_WithoutChatsDoesNothing(t *testing.T) {
	pusher := &fpPusher{accepted: 1}
	newFeedPush(nil, pusher, 0).ApprovalWaiting(context.Background(), uuid.New()) // Chats nil: must not panic
	if len(pusher.sent) != 0 {
		t.Errorf("sent %+v", pusher.sent)
	}
}
