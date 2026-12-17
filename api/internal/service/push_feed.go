package service

import (
	"context"
	"errors"
	"fmt"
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

// FeedPushChats claims the chat waits that are due. Its methods arrive with the chat waits.
type FeedPushChats interface{}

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
	return &FeedPushService{d: d}
}

// Check claims every wait that is PushWaitDelay old and sends each once. It
// claims first and sends after: the claim marks a wait as told, so a crash or a
// spent budget between the two loses that buzz rather than repeating it. It
// ends at the budget, counting what it claimed and did not send in its error.
// A user with no device, or whose device refuses, is not an error: Notify logs it.
func (s *FeedPushService) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, s.d.Budget)
	defer cancel()

	var errs []error
	dropped := 0
	if s.d.Sessions != nil {
		d, err := s.checkSessions(ctx)
		dropped += d
		if err != nil {
			errs = append(errs, err)
		}
	}
	if dropped > 0 {
		errs = append(errs, fmt.Errorf("push check ran out of time: %d claimed waits were not sent", dropped))
	}
	return errors.Join(errs...)
}

// checkSessions claims the due session waits and sends them, and returns how
// many it claimed and could not send before the context ended.
func (s *FeedPushService) checkSessions(ctx context.Context) (int, error) {
	now := s.d.Now().UTC()
	due, err := s.d.Sessions.ClaimDueWaits(ctx, now.Add(-PushWaitDelay), now)
	if err != nil {
		return 0, fmt.Errorf("claiming due session waits: %w", err)
	}
	dropped := 0
	for _, w := range due {
		if ctx.Err() != nil {
			dropped++
			continue
		}
		n := sessionWaitNotification(pushLanguage(ctx, s.d.UserSettings, w.UserID), s.d.BaseURL, w)
		if s.d.Push.Notify(ctx, w.UserID, n) == 0 {
			log.Ctx(ctx).Debug().Str("session_id", w.SessionID.String()).Msg("a session wait reached no device")
		}
	}
	return dropped, nil
}
