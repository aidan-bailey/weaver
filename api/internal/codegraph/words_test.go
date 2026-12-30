package codegraph

import (
	"slices"
	"strings"
	"testing"
)

func TestWords(t *testing.T) {
	for _, tt := range []struct{ text, want string }{
		{"RepoMirrorRepository.ClaimDue()", "repo mirror repository claim due"},
		{"HTTPServer2", "http serv 2"},
		{"getURLForID", "get url for id"},
		{"parseHTML5Doc", "pars html 5 doc"},
		{"userIDs", "user id"},
		{"APIs", "api"},
		{"sent", "send"},
		{"sender", "send"},
		{"notifications", "notif"},
		{"notify", "notif"},
		{"notified", "notif"},
		{"verification", "verif"},
		{"queries", "query"},
		{"queried", "query"},
		{"processes", "process"},
		{"processing", "process"},
		{"classes", "class"},
		{"statuses", "status"},
		{"focused", "focus"},
		{"passed", "pass"},
		{"missing", "miss"},
		{"addresses", "address"},
		{"files", "fil"},
		{"name", "nam"},
		{"named", "nam"},
		{"nodes", "nod"},
		{"sizes", "siz"},
		{"created", "creat"},
		{"create", "creat"},
		{"running", "run"},
		{"ran", "run"},
		{"kept", "keep"},
		{"built", "build"},
		{"drawn", "draw"},
		{"laid", "lay"},
		{"settings", "set"},
		{"mapping", "map"},
		{"tries", "try"},
		{"trying", "try"},
		{"retries", "retry"},
		{"retry", "retry"},
		{"größe", "größ"},
		// The other irregular verbs match their verb as it is matched itself.
		{"drew draw", "draw draw"},
		{"held hold", "hold hold"},
		{"wrote written write writes", "writ writ writ writ"},
		{"found find", "find find"},
		{"chose chosen choose", "choos choos choos"},
		{"tried", "try"},
		// Three letters stay, and only a longer word loses a doubled letter or a final e.
		{"ties use bus add see", "tie use bus add see"},
		// The three are counted before "if" or "y" is put back.
		{"dies flies unify", "die fli unify"},
		{"all fall pass", "all fall pass"},
		// Cuts between letters, digits and everything else.
		{"order_price-list.v2", "ord pric list v 2"},
		{"the shop's zebra", "the shop zebra"},
		// "s" ends a plural of capitals only where no letter follows it.
		{"IDsOf AsString", "i ds of as str"},
		{"ABCs ABCsd", "abc ab csd"},
		{"ÉtéChaud", "été chaud"},
		{"日本語のText", "日本語の text"},
		{"cafe\u0301Menu", "cafe\u0301 menu"},
		{"a\xffb", "a b"},
		{"() _ -- ...", ""},
	} {
		if got := strings.Join(wordsOf(tt.text), " "); got != tt.want {
			t.Errorf("wordsOf(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestEachWord_AsTyped(t *testing.T) {
	var got []string
	eachWord("Where's the HTTPServer's userIDs?", func(word string) { got = append(got, word) })
	want := []string{"Where", "s", "the", "HTTP", "Server", "s", "user", "ID", "s"}
	if !slices.Equal(got, want) {
		t.Errorf("eachWord() = %q, want %q", got, want)
	}
}
