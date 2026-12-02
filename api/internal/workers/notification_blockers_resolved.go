package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"html"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/i18n"
	"github.com/aidan-bailey/weaver/internal/model"
)

// NotificationBlockersResolvedTask emails the assignee and watchers of a work
// item whose last open blocker was closed.
type NotificationBlockersResolvedTask struct {
	users    userRepository
	settings userSettingRepository
	sender   emailSender
	urls     *URLBuilder
	logger   zerolog.Logger
}

// NewNotificationBlockersResolvedTask creates the task.
func NewNotificationBlockersResolvedTask(
	users userRepository,
	settings userSettingRepository,
	sender emailSender,
	urls *URLBuilder,
	logger zerolog.Logger,
) *NotificationBlockersResolvedTask {
	return &NotificationBlockersResolvedTask{
		users:    users,
		settings: settings,
		sender:   sender,
		urls:     urls,
		logger:   logger,
	}
}

// Name returns the task name used as the NATS subject suffix.
func (t *NotificationBlockersResolvedTask) Name() string {
	return model.SubjectBlockersResolved
}

// Execute emails each recipient in the event who has the notification enabled
// for the item's project. The service already chose the recipients; a failed
// send is logged and the rest still go out, so a redelivery can't resend them.
func (t *NotificationBlockersResolvedTask) Execute(ctx context.Context, payload []byte) error {
	var evt model.BlockersResolvedEvent
	if err := json.Unmarshal(payload, &evt); err != nil {
		t.logger.Error().Err(err).Msg("invalid blockers resolved event payload")
		return nil
	}

	l := t.logger.With().
		Str("project_key", evt.ProjectKey).
		Int("item_number", evt.ItemNumber).
		Logger()

	itemURL := t.urls.WorkItem(ctx, evt.ProjectID, evt.ProjectKey, evt.ItemNumber)

	for _, userID := range evt.RecipientIDs {
		if !t.isEnabled(ctx, userID, evt.ProjectID) {
			l.Debug().Str("user_id", userID.String()).Msg("blockers resolved notification disabled for user")
			continue
		}
		user, err := t.users.GetByID(ctx, userID)
		if err != nil {
			l.Warn().Err(err).Str("user_id", userID.String()).Msg("loading blockers resolved recipient")
			continue
		}

		lang := getUserLanguage(ctx, t.settings, userID)
		subject := i18n.T(lang, "email.blockers_resolved.subject",
			"projectKey", evt.ProjectKey,
			"itemNumber", fmt.Sprintf("%d", evt.ItemNumber),
			"title", evt.Title)
		body := blockersResolvedEmailHTML(lang, evt, itemURL)

		if err := t.sender.Send(ctx, user.Email, subject, body); err != nil {
			l.Error().Err(err).Str("to", user.Email).Msg("failed to send blockers resolved notification")
			continue
		}
		l.Info().Str("to", user.Email).Msg("blockers resolved notification sent")
	}
	return nil
}

// isEnabled reports whether userID wants this notification for projectID. It
// is on by default: with no saved preferences, or saved preferences that
// predate the setting, the user gets it.
func (t *NotificationBlockersResolvedTask) isEnabled(ctx context.Context, userID, projectID uuid.UUID) bool {
	prefs := model.DefaultNotificationPreferences()
	setting, err := t.settings.Get(ctx, userID, &projectID, "notifications")
	if err != nil {
		return prefs.BlockersResolved
	}
	if err := json.Unmarshal(setting.Value, &prefs); err != nil {
		t.logger.Warn().Err(err).Msg("invalid notification preferences, using defaults")
		return model.DefaultNotificationPreferences().BlockersResolved
	}
	return prefs.BlockersResolved
}

func blockersResolvedEmailHTML(lang string, evt model.BlockersResolvedEvent, itemURL string) string {
	// An event without a blocker went to recipients who can't read the
	// blocker's project; their email must not name it.
	intro := i18n.T(lang, "email.blockers_resolved.intro_hidden")
	if evt.BlockerDisplayID != "" {
		intro = i18n.T(lang, "email.blockers_resolved.intro",
			"blockerDisplayID", html.EscapeString(evt.BlockerDisplayID),
			"blockerTitle", html.EscapeString(evt.BlockerTitle))
	}
	content := fmt.Sprintf("<p>%s</p>\n  %s", intro, itemCard(evt.ProjectKey, evt.ItemNumber, html.EscapeString(evt.Title), ""))
	return emailHTML(lang, "email.blockers_resolved.cta", itemURL, "email.blockers_resolved.footer", content)
}
