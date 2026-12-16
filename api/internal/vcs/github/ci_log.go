package github

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

const (
	// CILogMaxBytes is the most of a job log Weaver reads. A log that goes on
	// past it is not stored, since an excerpt cut there would not be the end.
	CILogMaxBytes = 32 << 20
	// CIExcerptMaxLines and CIExcerptMaxBytes bound the excerpt of a log.
	CIExcerptMaxLines = 400
	CIExcerptMaxBytes = 64 << 10

	// lineReadCap bounds what is held of one log line: the excerpt limit plus
	// room for the timestamp and escape sequences that are stripped from it.
	lineReadCap = CIExcerptMaxBytes + 256
)

// ErrLogTooLarge is what LogExcerpt returns for a log longer than CILogMaxBytes.
var ErrLogTooLarge = errors.New("job log is larger than the limit")

// noRedirects makes a client return a redirect instead of following it.
func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// cancelOnClose cancels the context of a request when its body is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// JobLog downloads one job's log. GitHub answers with a redirect to a storage
// host; the redirect is followed once, by a new request that carries no
// credential (not even to the same host), and a second redirect is an error.
// 404 and 410 are vcs.ErrNotFound. The caller closes the body.
func (c *ActionsClient) JobLog(ctx context.Context, repoURL, token string, jobID int64) (io.ReadCloser, RateInfo, error) {
	owner, repo, err := ownerRepo(repoURL)
	if err != nil {
		return nil, RateInfo{}, err
	}
	endpoint := fmt.Sprintf("%s/repos/%s/%s/actions/jobs/%d/logs", c.baseURL, url.PathEscape(owner), url.PathEscape(repo), jobID)

	ctx1, cancel1 := context.WithTimeout(ctx, logTimeout)
	req, err := c.newRequest(ctx1, endpoint, token)
	if err != nil {
		cancel1()
		return nil, RateInfo{}, err
	}
	// A copy without the JSON client's fixed Timeout: GitHub may answer 200
	// with the log inline, and that Timeout would cut the body while it is
	// read. ctx1 (logTimeout) bounds the request and the read instead.
	api := *c.client
	api.CheckRedirect = noRedirects
	api.Timeout = 0
	resp, err := api.Do(req)
	if err != nil {
		cancel1()
		return nil, RateInfo{}, fmt.Errorf("calling github: %w", err)
	}
	rate := rateOf(resp.Header)

	if !isRedirect(resp.StatusCode) {
		if err := c.statusError(resp); err != nil {
			resp.Body.Close()
			cancel1()
			return nil, RateInfo{}, err
		}
		return cancelOnClose{resp.Body, cancel1}, rate, nil
	}
	location := resp.Header.Get("Location")
	resp.Body.Close()
	cancel1()

	target, err := storageURL(location)
	if err != nil {
		return nil, RateInfo{}, err
	}
	// A new request built from the Location alone: it has nothing of the
	// first one's headers, so the credential cannot travel with it.
	ctx2, cancel2 := context.WithTimeout(ctx, logTimeout)
	req2, err := http.NewRequestWithContext(ctx2, http.MethodGet, target, nil)
	if err != nil {
		cancel2()
		return nil, RateInfo{}, fmt.Errorf("building log request: %w", err)
	}
	req2.Header.Set("User-Agent", "Weaver")
	storage := *c.logClient
	storage.CheckRedirect = noRedirects
	resp2, err := storage.Do(req2)
	if err != nil {
		cancel2()
		// net/http's *url.Error names the URL, and the signed URL's query
		// string is a credential to the log: keep only its inner error.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, RateInfo{}, fmt.Errorf("downloading job log from storage: %w", err)
	}
	switch {
	case resp2.StatusCode == http.StatusOK:
		return cancelOnClose{resp2.Body, cancel2}, rate, nil
	case isRedirect(resp2.StatusCode):
		err = errors.New("job log storage redirected again")
	case resp2.StatusCode == http.StatusNotFound, resp2.StatusCode == http.StatusGone:
		err = vcs.ErrNotFound
	default:
		err = fmt.Errorf("job log storage returned status %d", resp2.StatusCode)
	}
	resp2.Body.Close()
	cancel2()
	return nil, RateInfo{}, err
}

func isRedirect(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// storageURL accepts only an absolute http or https URL with a host.
func storageURL(location string) (string, error) {
	u, err := url.Parse(location)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("job log redirect is not an absolute http(s) URL")
	}
	return u.String(), nil
}

// StepWindow is the time a failed step ran, from its start to its end.
type StepWindow struct {
	Start, End time.Time
}

var (
	// ansiEscape matches a CSI sequence; a stray ESC byte is removed separately.
	ansiEscape = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	// oscSequence matches a whole OSC sequence (a window title, a hyperlink):
	// ESC ] up to BEL or ESC \, or to the end of the line when it has no
	// terminator, as a terminal reads it.
	oscSequence = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\|$)`)
)

// LogExcerpt reads a whole job log and returns the last lines of the failed
// steps: the lines whose timestamp falls in a window (the window's end plus
// one second), or, when there is no window or no line falls in one, the last
// lines of the whole log. Timestamps, escape sequences (CSI and OSC), control
// characters other than tab and, from a line that a progress bar redrew, all
// but the text after its last carriage return are removed. The result is at
// most CIExcerptMaxLines lines and CIExcerptMaxBytes bytes, cut at a line
// start; truncated says a line was dropped or cut for that. It reads at most
// CILogMaxBytes and returns ErrLogTooLarge when the log goes on past that.
func LogExcerpt(r io.Reader, failed []StepWindow) (excerpt string, truncated bool, err error) {
	counter := &countingReader{r: io.LimitReader(r, CILogMaxBytes+1)}
	br := bufio.NewReaderSize(counter, 64<<10)

	var inWindow, all lineRing
	var current time.Time
	haveStamp := false
	first := true
	for {
		raw, cut, readErr := readLine(br)
		if readErr != nil && readErr != io.EOF {
			return "", false, readErr
		}
		if readErr == io.EOF && len(raw) == 0 && !cut {
			break
		}
		if counter.n > CILogMaxBytes {
			return "", false, ErrLogTooLarge
		}
		if first {
			raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
			first = false
		}
		line := string(raw)
		if ts, rest, ok := splitTimestamp(line); ok {
			current, haveStamp, line = ts, true, rest
		}
		line = cleanLine(line)

		all.push(line, cut)
		if haveStamp && inAnyWindow(current, failed) {
			inWindow.push(line, cut)
		}
		if readErr == io.EOF {
			break
		}
	}
	if counter.n > CILogMaxBytes {
		return "", false, ErrLogTooLarge
	}
	if len(inWindow.lines) > 0 {
		return inWindow.text(), inWindow.dropped, nil
	}
	return all.text(), all.dropped, nil
}

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// readLine reads one line without its line ending. It holds at most
// lineReadCap bytes of it and reports cut when the line was longer; the rest
// of the line is read and dropped. At the end of the input it returns the last
// line (possibly empty) with io.EOF.
func readLine(br *bufio.Reader) (line []byte, cut bool, err error) {
	for {
		chunk, rerr := br.ReadSlice('\n')
		if room := lineReadCap - len(line); len(chunk) > room {
			chunk, cut = chunk[:max(room, 0)], true
		}
		line = append(line, chunk...)
		if rerr == bufio.ErrBufferFull {
			continue
		}
		line = bytes.TrimSuffix(line, []byte("\n"))
		line = bytes.TrimSuffix(line, []byte("\r"))
		return line, cut, rerr
	}
}

// cleanLine reduces the text of a log line to what a person reads in it. The
// escape sequences go first and whole, then the carriage returns: a CR inside
// an OSC sequence belongs to the sequence, so it neither ends it nor counts as
// a redraw, and the sequence's text never survives into what follows the CR.
// Control characters other than tab (C0, DEL and C1) go last, once, so that a
// terminator such as BEL is still there for the sequence that it ends.
func cleanLine(line string) string {
	line = oscSequence.ReplaceAllString(line, "")
	line = ansiEscape.ReplaceAllString(line, "")
	line = strings.ReplaceAll(line, "\x1b", "")
	line = afterLastCR(line)
	line = strings.ToValidUTF8(line, "�")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' {
			return -1
		}
		return r
	}, line)
}

// afterLastCR returns what a terminal would show of the line once its
// carriage returns ran: the text after the last CR, which is how a progress bar
// redraws itself. CRs at the end of the line are its line ending, not a redraw.
func afterLastCR(line string) string {
	line = strings.TrimRight(line, "\r")
	if i := strings.LastIndexByte(line, '\r'); i >= 0 {
		return line[i+1:]
	}
	return line
}

// splitTimestamp splits "2026-12-16T08:00:01.1234567Z text" into the time and
// the text.
func splitTimestamp(line string) (time.Time, string, bool) {
	field, rest, _ := strings.Cut(line, " ")
	if len(field) < len("2006-01-02T15:04:05Z") {
		return time.Time{}, "", false
	}
	ts, err := time.Parse(time.RFC3339Nano, field)
	if err != nil {
		return time.Time{}, "", false
	}
	return ts, rest, true
}

func inAnyWindow(t time.Time, windows []StepWindow) bool {
	for _, w := range windows {
		if !t.Before(w.Start) && !t.After(w.End.Add(time.Second)) {
			return true
		}
	}
	return false
}

// lineRing keeps the last lines pushed, within the excerpt's line and byte
// limits, so that memory stays bounded however long the log is.
type lineRing struct {
	lines   []string
	bytes   int // each line counts its length plus one for the newline
	dropped bool
}

func (q *lineRing) push(line string, cut bool) {
	if len(line) > CIExcerptMaxBytes-1 {
		line = cutAtRune(line, CIExcerptMaxBytes-1)
		cut = true
	}
	if cut {
		q.dropped = true
	}
	q.lines = append(q.lines, line)
	q.bytes += len(line) + 1
	drop := 0
	for len(q.lines)-drop > CIExcerptMaxLines || q.bytes > CIExcerptMaxBytes {
		q.bytes -= len(q.lines[drop]) + 1
		drop++
		q.dropped = true
	}
	// The dropped slots are cleared before reslicing: the backing array would
	// otherwise keep every evicted string alive until append moves the lines.
	clear(q.lines[:drop])
	q.lines = q.lines[drop:]
}

func (q *lineRing) text() string { return strings.Join(q.lines, "\n") }

// cutAtRune returns the longest prefix of s of at most n bytes that ends at a
// rune boundary.
func cutAtRune(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
