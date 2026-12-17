package service

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/i18n"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/webpush"
	"github.com/aidan-bailey/weaver/internal/weburl"
)

const (
	// pushTitleMax and pushBodyMax are the longest title and body a
	// notification carries, in characters. A push service takes about 4 KB of
	// payload, and a phone shows far less.
	pushTitleMax = 100
	pushBodyMax  = 200
)

// ellipsize returns s when it has at most max characters, else its first max-1
// characters and "…". It counts characters, never bytes, so it can not split
// one: a title of emoji or Arabic stays valid UTF-8 and so valid JSON.
// It differs from cutRunes, which cuts hard at max characters and adds no ellipsis.
func ellipsize(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

// testNotification is what the test button sends: the brand as the title.
func testNotification(lang, brand, baseURL string) webpush.Notification {
	return webpush.Notification{
		Title:    ellipsize(brand, pushTitleMax),
		Body:     ellipsize(i18n.T(lang, "push.test.body"), pushBodyMax),
		Navigate: weburl.Feed(baseURL),
		Tag:      "test",
	}
}

// sessionWaitNotification is what a session that waits on its assignee sends: the item as the
// title, loom's reason for the wait as the body (a fixed text when it gave none), and the
// item's Agents tab to open. The tag names the wait, so a device shows a wait once.
func sessionWaitNotification(lang, baseURL string, w model.DueSessionWait) webpush.Notification {
	body := w.WaitReason
	if body == "" {
		key := "push.session.needs_you"
		if w.Group == "your_turn" {
			key = "push.session.done"
		}
		body = i18n.T(lang, key)
	}
	return webpush.Notification{
		Title:    ellipsize(fmt.Sprintf("%s-%d %s", w.ProjectKey, w.ItemNumber, w.ItemTitle), pushTitleMax),
		Body:     ellipsize(body, pushBodyMax),
		Navigate: weburl.WorkItemAgentTab(baseURL, w.Namespace, w.ProjectKey, w.ItemNumber),
		Tag:      fmt.Sprintf("session:%s:%d", w.SessionID, w.WaitSince.Unix()),
	}
}

// chatWaitNotification is what an item chat whose last turn asked its owner something sends:
// the item as the title, the agent's name and the gist of its question as the body (a fixed
// text when the gist is empty), and that agent's chat on the item to open. The tag names the
// verdict, so a device shows a verdict once.
func chatWaitNotification(lang, baseURL string, w model.DueChatWait) webpush.Notification {
	body := i18n.T(lang, "push.chat.reply", "agent", w.AgentName)
	if w.Gist != "" {
		body = w.AgentName + ": " + w.Gist
	}
	return webpush.Notification{
		Title:    ellipsize(fmt.Sprintf("%s-%d %s", w.ProjectKey, w.ItemNumber, w.ItemTitle), pushTitleMax),
		Body:     ellipsize(body, pushBodyMax),
		Navigate: weburl.WorkItemChat(baseURL, w.Namespace, w.ProjectKey, w.ItemNumber, w.AgentKey),
		Tag:      fmt.Sprintf("chat:%s:%d", w.ConversationID, w.AttentionAt.Unix()),
	}
}

// approvalNotification is what an item chat whose agent asks its owner to approve a call
// sends: the item as the title, a fixed text naming the agent as the body (the call itself is
// not shown), and that agent's chat on the item to open. The tag names the buzz by the time it
// was sent, so a later approval of the chat shows apart from an earlier one.
func approvalNotification(lang, baseURL string, t model.PushChatTarget, conversationID uuid.UUID, at time.Time) webpush.Notification {
	return webpush.Notification{
		Title:    ellipsize(fmt.Sprintf("%s-%d %s", t.ProjectKey, t.ItemNumber, t.ItemTitle), pushTitleMax),
		Body:     ellipsize(i18n.T(lang, "push.chat.approval", "agent", t.AgentName), pushBodyMax),
		Navigate: weburl.WorkItemChat(baseURL, t.Namespace, t.ProjectKey, t.ItemNumber, t.AgentKey),
		Tag:      fmt.Sprintf("chat:%s:approval:%d", conversationID, at.Unix()),
	}
}
