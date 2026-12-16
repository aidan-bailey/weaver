package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

// logLine is one line of a GitHub job log at second sec of the test minute.
func logLine(sec int, text string) string {
	return fmt.Sprintf("2026-12-16T08:00:%02dZ %s", sec, text)
}

func at(sec int) time.Time {
	return time.Date(2026, 12, 16, 8, 0, sec, 0, time.UTC)
}

func TestLogExcerpt_FailedStepWindow(t *testing.T) {
	var lines []string
	for s := 1; s <= 9; s++ {
		lines = append(lines, logLine(s, fmt.Sprintf("line %d", s)))
	}
	got, truncated, err := LogExcerpt(strings.NewReader(strings.Join(lines, "\n")+"\n"), []StepWindow{{Start: at(4), End: at(6)}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "line 4\nline 5\nline 6\nline 7"; got != want {
		t.Errorf("excerpt = %q, want %q", got, want)
	}
	if truncated {
		t.Error("truncated = true")
	}
}

func TestLogExcerpt_MultipleWindowsAndContinuationLines(t *testing.T) {
	log := strings.Join([]string{
		logLine(1, "setup"),
		"2026-12-16T08:00:02.9876543Z first failure", // GitHub writes fractional seconds
		"  continuation of the first failure",
		logLine(10, "passing"),
		logLine(20, "second failure"),
		"\tits stack",
	}, "\n")
	windows := []StepWindow{{Start: at(2), End: at(2)}, {Start: at(20), End: at(20)}}
	got, _, err := LogExcerpt(strings.NewReader(log), windows)
	if err != nil {
		t.Fatal(err)
	}
	if want := "first failure\n  continuation of the first failure\nsecond failure\n\tits stack"; got != want {
		t.Errorf("excerpt = %q, want %q", got, want)
	}
}

func TestLogExcerpt_FallbackWithoutWindow(t *testing.T) {
	var lines []string
	for s := 1; s <= 5; s++ {
		lines = append(lines, logLine(s, fmt.Sprintf("line %d", s)))
	}
	log := strings.Join(lines, "\n")
	want := "line 1\nline 2\nline 3\nline 4\nline 5"
	for name, windows := range map[string][]StepWindow{
		"no window":           nil,
		"window with no line": {{Start: at(30), End: at(31)}},
	} {
		got, truncated, err := LogExcerpt(strings.NewReader(log), windows)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got != want || truncated {
			t.Errorf("%s: excerpt = %q truncated = %v, want %q false", name, got, truncated, want)
		}
	}
}

func TestLogExcerpt_Limits(t *testing.T) {
	t.Run("last 400 lines", func(t *testing.T) {
		var b strings.Builder
		for i := 0; i < 1000; i++ {
			b.WriteString(logLine(1, fmt.Sprintf("line %d", i)) + "\n")
		}
		got, truncated, err := LogExcerpt(strings.NewReader(b.String()), []StepWindow{{Start: at(0), End: at(2)}})
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(got, "\n")
		if len(lines) != CIExcerptMaxLines || lines[0] != "line 600" || lines[len(lines)-1] != "line 999" {
			t.Errorf("got %d lines, first %q, last %q", len(lines), lines[0], lines[len(lines)-1])
		}
		if !truncated {
			t.Error("truncated = false")
		}
	})
	t.Run("64 KiB cut at a line start", func(t *testing.T) {
		var b strings.Builder
		for i := 0; i < 200; i++ {
			b.WriteString(logLine(1, fmt.Sprintf("%03d", i)+strings.Repeat("x", 1021)) + "\n")
		}
		got, truncated, err := LogExcerpt(strings.NewReader(b.String()), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) > CIExcerptMaxBytes || len(got) < CIExcerptMaxBytes-2048 {
			t.Errorf("excerpt is %d bytes", len(got))
		}
		for _, l := range strings.Split(got, "\n") {
			if len(l) != 1024 {
				t.Fatalf("a line was cut: %d bytes", len(l))
			}
		}
		if !strings.HasSuffix(got, "199"+strings.Repeat("x", 1021)) {
			t.Error("the excerpt does not end at the last line")
		}
		if !truncated {
			t.Error("truncated = false")
		}
	})
}

func TestLogExcerpt_StripsANSIAndNUL(t *testing.T) {
	got, _, err := LogExcerpt(strings.NewReader(logLine(1, "\x1b[31mred\x1b[0m\x00")), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "red" {
		t.Errorf("excerpt = %q, want %q", got, "red")
	}
}

func TestLogExcerpt_CarriageReturnKeepsTheLastRedraw(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"a progress bar keeps its last redraw", logLine(1, "10%\r50%\r100%"), "100%"},
		{"the CR of a CRLF line ending is not a redraw", logLine(1, "done") + "\r\n" + logLine(2, "next") + "\r\n", "done\nnext"},
		{"a redraw before a CRLF ending", logLine(1, "10%\r100%") + "\r\n", "100%"},
		{"a CR at the end of the last line without LF ends the line", logLine(1, "last") + "\r", "last"},
		{"CRs that end a line are all line ending", logLine(1, "kept") + "\r\r\n", "kept"},
		{"the timestamp is not part of the redrawn text", logLine(1, "a\rb") + "\n" + logLine(2, "c"), "b\nc"},
		{"a leading CR keeps what follows it", logLine(1, "\rtext"), "text"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := LogExcerpt(strings.NewReader(tc.in), nil)
			if err != nil || got != tc.want {
				t.Errorf("excerpt = %q, err = %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestLogExcerpt_StripsOSCAndControlCharacters(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"OSC ended by BEL", "a\x1b]0;window title\x07b", "ab"},
		{"OSC ended by ESC backslash", "a\x1b]0;window title\x1b\\b", "ab"},
		{"an OSC 8 hyperlink keeps its visible text", "\x1b]8;;https://example.com\x07link\x1b]8;;\x07 after", "link after"},
		{"an OSC with no terminator runs to the end of the line", "keep\x1b]0;never ended", "keep"},
		{"CSI still goes", "\x1b[31mred\x1b[0m", "red"},
		{"a stray ESC goes", "a\x1bb", "ab"},
		{"BEL, backspace, form feed, vertical tab, SO and DEL go", "a\x07b\x08c\x0cd\x0be\x0ef\x7fg", "abcdefg"},
		{"C1 controls go, including NEL and the single-byte CSI", "a\u0080b\u0085c\u009bd\u009fe", "abcde"},
		{"a no-break space and accented text stay", "a\u00a0b caf\u00e9", "a\u00a0b caf\u00e9"},
		{"a tab stays", "a\tb", "a\tb"},
		{"NUL goes", "a\x00b", "ab"},
		// An escape sequence is one unit: a CR inside it neither ends it nor
		// counts as a redraw, so the escape's own text never survives the CR.
		{"a CR inside an OSC does not leak the OSC's text", "old\r\x1b]0;ti\rtle\x07visible", "visible"},
		{"a CR inside an OSC does not hide the text before it", "kept \x1b]0;ti\rtle\x07text", "kept text"},
		{"a redraw after an OSC", "\x1b]0;t\x07 10%\r100%", "100%"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := LogExcerpt(strings.NewReader(logLine(1, tc.in)), nil)
			if err != nil || got != tc.want {
				t.Errorf("excerpt = %q, err = %v, want %q", got, err, tc.want)
			}
		})
	}
}

// The ring drops lines by reslicing, so the backing array must not keep the
// dropped strings alive. The array is sized up front so that append never
// moves the lines and the test can look at the slots the window left behind.
func TestLineRing_ClearsDroppedSlots(t *testing.T) {
	const extra = 50
	q := lineRing{lines: make([]string, 0, CIExcerptMaxLines+extra)}
	backing := q.lines[:cap(q.lines)]
	for i := 0; i < CIExcerptMaxLines+extra; i++ {
		q.push(fmt.Sprintf("line %d", i), false)
	}
	if !q.dropped || len(q.lines) != CIExcerptMaxLines {
		t.Fatalf("dropped = %v, lines = %d", q.dropped, len(q.lines))
	}
	for i := 0; i < extra; i++ {
		if backing[i] != "" {
			t.Fatalf("slot %d of the backing array still holds %q", i, backing[i])
		}
	}
	if backing[extra] != fmt.Sprintf("line %d", extra) {
		t.Errorf("the first live slot holds %q", backing[extra])
	}
}

func TestLogExcerpt_OddInput(t *testing.T) {
	t.Run("no timestamps", func(t *testing.T) {
		got, _, err := LogExcerpt(strings.NewReader("alpha\nbeta\n"), []StepWindow{{Start: at(1), End: at(2)}})
		if err != nil || got != "alpha\nbeta" {
			t.Errorf("excerpt = %q, err = %v", got, err)
		}
	})
	t.Run("CRLF and a byte-order mark", func(t *testing.T) {
		got, _, err := LogExcerpt(strings.NewReader("\ufeff"+logLine(1, "one")+"\r\n"+logLine(2, "two")+"\r\n"), []StepWindow{{Start: at(1), End: at(2)}})
		if err != nil || got != "one\ntwo" {
			t.Errorf("excerpt = %q, err = %v", got, err)
		}
	})
	t.Run("one 200 KiB line", func(t *testing.T) {
		got, truncated, err := LogExcerpt(strings.NewReader(logLine(1, strings.Repeat("é", 100<<10))+"\n"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) > CIExcerptMaxBytes || len(got) < CIExcerptMaxBytes-4 || !utf8.ValidString(got) || !truncated {
			t.Errorf("len = %d valid = %v truncated = %v", len(got), utf8.ValidString(got), truncated)
		}
	})
	t.Run("empty input", func(t *testing.T) {
		got, truncated, err := LogExcerpt(strings.NewReader(""), nil)
		if got != "" || truncated || err != nil {
			t.Errorf("got %q, %v, %v", got, truncated, err)
		}
	})
	t.Run("a multi-byte rune at the byte limit", func(t *testing.T) {
		// 3-byte runes: the limit falls inside one whatever the offset.
		for pad := 0; pad < 3; pad++ {
			text := strings.Repeat("x", pad) + strings.Repeat("€", 40<<10)
			got, truncated, err := LogExcerpt(strings.NewReader(logLine(1, text)), nil)
			if err != nil || !utf8.ValidString(got) || len(got) > CIExcerptMaxBytes || !truncated {
				t.Errorf("pad %d: len = %d valid = %v truncated = %v err = %v", pad, len(got), utf8.ValidString(got), truncated, err)
			}
		}
	})
	t.Run("invalid UTF-8 in the log", func(t *testing.T) {
		got, _, err := LogExcerpt(strings.NewReader(logLine(1, "bad \xff\xfe bytes")), nil)
		if err != nil || !utf8.ValidString(got) {
			t.Errorf("excerpt = %q, err = %v", got, err)
		}
	})
}

// repeatReader yields n bytes of 'a' with a newline every 100 bytes.
type repeatReader struct{ n int }

func (r *repeatReader) Read(p []byte) (int, error) {
	if r.n <= 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.n)
	for i := range p[:n] {
		p[i] = 'a'
		if (r.n-i)%100 == 0 {
			p[i] = '\n'
		}
	}
	r.n -= n
	return n, nil
}

func TestLogExcerpt_TooLarge(t *testing.T) {
	if _, _, err := LogExcerpt(&repeatReader{n: CILogMaxBytes + 1}, nil); !errors.Is(err, ErrLogTooLarge) {
		t.Errorf("one byte over: err = %v, want ErrLogTooLarge", err)
	}
	if _, _, err := LogExcerpt(&repeatReader{n: CILogMaxBytes}, nil); err != nil {
		t.Errorf("exactly the limit: err = %v", err)
	}
}

func TestLogExcerpt_ReadError(t *testing.T) {
	boom := errors.New("connection reset")
	r := io.MultiReader(strings.NewReader(logLine(1, "x")+"\n"), &errReader{boom})
	if _, _, err := LogExcerpt(r, nil); !errors.Is(err, boom) {
		t.Errorf("err = %v, want the read error", err)
	}
}

type errReader struct{ err error }

func (r *errReader) Read([]byte) (int, error) { return 0, r.err }

// logServers starts an API server and a storage server. The API answers every
// log request with api; both record the headers of each request they get.
type logServers struct {
	api, storage *httptest.Server
	mu           sync.Mutex
	apiReqs      []*http.Request
	storageReqs  []*http.Request
}

func newLogServers(t *testing.T, api, storage http.HandlerFunc) *logServers {
	t.Helper()
	ls := &logServers{}
	ls.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ls.mu.Lock()
		ls.apiReqs = append(ls.apiReqs, r)
		ls.mu.Unlock()
		api(w, r)
	}))
	ls.storage = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ls.mu.Lock()
		ls.storageReqs = append(ls.storageReqs, r)
		ls.mu.Unlock()
		storage(w, r)
	}))
	t.Cleanup(ls.api.Close)
	t.Cleanup(ls.storage.Close)
	return ls
}

func (ls *logServers) client() *ActionsClient {
	return NewActionsClient(ls.api.URL, ls.api.Client(), ls.storage.Client())
}

func redirectTo(location string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	}
}

func readAll(t *testing.T, rc io.ReadCloser) string {
	t.Helper()
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("reading the log: %v", err)
	}
	return string(b)
}

func TestActionsClient_JobLog_FollowsOneRedirectWithoutCredential(t *testing.T) {
	var ls *logServers
	ls = newLogServers(t,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "55")
			w.Header().Set("X-RateLimit-Reset", "1800000000")
			redirectTo(ls.storage.URL+"/blob/log.txt?sig=abc")(w, r)
		},
		func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "the log body") },
	)
	rc, rate, err := ls.client().JobLog(context.Background(), testRepoURL, "tok", 77)
	if err != nil {
		t.Fatalf("JobLog: %v", err)
	}
	if got := readAll(t, rc); got != "the log body" {
		t.Errorf("body = %q", got)
	}
	if len(ls.apiReqs) != 1 || len(ls.storageReqs) != 1 {
		t.Fatalf("requests: api %d, storage %d", len(ls.apiReqs), len(ls.storageReqs))
	}
	api, storage := ls.apiReqs[0], ls.storageReqs[0]
	if api.URL.Path != "/repos/acme/api/actions/jobs/77/logs" || api.Header.Get("Authorization") != "Bearer tok" {
		t.Errorf("api request: %s, Authorization %q", api.URL.Path, api.Header.Get("Authorization"))
	}
	if got := storage.Header.Get("Authorization"); got != "" {
		t.Errorf("the storage request carried Authorization %q", got)
	}
	if storage.URL.Path != "/blob/log.txt" || storage.URL.Query().Get("sig") != "abc" {
		t.Errorf("storage URL = %s", storage.URL)
	}
	if !rate.Known || rate.Remaining != 55 {
		t.Errorf("rate = %+v", rate)
	}
}

func TestActionsClient_JobLog_SameHostRedirectStillDropsCredential(t *testing.T) {
	var ls *logServers
	ls = newLogServers(t,
		func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/elsewhere" {
				_, _ = io.WriteString(w, "same host body")
				return
			}
			redirectTo(ls.api.URL+"/elsewhere")(w, r)
		},
		func(w http.ResponseWriter, r *http.Request) { t.Error("the storage server was called") },
	)
	rc, _, err := ls.client().JobLog(context.Background(), testRepoURL, "tok", 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, rc); got != "same host body" {
		t.Errorf("body = %q", got)
	}
	if len(ls.apiReqs) != 2 {
		t.Fatalf("api requests = %d", len(ls.apiReqs))
	}
	if got := ls.apiReqs[1].Header.Get("Authorization"); got != "" {
		t.Errorf("the second request carried Authorization %q", got)
	}
}

func TestActionsClient_JobLog_RefusesSecondRedirect(t *testing.T) {
	var ls *logServers
	ls = newLogServers(t,
		func(w http.ResponseWriter, r *http.Request) { redirectTo(ls.storage.URL+"/a")(w, r) },
		redirectTo("https://elsewhere.example/b"),
	)
	rc, _, err := ls.client().JobLog(context.Background(), testRepoURL, "tok", 1)
	if err == nil {
		rc.Close()
		t.Fatal("a second redirect was followed")
	}
	if len(ls.storageReqs) != 1 {
		t.Errorf("storage requests = %d", len(ls.storageReqs))
	}
}

func TestActionsClient_JobLog_RefusesBadLocation(t *testing.T) {
	for _, loc := range []string{"file:///etc/passwd", "//host/x", "/relative/path", "relative", "", "ftp://host/x", "http://", "http://[::1"} {
		var ls *logServers
		ls = newLogServers(t, redirectTo(loc), func(w http.ResponseWriter, r *http.Request) {})
		rc, _, err := ls.client().JobLog(context.Background(), testRepoURL, "tok", 1)
		if err == nil {
			rc.Close()
			t.Errorf("Location %q: no error", loc)
		}
		if len(ls.apiReqs) != 1 || len(ls.storageReqs) != 0 {
			t.Errorf("Location %q: api %d requests, storage %d", loc, len(ls.apiReqs), len(ls.storageReqs))
		}
	}
}

func TestActionsClient_JobLog_Statuses(t *testing.T) {
	tests := []struct {
		status int
		header http.Header
		want   error
	}{
		{http.StatusNotFound, nil, vcs.ErrNotFound},
		{http.StatusGone, nil, vcs.ErrNotFound},
		{http.StatusForbidden, nil, vcs.ErrActionsForbidden},
		{http.StatusForbidden, http.Header{"X-Ratelimit-Remaining": {"0"}}, vcs.ErrRateLimited},
		{http.StatusTooManyRequests, nil, vcs.ErrRateLimited},
		{http.StatusUnauthorized, nil, vcs.ErrAuth},
	}
	for _, tc := range tests {
		ls := newLogServers(t, func(w http.ResponseWriter, r *http.Request) {
			for k, v := range tc.header {
				w.Header()[k] = v
			}
			w.WriteHeader(tc.status)
		}, func(w http.ResponseWriter, r *http.Request) {})
		rc, _, err := ls.client().JobLog(context.Background(), testRepoURL, "tok", 1)
		if err == nil {
			rc.Close()
		}
		if !errors.Is(err, tc.want) {
			t.Errorf("status %d: err = %v, want %v", tc.status, err, tc.want)
		}
	}

	t.Run("500 is a plain error", func(t *testing.T) {
		ls := newLogServers(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }, func(w http.ResponseWriter, r *http.Request) {})
		if _, _, err := ls.client().JobLog(context.Background(), testRepoURL, "tok", 1); err == nil || errors.Is(err, vcs.ErrNotFound) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("200 without a redirect returns the body", func(t *testing.T) {
		ls := newLogServers(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "inline log") }, func(w http.ResponseWriter, r *http.Request) {})
		rc, _, err := ls.client().JobLog(context.Background(), testRepoURL, "tok", 1)
		if err != nil {
			t.Fatal(err)
		}
		if got := readAll(t, rc); got != "inline log" {
			t.Errorf("body = %q", got)
		}
	})
	t.Run("the storage host's 404 and 410 are not found, others fail", func(t *testing.T) {
		for status, want := range map[int]error{404: vcs.ErrNotFound, 410: vcs.ErrNotFound, 503: nil} {
			var ls *logServers
			ls = newLogServers(t,
				func(w http.ResponseWriter, r *http.Request) { redirectTo(ls.storage.URL+"/x")(w, r) },
				func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
			rc, _, err := ls.client().JobLog(context.Background(), testRepoURL, "tok", 1)
			if err == nil {
				rc.Close()
				t.Fatalf("storage %d: no error", status)
			}
			if want != nil && !errors.Is(err, want) {
				t.Errorf("storage %d: err = %v, want %v", status, err, want)
			}
			// Not found marks the log gone for good, so a storage failure must
			// never read as one.
			if want == nil && errors.Is(err, vcs.ErrNotFound) {
				t.Errorf("storage %d: err = %v, must not be vcs.ErrNotFound", status, err)
			}
		}
	})
	t.Run("a bad repository URL", func(t *testing.T) {
		ls := newLogServers(t, func(w http.ResponseWriter, r *http.Request) {}, func(w http.ResponseWriter, r *http.Request) {})
		if _, _, err := ls.client().JobLog(context.Background(), "https://example.com/x", "tok", 1); err == nil {
			t.Error("no error")
		}
	})
}

func TestNewActionsClient_DefaultLogClient(t *testing.T) {
	c := NewActionsClient("https://api.example", nil, nil)
	if c.logClient == nil || c.logClient.Timeout != 60*time.Second {
		t.Errorf("logClient = %+v", c.logClient)
	}
}

// A failed storage request must not carry the signed URL into the error:
// net/http's *url.Error names the whole URL, query string and all.
func TestActionsClient_JobLog_StorageErrorHidesSignedURL(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	signed := dead.URL + "/blob/secret-path/log.txt?sig=abc123&se=2026"
	dead.Close() // nothing listens there now: the storage request fails in transport
	ls := newLogServers(t, redirectTo(signed), func(http.ResponseWriter, *http.Request) {})
	_, _, err := ls.client().JobLog(context.Background(), testRepoURL, "tok", 1)
	if err == nil {
		t.Fatal("JobLog succeeded against a closed storage host")
	}
	for _, leak := range []string{"sig=", "abc123", "/blob/secret-path", "secret-path"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("error %q holds %q of the signed URL", err, leak)
		}
	}
	if !strings.Contains(err.Error(), "downloading job log") {
		t.Errorf("error %q lacks its context", err)
	}
}

// GitHub answers the logs endpoint with a redirect, but a 200 inline is
// served too; its body is read past the JSON client's fixed timeout, bounded
// by the log download's own deadline instead.
func TestActionsClient_JobLog_InlineBodyOutlivesTheJSONClientTimeout(t *testing.T) {
	const jsonTimeout = 150 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(3 * jsonTimeout) // the body arrives after the JSON client's timeout
		_, _ = io.WriteString(w, "the late log body")
	}))
	t.Cleanup(srv.Close)
	jsonClient := &http.Client{Transport: srv.Client().Transport, Timeout: jsonTimeout}
	c := NewActionsClient(srv.URL, jsonClient, srv.Client())
	rc, _, err := c.JobLog(context.Background(), testRepoURL, "tok", 1)
	if err != nil {
		t.Fatalf("JobLog: %v", err)
	}
	if got := readAll(t, rc); got != "the late log body" {
		t.Errorf("body = %q", got)
	}
	if jsonClient.Timeout != jsonTimeout {
		t.Errorf("JobLog changed the JSON client's timeout to %v", jsonClient.Timeout)
	}
}
