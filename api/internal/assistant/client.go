package assistant

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	clientTimeout = 10 * time.Second
	// interruptTimeout outlasts the runner's own waits, 20 s at worst.
	interruptTimeout = 30 * time.Second
	maxBody          = 1 << 20
)

var (
	// ErrRunnerUnreachable is a dial failure, a timeout or a 5xx.
	ErrRunnerUnreachable = errors.New("the assistant runner is unreachable")
	// ErrRunnerUnauthorized is the runner refusing the token.
	ErrRunnerUnauthorized = errors.New("the assistant runner refused the token")
	// ErrTurnInFlight is a turn sent before the previous one finished.
	ErrTurnInFlight = errors.New("a turn is already in flight")
	// ErrKeyRequired is a turn that needs a Weaver key to start a process.
	ErrKeyRequired = errors.New("a weaver key is required to start the conversation")
	// ErrAPIKeyMissing is a turn that would start a process in key mode on a
	// runner with no API key.
	ErrAPIKeyMissing = errors.New("the assistant is set to use an API key but the runner has none")
	// ErrUnknownToolSet is a turn naming a tool set the runner does not run.
	ErrUnknownToolSet = errors.New("the assistant runner does not know that tool set")
	// ErrNoConversation is a conversation the runner has nothing for.
	ErrNoConversation = errors.New("the runner has no such conversation")
	// ErrApprovalGone is an answer to an approval that is no longer pending.
	ErrApprovalGone = errors.New("the approval is no longer pending")
	// ErrSteerUnsupported is an interrupt to a runner that is older than the route.
	ErrSteerUnsupported = errors.New("the assistant runner is too old to stop a turn")
)

// Client is the Weaver API's client for the assistant runner.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
	stream  *http.Client
	// interrupts waits longer than http: the runner answers once the turn has stopped.
	interrupts *http.Client
}

// NewClient returns a Client for the runner at baseURL.
func NewClient(baseURL, token string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		http:       &http.Client{Timeout: clientTimeout},
		stream:     &http.Client{},
		interrupts: &http.Client{Timeout: interruptTimeout},
	}
}

func convPath(conv uuid.UUID, rest string) string {
	return "/v1/conversations/" + conv.String() + rest
}

func (c *Client) request(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encoding runner request: %w", err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, r)
	if err != nil {
		return nil, fmt.Errorf("building runner request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

// answerError is a 4xx answer no sentinel stands for. code is the runner's
// error code, empty when the body is not the runner's JSON.
type answerError struct {
	status int
	code   string
}

func (e *answerError) Error() string {
	return fmt.Sprintf("the assistant runner answered %d %q", e.status, e.code)
}

// IsRefusal reports whether err is the runner's refusal of a request that the
// same request would get again: a 4xx no sentinel stands for, unless it asks the
// caller to try later.
func IsRefusal(err error) bool {
	var ae *answerError
	if !errors.As(err, &ae) {
		return false
	}
	switch ae.status {
	case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
		return false
	}
	return ae.status >= 400
}

// refusalCodes are the runner's error codes a sentinel stands for.
var refusalCodes = map[string]error{
	"turn_in_flight":  ErrTurnInFlight,
	"key_required":    ErrKeyRequired,
	"api_key_missing": ErrAPIKeyMissing,
	"unknown_toolset": ErrUnknownToolSet,
	"no_conversation": ErrNoConversation,
	"approval_gone":   ErrApprovalGone,
}

// Answered reports whether err is the runner's own answer that it did not do
// what was asked: any 4xx. After every other error the request may have been
// carried out, or still be on its way.
func Answered(err error) bool {
	var ae *answerError
	if errors.As(err, &ae) || errors.Is(err, ErrRunnerUnauthorized) {
		return true
	}
	for _, refusal := range refusalCodes {
		if errors.Is(err, refusal) {
			return true
		}
	}
	return false
}

// statusError maps a non-2xx response to a sentinel, or an answerError.
func statusError(resp *http.Response) error {
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrRunnerUnauthorized
	}
	if resp.StatusCode >= 500 {
		return fmt.Errorf("%w: status %d", ErrRunnerUnreachable, resp.StatusCode)
	}
	var e struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&e)
	if refusal := refusalCodes[e.Error]; refusal != nil {
		return refusal
	}
	return &answerError{resp.StatusCode, e.Error}
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	return c.doWith(ctx, c.http, method, path, body, out)
}

func (c *Client) doWith(ctx context.Context, hc *http.Client, method, path string, body, out any) error {
	req, err := c.request(ctx, method, path, body)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRunnerUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return statusError(resp)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return fmt.Errorf("decoding runner response: %w", err)
	}
	return nil
}

// Status reports Claude Code's state in the runner's container.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var st Status
	err := c.do(ctx, http.MethodGet, "/v1/status", nil, &st)
	return st, err
}

// Live lists the runner's live conversations and its epoch.
func (c *Client) Live(ctx context.Context) (LiveList, error) {
	var l LiveList
	err := c.do(ctx, http.MethodGet, "/v1/conversations", nil, &l)
	return l, err
}

// SendTurn sends one user turn and returns the runner's epoch and where the
// turn's events start.
func (c *Client) SendTurn(ctx context.Context, conv uuid.UUID, req TurnRequest) (TurnAccepted, error) {
	var acc TurnAccepted
	err := c.do(ctx, http.MethodPost, convPath(conv, "/turns"), req, &acc)
	return acc, err
}

// Line asks what became of one line of the conversation, whichever process it
// was given to.
func (c *Client) Line(ctx context.Context, conv, line uuid.UUID) (LineAnswer, error) {
	var ans LineAnswer
	err := c.do(ctx, http.MethodGet, convPath(conv, "/lines/"+line.String()), nil, &ans)
	return ans, err
}

// Answer answers one pending approval.
func (c *Client) Answer(ctx context.Context, conv uuid.UUID, approvalID string, a ApprovalAnswer) error {
	return c.do(ctx, http.MethodPost, convPath(conv, "/approvals/"+approvalID), a, nil)
}

// Interrupt stops the conversation's running turn and keeps its process; with
// cancelQueued it also drops the lines still waiting for a turn. It returns once
// the turn has ended. A runner older than the route is ErrSteerUnsupported.
func (c *Client) Interrupt(ctx context.Context, conv uuid.UUID, cancelQueued bool) (InterruptResult, error) {
	var res InterruptResult
	err := c.doWith(ctx, c.interrupts, http.MethodPost, convPath(conv, "/interrupt"), InterruptRequest{CancelQueued: cancelQueued}, &res)
	var ae *answerError
	if errors.As(err, &ae) && ae.code == "" && (ae.status == http.StatusNotFound || ae.status == http.StatusMethodNotAllowed) {
		return InterruptResult{}, fmt.Errorf("%w: %v", ErrSteerUnsupported, err)
	}
	return res, err
}

// Stop ends the conversation's claude process; stopping none is not an error.
func (c *Client) Stop(ctx context.Context, conv uuid.UUID) error {
	return c.do(ctx, http.MethodDelete, convPath(conv, ""), nil, nil)
}

// Events streams the conversation's events after `after` to fn. It returns nil when
// the runner ends the stream, fn's error when fn fails, and ctx's error when
// ctx ends.
func (c *Client) Events(ctx context.Context, conv uuid.UUID, after int64, fn func(Event) error) error {
	req, err := c.request(ctx, http.MethodGet, convPath(conv, "/events?after="+strconv.FormatInt(after, 10)), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.stream.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("streaming runner events: %w", ctx.Err())
		}
		return fmt.Errorf("%w: %v", ErrRunnerUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var data strings.Builder
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if data.Len() == 0 {
				continue
			}
			var ev Event
			if err := json.Unmarshal([]byte(data.String()), &ev); err != nil {
				return fmt.Errorf("decoding runner event: %w", err)
			}
			data.Reset()
			if err := fn(ev); err != nil {
				return err
			}
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if ctx.Err() != nil {
		return fmt.Errorf("streaming runner events: %w", ctx.Err())
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("%w: %v", ErrRunnerUnreachable, err)
	}
	return nil
}
