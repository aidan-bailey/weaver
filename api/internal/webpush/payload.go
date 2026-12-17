package webpush

import (
	"encoding/json"
	"fmt"
)

// Notification is what a push shows: the declarative Web Push message needs a
// title, a body, the URL a tap opens, and a tag that makes a newer
// notification replace an older one with the same tag.
type Notification struct{ Title, Body, Navigate, Tag string }

type declarativePayload struct {
	// WebPush is the magic number (8030) that marks a declarative message, one
	// the browser shows itself with no service worker running.
	WebPush      int                     `json:"web_push"`
	Notification declarativeNotification `json:"notification"`
}

type declarativeNotification struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	Navigate string `json:"navigate"`
	Tag      string `json:"tag"`
}

// Payload is the declarative Web Push JSON for n.
func Payload(n Notification) ([]byte, error) {
	b, err := json.Marshal(declarativePayload{
		WebPush: 8030,
		Notification: declarativeNotification{
			Title: n.Title, Body: n.Body, Navigate: n.Navigate, Tag: n.Tag,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("encoding push payload: %w", err)
	}
	return b, nil
}
