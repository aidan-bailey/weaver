package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/webpush"
)

// FeedPushSessions claims the session waits that are due.
type FeedPushSessions interface {
	ClaimDueWaits(ctx context.Context, startedBy, now time.Time) ([]model.DueSessionWait, error)
}

// FeedPushChats claims the chat verdicts that are due.
type FeedPushChats interface {
	ClaimDueAttention(ctx context.Context, startedBy, now time.Time) ([]model.DueChatWait, error)
	PushTarget(ctx context.Context, conversationID uuid.UUID) (*model.PushChatTarget, error)
}

// FeedPusher sends a notification to every device of a user (PushService).
type FeedPusher interface {
	Notify(ctx context.Context, userID uuid.UUID, n webpush.Notification) int
}

// FeedPushDeps are what NewFeedPushService needs.
type FeedPushDeps struct {
	Sessions       FeedPushSessions // nil: no session waits (the API process)
	Chats          FeedPushChats    // nil: no chat waits
	Push           FeedPusher
	UserSettings   PushUserSettings
	SystemSettings PushSystemSettings
	BaseURL        string           // the public web base, no trailing slash
	Now            func() time.Time // nil: time.Now
	Budget         time.Duration    // 0: PushCheckBudget
}

// FeedPushService is the worker's check that buzzes a user's devices for an
// entry that has waited on their Feed for PushWaitDelay.
type FeedPushService struct {
	d FeedPushDeps
}

// NewFeedPushService returns a FeedPushService over d.
func NewFeedPushService(d FeedPushDeps) *FeedPushService {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Budget <= 0 {
		d.Budget = PushCheckBudget
	}
	d.BaseURL = strings.TrimRight(d.BaseURL, "/")
	return &FeedPushService{d: d}
}

// Check claims every wait that is PushWaitDelay old and sends each once. It
// claims first and sends after: the claim marks a wait as told, so a crash or a
// spent budget between the two loses that buzz rather than repeating it. It
// claims the session waits, then the chat verdicts (when the setting
// feature_assistant_waiting shows them on the Feed), and sends all of them under
// one budget; a failed claim of one kind does not stop the other. It ends at the
// budget, counting what it claimed and did not send in its error. A user with no
// device, or whose device refuses, is not an error: Notify logs it.
func (s *FeedPushService) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, s.d.Budget)
	defer cancel()

	now := s.d.Now().UTC()
	startedBy := now.Add(-PushWaitDelay)
	var errs []error

	var sessions []model.DueSessionWait
	if s.d.Sessions != nil {
		var err error
		if sessions, err = s.d.Sessions.ClaimDueWaits(ctx, startedBy, now); err != nil {
			errs = append(errs, err) // the repository names the claim
		}
	}
	var chats []model.DueChatWait
	if s.d.Chats != nil && s.waitingOn(ctx) {
		var err error
		if chats, err = s.d.Chats.ClaimDueAttention(ctx, startedBy, now); err != nil {
			errs = append(errs, err) // the repository names the claim
		}
	}

	dropped := 0
	send := func(idKey, id string, kind string, userID uuid.UUID, notification func(lang string) webpush.Notification) {
		if ctx.Err() != nil {
			dropped++
			return
		}
		n := notification(pushLanguage(ctx, s.d.UserSettings, userID))
		if s.d.Push.Notify(ctx, userID, n) == 0 {
			log.Ctx(ctx).Debug().Str(idKey, id).Msgf("a %s wait reached no device", kind)
		}
	}
	for _, w := range sessions {
		send("session_id", w.SessionID.String(), "session", w.UserID, func(lang string) webpush.Notification {
			return sessionWaitNotification(lang, s.d.BaseURL, w)
		})
	}
	for _, w := range chats {
		send("conversation_id", w.ConversationID.String(), "chat", w.UserID, func(lang string) webpush.Notification {
			return chatWaitNotification(lang, s.d.BaseURL, w)
		})
	}
	if dropped > 0 {
		errs = append(errs, fmt.Errorf("push check ran out of time: %d claimed waits were not sent", dropped))
	}
	return errors.Join(errs...)
}

// waitingOn reports whether feature_assistant_waiting is on, which is what puts
// chat verdicts on the Feed: a JSON bool, off when missing or unreadable, as
// AssistantService.waitingOn reads it. Claiming a verdict the Feed does not show
// would mark a wait the user never sees.
func (s *FeedPushService) waitingOn(ctx context.Context) bool {
	if s.d.SystemSettings == nil {
		return false
	}
	st, err := s.d.SystemSettings.Get(ctx, model.SettingFeatureAssistantWaiting)
	if err != nil {
		return false
	}
	var on bool
	return json.Unmarshal(st.Value, &on) == nil && on
}

// ApprovalWaiting buzzes the owner's devices for an approval that an item chat's agent has
// asked of them for PushWaitDelay. The API process calls it from its own timer, because a
// pending approval lives only in that process's memory. It tells the owner of an item chat
// whose Feed entry exists (PushTarget), whether or not feature_assistant_waiting is on: the Feed
// lists approvals either way. A chat with no target is silent; a failed lookup is logged and
// the buzz is lost, as a failed send is.
func (s *FeedPushService) ApprovalWaiting(ctx context.Context, conversationID uuid.UUID) {
	if s.d.Chats == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, s.d.Budget)
	defer cancel()
	target, err := s.d.Chats.PushTarget(ctx, conversationID)
	if errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Debug().Str("conversation_id", conversationID.String()).Msg("an approval waited on a chat the Feed does not show")
		return
	}
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("conversation_id", conversationID.String()).Msg("finding who an approval waits on")
		return
	}
	n := approvalNotification(pushLanguage(ctx, s.d.UserSettings, target.UserID), s.d.BaseURL, *target, conversationID, s.d.Now().UTC())
	if s.d.Push.Notify(ctx, target.UserID, n) == 0 {
		log.Ctx(ctx).Debug().Str("conversation_id", conversationID.String()).Msg("an approval wait reached no device")
	}
}
