package service

import (
	"github.com/aidan-bailey/weaver/internal/i18n"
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
