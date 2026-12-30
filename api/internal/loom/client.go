// Package loom is Weaver's client for loom's integration API: the
// bearer-token listener a loom daemon on the same machine serves (spec
// docs/superpowers/specs/2026-11-30-loom-integration-design.md, section 1).
// Relayed bodies stay raw JSON, so Weaver never reshapes loom's types.
package loom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	// DefaultTimeout bounds every call but Create.
	DefaultTimeout = 15 * time.Second
	// CreateTimeout bounds Create, which loom answers once the session runs.
	CreateTimeout = 60 * time.Second
	// ArchiveTimeout bounds ChatsArchive, which loom answers once the zip is
	// built and which Weaver then streams through.
	ArchiveTimeout = 10 * time.Minute
	// LandTimeout bounds Land. Loom answers a token 503 once a land has run
	// 30 s and carries on, so this outlasts that answer.
	LandTimeout = 45 * time.Second
	// PushTimeout bounds Push. Loom answers a token 503 once a push has run
	// 30 s and carries on, so this outlasts that answer.
	PushTimeout = 45 * time.Second
	// OriginTimeout bounds EnsureWorkspace and SetWorkspaceOrigin. Loom answers
	// a token 503 once either has run 30 s and carries on, so this outlasts
	// that answer.
	OriginTimeout = 45 * time.Second
	// InterruptTimeout bounds Interrupt. Loom answers a token 503 once an
	// interrupt has run 30 s, so this outlasts that answer.
	InterruptTimeout = 45 * time.Second
	// maxBody caps a response read from loom.
	maxBody = 8 << 20
)

var (
	// ErrUnreachable is a dial failure, a timeout or a 5xx from loom.
	ErrUnreachable = errors.New("loom is unreachable")
	// ErrNotSent is an ErrUnreachable that provably sent nothing: no connection
	// to loom was obtained, on any attempt, so the request never left Weaver.
	// A timeout, a dropped connection or a 5xx may follow a request loom
	// already received, and is plain ErrUnreachable.
	ErrNotSent = fmt.Errorf("%w: no connection was opened", ErrUnreachable)
	// ErrLookupUnsupported is loom answering 404 or 405 to FindSessions: it is
	// too old to serve the session lookup.
	ErrLookupUnsupported = errors.New("loom cannot look sessions up")
	// ErrUnauthorized is loom refusing the integration token (401).
	ErrUnauthorized = errors.New("loom refused the integration token")
	// ErrNotFound is loom answering 404: it has no such session.
	ErrNotFound = errors.New("loom has no such session")
	// ErrNotFinished is loom answering 503 to Pause or Kill: it did not
	// finish the work in time, and the call may be retried.
	ErrNotFinished = errors.New("loom did not finish the request in time")
	// ErrArchiveBusy is loom answering 504 to ChatsArchive: it is still
	// building the archive, and the call may be retried.
	ErrArchiveBusy = errors.New("loom is still building the chat archive")
	// ErrInvalidBody is a 2xx answer whose body isn't valid JSON, such as one
	// cut at maxBody.
	ErrInvalidBody = errors.New("loom's answer could not be read")
	// ErrWorkspaceSetupUnsupported is loom answering 404 or 405 to either
	// workspace route: it predates them.
	ErrWorkspaceSetupUnsupported = errors.New("loom cannot set up workspaces for Weaver")
)

// The kinds of a workspace's origin, the states of a repository's workspace
// set-up, and the targets SetWorkspaceOrigin moves a workspace's origin to,
// as loom names them.
const (
	OriginWeaver, OriginOther, OriginNone, OriginUnknown = "weaver", "other", "none", "unknown"
	SetupReady, SetupCloning, SetupFailed                = "ready", "cloning", "failed"
	TargetWeaver, TargetGitHub                           = "weaver", "github"
)

// RejectedError is loom answering 400 or 409; Message is loom's error text.
type RejectedError struct {
	Status  int
	Message string
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("loom rejected the request (%d): %s", e.Status, e.Message)
}

// Workspace is a loom workspace, as GET /workspaces lists it.
type Workspace struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// Origin is where the workspace's clone came from; nil from a loom that
	// predates it.
	Origin *WorkspaceOrigin `json:"origin"`
}

// WorkspaceOrigin is what a workspace's origin remote is. Kind is one of
// OriginWeaver, OriginOther, OriginNone and OriginUnknown; RepositoryID names
// the Weaver repository of a OriginWeaver origin.
type WorkspaceOrigin struct {
	Kind         string `json:"kind"`
	RepositoryID string `json:"repository_id"`
}

// WorkspaceSetup is loom's answer to EnsureWorkspace. State is one of
// SetupReady, SetupCloning and SetupFailed; Workspace and Origin name the
// workspace once there is one, and Error says why a SetupFailed failed.
type WorkspaceSetup struct {
	State     string           `json:"state"`
	Workspace string           `json:"workspace"`
	Origin    *WorkspaceOrigin `json:"origin"`
	Error     string           `json:"error"`
}

// OriginMove is loom's answer to SetWorkspaceOrigin: the origin the workspace
// has now, and a Warning for a move that went through with a caveat.
type OriginMove struct {
	Origin  WorkspaceOrigin `json:"origin"`
	Warning string          `json:"warning"`
}

// MCPServer is one entry of a create request's mcp_servers.
type MCPServer struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// CreateRequest is POST /sessions' body. An empty Account, Model, Effort or
// PermissionMode is left out, so loom launches the session with the
// workspace's setting. Branch names an existing branch, local or on origin, for
// the session to start on; empty, loom cuts a new one. Loom refuses a branch
// it can't use (400, 409 or 502) rather than cut a new one.
type CreateRequest struct {
	Workspace      string               `json:"workspace"`
	Title          string               `json:"title"`
	Prompt         string               `json:"prompt"`
	Account        string               `json:"account,omitempty"`
	Model          string               `json:"model,omitempty"`
	Effort         string               `json:"effort,omitempty"`
	PermissionMode string               `json:"permission_mode,omitempty"`
	Branch         string               `json:"branch,omitempty"`
	MCPServers     map[string]MCPServer `json:"mcp_servers,omitempty"`
}

// UsageWindow is one plan window: the share used, 0 to 100, and when it
// resets as an RFC 3339 time, "" when loom gave none.
type UsageWindow struct {
	Pct      float64 `json:"pct"`
	ResetsAt string  `json:"resets_at"`
}

// AccountUsage is one account's plan usage. A window loom did not report is
// nil; At is when the sample was taken, as an RFC 3339 time.
type AccountUsage struct {
	Account  string       `json:"account"`
	Plan     string       `json:"plan"`
	FiveHour *UsageWindow `json:"five_hour"`
	SevenDay *UsageWindow `json:"seven_day"`
	At       string       `json:"at"`
}

// LaunchDefaults is the part of GET /launch-defaults the Start dialog's
// pickers read: the workspace's default account and the accounts it may run
// on (none for a program other than Claude), its default model and effort and
// the values loom offers for each, every account's plan usage, and the age in
// seconds past which a usage sample is stale.
type LaunchDefaults struct {
	Account          string         `json:"account"`
	Accounts         []string       `json:"accounts"`
	Model            string         `json:"model"`
	Models           []string       `json:"models"`
	Effort           string         `json:"effort"`
	Efforts          []string       `json:"efforts"`
	Usage            []AccountUsage `json:"usage"`
	UsageStaleAfterS int            `json:"usage_stale_after_s"`
}

// SessionState is what Weaver stores of loom's Session object. Whereabouts
// holds what loom knows of where the session's work went; a fact loom does not
// know (no head, parity unknown, no pull request) is left zero or nil, so a
// caller can tell "unknown" from a real value.
type SessionState struct {
	Status     string
	Group      string
	Verdict    string
	WaitReason string
	// Since is when loom last changed the session's status, as loom wrote it.
	Since string
	// Label is loom's own word for the session's status ("Asks you", "Working"), as loom
	// wrote it; "" when an older loom sends none.
	Label string
	// LiveJobs counts the session's jobs that are held, queued or running.
	LiveJobs int
	// Usage is the session's usage block; nil when loom sent none or an
	// unreadable one.
	Usage *model.LoomSessionUsage
	// Branch is the session's git branch; "" when loom sent none.
	Branch      string
	Whereabouts model.LoomWhereaboutsRead
}

// ChatConversation is one conversation transcript of a session's chat index.
type ChatConversation struct {
	ID         string `json:"id"`
	Entrypoint string `json:"entrypoint"`
	Current    bool   `json:"current"`
	Started    string `json:"started"`
	Updated    string `json:"updated"`
	Bytes      int64  `json:"bytes"`
}

// ChatAgent is one subagent or teammate transcript of a session's chat index.
type ChatAgent struct {
	ID           string `json:"id"`
	Conversation string `json:"conversation"`
	Type         string `json:"type"`
	Description  string `json:"description"`
	Teammate     bool   `json:"teammate"`
	State        string `json:"state"`
	Started      string `json:"started"`
	Missing      bool   `json:"missing"`
	Bytes        int64  `json:"bytes"`
}

// Chats is GET /sessions/{id}/chats: every transcript of the session.
type Chats struct {
	Conversations []ChatConversation `json:"conversations"`
	Agents        []ChatAgent        `json:"agents"`
}

// ChatPage is one page of a transcript's turns; Earlier is the cursor for the
// next older page, nil on the first.
type ChatPage struct {
	Turns   []json.RawMessage `json:"turns"`
	Earlier *int64            `json:"earlier"`
}

// Client calls one loom integration listener.
type Client struct {
	baseURL       string
	token         string
	http          *http.Client
	createHTTP    *http.Client
	landHTTP      *http.Client
	pushHTTP      *http.Client
	originHTTP    *http.Client
	interruptHTTP *http.Client
	// streamHTTP has no overall timeout, so the integration stream can stay
	// open; Stream's watchdog ends a silent one after streamIdle.
	streamHTTP *http.Client
	streamIdle time.Duration
}

// New returns a Client for the listener at baseURL, authenticating with token.
func New(baseURL, token string) *Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = StreamHeaderTimeout
	return &Client{
		baseURL:       strings.TrimRight(baseURL, "/"),
		token:         token,
		http:          &http.Client{Timeout: DefaultTimeout},
		createHTTP:    &http.Client{Timeout: CreateTimeout},
		landHTTP:      &http.Client{Timeout: LandTimeout},
		pushHTTP:      &http.Client{Timeout: PushTimeout},
		originHTTP:    &http.Client{Timeout: OriginTimeout},
		interruptHTTP: &http.Client{Timeout: InterruptTimeout},
		streamHTTP:    &http.Client{Transport: t},
		streamIdle:    StreamIdleTimeout,
	}
}

// Workspaces lists loom's registered workspaces.
func (c *Client) Workspaces(ctx context.Context) ([]Workspace, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, "/workspaces", nil, nil)
	if err != nil {
		return nil, err
	}
	var ws []Workspace
	if err := json.Unmarshal(data, &ws); err != nil {
		return nil, fmt.Errorf("decoding loom workspaces: %w", err)
	}
	return ws, nil
}

// LaunchDefaults returns the accounts, models and efforts, the defaults among
// them, and the plan usage loom would launch a session of workspace (a
// registered name) with. A loom too old to serve the route on the integration
// listener answers 404 (ErrNotFound).
func (c *Client) LaunchDefaults(ctx context.Context, workspace string) (LaunchDefaults, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, "/launch-defaults", url.Values{"workspace": {workspace}}, nil)
	if err != nil {
		return LaunchDefaults{}, err
	}
	var out LaunchDefaults
	if err := json.Unmarshal(data, &out); err != nil {
		return LaunchDefaults{}, fmt.Errorf("decoding loom launch defaults: %w", err)
	}
	if out.Accounts == nil {
		out.Accounts = []string{}
	}
	if out.Models == nil {
		out.Models = []string{}
	}
	if out.Efforts == nil {
		out.Efforts = []string{}
	}
	if out.Usage == nil {
		out.Usage = []AccountUsage{}
	}
	return out, nil
}

// Create starts a session and returns its loom ID.
func (c *Client) Create(ctx context.Context, req CreateRequest) (int64, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return 0, fmt.Errorf("encoding loom create request: %w", err)
	}
	data, err := c.do(ctx, c.createHTTP, http.MethodPost, "/sessions", nil, body)
	if err != nil {
		return 0, err
	}
	var out struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return 0, fmt.Errorf("decoding loom create response: %w", err)
	}
	if out.ID == 0 {
		return 0, errors.New("loom created a session but answered no id")
	}
	return out.ID, nil
}

// FoundSession is one session of loom's lookup: its ID and when loom created it.
type FoundSession struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
}

// FindSessions lists the sessions of workspace (a registered name) titled
// exactly title, never nil. A loom too old to serve the lookup answers 404 or
// 405, which is ErrLookupUnsupported (and not ErrNotFound) for this call only.
func (c *Client) FindSessions(ctx context.Context, workspace, title string) ([]FoundSession, error) {
	q := url.Values{"workspace": {workspace}, "title": {title}}
	data, err := c.do(ctx, c.http, http.MethodGet, "/sessions", q, nil, lookupUnsupportedOn404or405)
	if err != nil {
		return nil, err
	}
	var out []FoundSession
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decoding loom session lookup: %w", err)
	}
	if out == nil {
		out = []FoundSession{}
	}
	return out, nil
}

// Session returns loom's Session object unchanged, and the fields Weaver stores.
func (c *Client) Session(ctx context.Context, id int64) (json.RawMessage, SessionState, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, ""), nil, nil)
	if err != nil {
		return nil, SessionState{}, err
	}
	_, state, err := decodeSessionState(ctx, data)
	if err != nil {
		return nil, SessionState{}, err
	}
	return json.RawMessage(data), state, nil
}

// decodeSessionState reads loom's Session object: its ID and the fields Weaver
// stores. The stream's snapshot and session events carry the same object.
func decodeSessionState(ctx context.Context, data []byte) (int64, SessionState, error) {
	var s struct {
		ID      int64  `json:"id"`
		Status  string `json:"status"`
		Group   string `json:"group"`
		Verdict string `json:"verdict"`
		Since   string `json:"since"`
		Label   string `json:"label"`
		Branch  string `json:"branch"`
		Wait    struct {
			Reason string `json:"reason"`
		} `json:"wait"`
		Jobs []struct {
			State string `json:"state"`
		} `json:"jobs"`
		// Usage stays raw so a malformed block cannot fail the whole decode.
		Usage       json.RawMessage `json:"usage"`
		Head        string          `json:"head"`
		Ahead       int             `json:"ahead"`
		ParityKnown bool            `json:"parity_known"`
		PR          *struct {
			Number int    `json:"number"`
			URL    string `json:"url"`
		} `json:"pr"`
		// Push stays raw too, so a malformed block cannot fail the whole decode.
		Push json.RawMessage `json:"push"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return 0, SessionState{}, fmt.Errorf("decoding loom session: %w", err)
	}
	usage, err := decodeUsage(s.Usage)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Int64("loom_session", s.ID).Msg("loom sent an unreadable usage block; ignoring it")
	}
	live := 0
	for _, j := range s.Jobs {
		switch j.State {
		case "held", "queued", "running":
			live++
		}
	}
	where := model.LoomWhereaboutsRead{Head: s.Head}
	if s.ParityKnown {
		ahead := s.Ahead
		where.Ahead = &ahead
	}
	if s.PR != nil && s.PR.Number > 0 {
		where.PR = &model.LoomPullRequest{Number: s.PR.Number, URL: s.PR.URL}
	}
	where.Push = decodePush(ctx, s.ID, s.Push)
	return s.ID, SessionState{Status: s.Status, Group: s.Group, Verdict: s.Verdict, WaitReason: s.Wait.Reason, Since: s.Since, Label: s.Label, LiveJobs: live, Usage: usage, Branch: s.Branch, Whereabouts: where}, nil
}

// decodePush reads a session's push block. An absent or null block is nil, and so is an
// unreadable one, which is logged: it never fails the session's decode.
func decodePush(ctx context.Context, id int64, raw json.RawMessage) *model.LoomPushRead {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	var p struct {
		Head    string `json:"head"`
		At      string `json:"at"`
		Error   string `json:"error"`
		ErrorAt string `json:"error_at"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		log.Ctx(ctx).Warn().Err(err).Int64("loom_session", id).Msg("loom sent an unreadable push block; ignoring it")
		return nil
	}
	return &model.LoomPushRead{
		Head: p.Head, At: pushTime(ctx, id, "at", p.At),
		Error: p.Error, ErrorAt: pushTime(ctx, id, "error_at", p.ErrorAt),
	}
}

// pushTime reads one of the push block's RFC 3339 times, in UTC. An empty one is nil, and an
// unreadable one is nil and logged, so a bad time never fails the decode.
func pushTime(ctx context.Context, id int64, field, v string) *time.Time {
	if v == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Int64("loom_session", id).Str("field", "push."+field).Msg("loom sent an unreadable push time; ignoring it")
		return nil
	}
	t = t.UTC()
	return &t
}

// decodeUsage reads a session's usage block. An empty or null block is nil, nil;
// an unreadable one is nil and the error. A null list reads as an empty one.
func decodeUsage(raw json.RawMessage) (*model.LoomSessionUsage, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var u model.LoomSessionUsage
	if err := json.Unmarshal(raw, &u); err != nil {
		return nil, err
	}
	if u.Unpriced == nil {
		u.Unpriced = []string{}
	}
	if u.ByModel == nil {
		u.ByModel = []model.LoomModelUsage{}
	}
	return &u, nil
}

// Turns returns a page of the session's turns unchanged.
func (c *Client) Turns(ctx context.Context, id int64, query url.Values) (json.RawMessage, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, "/turns"), query, nil)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

// mockupPagePath is the session's brainstorm-companion page. The path is
// loom's to name; a different one is changed here alone.
const mockupPagePath = "/mockup/page"

// Mockup returns the brainstorm companion's current page as loom answers it
// ({screen, changed, html}), unchanged.
func (c *Client) Mockup(ctx context.Context, id int64) (json.RawMessage, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, mockupPagePath), nil, nil)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

// diffPath is the session's worktree diff. The path is loom's to name; a
// different one is changed here alone.
const diffPath = "/diff"

// Diff returns the session's changes as loom answers them ({base, head,
// against, files}), unchanged. against, when set, is loom's mode (base: the
// work against the session's base commit; head: only what is not committed)
// and is sent as its query parameter; empty sends none, which loom reads as
// base. A loom older than the mode ignores it and answers without against. A
// body that is not valid JSON, which is what one cut at maxBody is, is
// ErrInvalidBody and is never relayed.
func (c *Client) Diff(ctx context.Context, id int64, against string) (json.RawMessage, error) {
	var query url.Values
	if against != "" {
		query = url.Values{"against": {against}}
	}
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, diffPath), query, nil)
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("%w: GET %s", ErrInvalidBody, sessionPath(id, diffPath))
	}
	return json.RawMessage(data), nil
}

// commandsPath is the session's slash commands. The path is loom's to name; a
// different one is changed here alone.
const commandsPath = "/commands"

// Commands returns the slash commands of the session as loom answers them,
// unchanged. A body that is not valid JSON, which is what one cut at maxBody
// is, is ErrInvalidBody and is never relayed.
func (c *Client) Commands(ctx context.Context, id int64) (json.RawMessage, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, commandsPath), nil, nil)
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("%w: GET %s", ErrInvalidBody, sessionPath(id, commandsPath))
	}
	return json.RawMessage(data), nil
}

// flowDocPath is a session's flow document (its design document or plan).
// The path is loom's to name; a different one is changed here alone.
const flowDocPath = "/flow/doc"

// FlowDoc returns the flow document of the session's plan file as loom
// answers it ({path, blocks, cut}), unchanged. plan is the plan's path in the
// session's worktree and doc names which document of the flow to read. A body
// that is not valid JSON, which is what one cut at maxBody is, is
// ErrInvalidBody and is never relayed.
func (c *Client) FlowDoc(ctx context.Context, id int64, plan, doc string) (json.RawMessage, error) {
	query := url.Values{"plan": {plan}, "doc": {doc}}
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, flowDocPath), query, nil)
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("%w: GET %s", ErrInvalidBody, sessionPath(id, flowDocPath))
	}
	return json.RawMessage(data), nil
}

// JobLog returns a window of one of the session's job logs as loom answers it
// ({text, start, end, cut, reset}), unchanged. after, when not empty, is the
// byte offset a previous read ended at; empty asks for the tail. A job that is
// not the session's, or has left the queue, is a 409 *RejectedError.
func (c *Client) JobLog(ctx context.Context, id, job int64, after string) (json.RawMessage, error) {
	var query url.Values
	if after != "" {
		query = url.Values{"after": {after}}
	}
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, "/jobs/"+strconv.FormatInt(job, 10)+"/log"), query, nil)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

// Land lands the session's branch on its base and answers as loom does
// ({base, head, already, notices}), unchanged. A repeat of a land that has
// run answers already: true. head, the commit the diff on screen carried, is
// sent only when set, and only to a loom whose diff answered one: loom's body
// decoder rejects unknown fields. A refusal is a RejectedError (409); a 503,
// loom's answer once a land has run 30 s while it carries on, is
// ErrUnreachable, never ErrNotFinished. A body that is not valid JSON is
// ErrInvalidBody and is never relayed.
func (c *Client) Land(ctx context.Context, id int64, head string) (json.RawMessage, error) {
	var body []byte
	if head != "" {
		var err error
		body, err = json.Marshal(struct {
			Head string `json:"head"`
		}{head})
		if err != nil {
			return nil, fmt.Errorf("encoding the land request: %w", err)
		}
	}
	path := sessionPath(id, "/land")
	data, err := c.do(ctx, c.landHTTP, http.MethodPost, path, nil, body)
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("%w: POST %s", ErrInvalidBody, path)
	}
	return json.RawMessage(data), nil
}

// Push has loom commit every uncommitted change in the session's worktree
// (git add ., commit hooks skipped) and push the session's branch to origin,
// and answers as loom does ({notices}), unchanged. It sends no body. A refusal
// is a RejectedError (409); a 503, loom's answer once a push has run 30 s while
// it carries on, is ErrUnreachable, never ErrNotFinished. A body that is not
// a JSON object is ErrInvalidBody and is never relayed: valid JSON of another
// shape ([], "ok") says no more about whether loom pushed than a cut body.
func (c *Client) Push(ctx context.Context, id int64) (json.RawMessage, error) {
	path := sessionPath(id, "/push")
	data, err := c.do(ctx, c.pushHTTP, http.MethodPost, path, nil, nil)
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) || !bytes.HasPrefix(bytes.TrimLeft(data, " \t\r\n"), []byte("{")) {
		return nil, fmt.Errorf("%w: POST %s", ErrInvalidBody, path)
	}
	return json.RawMessage(data), nil
}

// EnsureWorkspace has loom set up a workspace cloned from Weaver's repository
// repoID, or report where that stands, and answers as loom does. loom starts
// the clone and answers SetupCloning, so a caller asks again until it answers
// SetupReady or SetupFailed; retry asks it to try a SetupFailed again. A
// state outside the three is ErrInvalidBody. Loom's 404 or 405 is
// ErrWorkspaceSetupUnsupported, never ErrNotFound; a refusal (several
// workspaces match the repository, say) is a RejectedError (409); a 503,
// loom's answer once the call has run 30 s while it carries on, is
// ErrUnreachable.
func (c *Client) EnsureWorkspace(ctx context.Context, repoID uuid.UUID, retry bool) (WorkspaceSetup, error) {
	body, err := json.Marshal(struct {
		Retry bool `json:"retry"`
	}{retry})
	if err != nil {
		return WorkspaceSetup{}, fmt.Errorf("encoding the workspace request: %w", err)
	}
	path := "/weaver/repositories/" + repoID.String() + "/workspace"
	data, err := c.do(ctx, c.originHTTP, http.MethodPut, path, nil, body, workspaceSetupUnsupportedOn404or405)
	if err != nil {
		return WorkspaceSetup{}, err
	}
	var out WorkspaceSetup
	if err := json.Unmarshal(data, &out); err != nil {
		return WorkspaceSetup{}, fmt.Errorf("%w: PUT %s: %v", ErrInvalidBody, path, err)
	}
	switch out.State {
	case SetupReady, SetupCloning, SetupFailed:
	default:
		return WorkspaceSetup{}, fmt.Errorf("%w: PUT %s: an unknown state", ErrInvalidBody, path)
	}
	return out, nil
}

// SetWorkspaceOrigin has loom point the named workspace's origin at target
// (TargetWeaver: Weaver's repository repoID; TargetGitHub: the repository's
// GitHub remote) and answers as loom does. Loom's 404 or 405 is
// ErrWorkspaceSetupUnsupported, never ErrNotFound; a refusal is a
// RejectedError (409); a 503, loom's answer once the call has run 30 s while
// it carries on, is ErrUnreachable and never ErrNotSent. An answer that is
// not a JSON object is ErrInvalidBody.
func (c *Client) SetWorkspaceOrigin(ctx context.Context, repoID uuid.UUID, workspace, target string) (OriginMove, error) {
	body, err := json.Marshal(struct {
		Workspace string `json:"workspace"`
		Target    string `json:"target"`
	}{workspace, target})
	if err != nil {
		return OriginMove{}, fmt.Errorf("encoding the origin request: %w", err)
	}
	path := "/weaver/repositories/" + repoID.String() + "/origin"
	data, err := c.do(ctx, c.originHTTP, http.MethodPut, path, nil, body, workspaceSetupUnsupportedOn404or405)
	if err != nil {
		return OriginMove{}, err
	}
	var out OriginMove
	if !bytes.HasPrefix(bytes.TrimLeft(data, " \t\r\n"), []byte("{")) || json.Unmarshal(data, &out) != nil {
		return OriginMove{}, fmt.Errorf("%w: PUT %s", ErrInvalidBody, path)
	}
	return out, nil
}

// Send queues body ({text}) as the person's message.
func (c *Client) Send(ctx context.Context, id int64, body json.RawMessage) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/send"), nil, body)
	return err
}

// SendMessage queues text as the person's message, in mode when it is set, and
// returns the id loom gave the message. An older loom refuses a mode and
// answers no id. The id is "" when loom's answer has none or cannot be read:
// loom took the message either way.
func (c *Client) SendMessage(ctx context.Context, id int64, text, mode string) (string, error) {
	body, err := json.Marshal(struct {
		Text string `json:"text"`
		Mode string `json:"mode,omitempty"`
	}{text, mode})
	if err != nil {
		return "", fmt.Errorf("encoding the send request: %w", err)
	}
	data, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/send"), nil, body)
	if err != nil {
		return "", err
	}
	var out struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(data, &out) != nil {
		return "", nil
	}
	return out.ID, nil
}

// Interrupt stops the session's running turn and reports whether one was
// running. A refusal is a RejectedError (409); a 503, loom's answer past 30 s,
// is ErrUnreachable; an unreadable answer is ErrInvalidBody.
func (c *Client) Interrupt(ctx context.Context, id int64) (bool, error) {
	path := sessionPath(id, "/interrupt")
	data, err := c.do(ctx, c.interruptHTTP, http.MethodPost, path, nil, nil)
	if err != nil {
		return false, err
	}
	var out struct {
		Interrupted bool `json:"interrupted"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return false, fmt.Errorf("%w: POST %s", ErrInvalidBody, path)
	}
	return out.Interrupted, nil
}

// CancelMessage drops the message msg that loom still holds. One it no longer
// holds is a RejectedError (409).
func (c *Client) CancelMessage(ctx context.Context, id int64, msg string) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/messages/"+url.PathEscape(msg)+"/cancel"), nil, nil)
	return err
}

// Undelivered is a message in a session's undelivered list: sent, and not yet
// part of a turn. Held means loom still holds it, so it can be cancelled;
// Failed is loom's reason when it could not be delivered.
type Undelivered struct {
	ID     string `json:"id"`
	Mode   string `json:"mode"`
	Held   bool   `json:"held"`
	Failed string `json:"failed"`
}

// SessionUndelivered reads the undelivered list of loom's Session object. has
// is true when the object carries the key, as null or an array: that is a loom
// with send modes. An unreadable array is a nil list.
func SessionUndelivered(raw json.RawMessage) (list []Undelivered, has bool) {
	var session map[string]json.RawMessage
	if json.Unmarshal(raw, &session) != nil {
		return nil, false
	}
	value, ok := session["undelivered"]
	if !ok || !(bytes.HasPrefix(value, []byte("[")) || string(value) == "null") {
		return nil, false
	}
	if json.Unmarshal(value, &list) != nil {
		return nil, true
	}
	return list, true
}

// Answer answers one of the session's asks with body (loom's AnswerBody).
func (c *Client) Answer(ctx context.Context, id int64, ask string, body json.RawMessage) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/asks/"+url.PathEscape(ask)+"/answer"), nil, body)
	return err
}

// Pause pauses the session. A 503 is ErrNotFinished.
func (c *Client) Pause(ctx context.Context, id int64) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/pause"), nil, nil, notFinishedOn503)
	return err
}

// Resume resumes a paused session. A 503 is ErrNotFinished; a session that is
// not paused is a RejectedError (409).
func (c *Client) Resume(ctx context.Context, id int64) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/resume"), nil, nil, notFinishedOn503)
	return err
}

// Kill kills the session: its agent, tmux session and worktree. A 503 is
// ErrNotFinished.
func (c *Client) Kill(ctx context.Context, id int64) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/kill"), nil, nil, notFinishedOn503)
	return err
}

// Chats returns the index of the session's conversations and agents.
func (c *Client) Chats(ctx context.Context, id int64) (Chats, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, "/chats"), nil, nil)
	if err != nil {
		return Chats{}, err
	}
	var out Chats
	if err := json.Unmarshal(data, &out); err != nil {
		return Chats{}, fmt.Errorf("decoding loom chats: %w", err)
	}
	if out.Conversations == nil {
		out.Conversations = []ChatConversation{}
	}
	if out.Agents == nil {
		out.Agents = []ChatAgent{}
	}
	return out, nil
}

// ChatTurns returns a page of one transcript's turns: conversation of, or
// the agent of it when agent is set, older than before when before is set.
func (c *Client) ChatTurns(ctx context.Context, id int64, of, agent, before string) (ChatPage, error) {
	q := url.Values{"of": {of}}
	if agent != "" {
		q.Set("agent", agent)
	}
	if before != "" {
		q.Set("before", before)
	}
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, "/turns"), q, nil)
	if err != nil {
		return ChatPage{}, err
	}
	var out ChatPage
	if err := json.Unmarshal(data, &out); err != nil {
		return ChatPage{}, fmt.Errorf("decoding loom chat turns: %w", err)
	}
	if out.Turns == nil {
		out.Turns = []json.RawMessage{}
	}
	return out, nil
}

// ChatsArchive streams the zip of the session's chats. The caller closes the
// body. The size is the response's Content-Length, -1 when loom sent none.
// A 504 is ErrArchiveBusy.
func (c *Client) ChatsArchive(ctx context.Context, id int64) (io.ReadCloser, int64, error) {
	path := sessionPath(id, "/chats/archive")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1"+path, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("building loom request GET %s: %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/zip")
	resp, err := (&http.Client{Timeout: ArchiveTimeout}).Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: GET %s: %v", ErrUnreachable, path, err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.Body, resp.ContentLength, nil
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode == http.StatusGatewayTimeout {
		return nil, 0, ErrArchiveBusy
	}
	return nil, 0, statusError(http.MethodGet, path, resp.StatusCode, data)
}

// connectWeaverBody is PUT /weaver's body: Weaver's origin and the Loom
// Agent key loom's memory sync uses.
type connectWeaverBody struct {
	URL    string `json:"url"`
	APIKey string `json:"api_key"`
}

// ConnectWeaver gives loom Weaver's origin (scheme, host and port, no path)
// and an API key for memory sync. Loom answers 204, or 400 (a RejectedError)
// with a text that quotes neither value. The key never reaches an error.
func (c *Client) ConnectWeaver(ctx context.Context, weaverURL, apiKey string) error {
	body, err := json.Marshal(connectWeaverBody{URL: weaverURL, APIKey: apiKey})
	if err != nil {
		return fmt.Errorf("encoding loom weaver connection: %w", err)
	}
	_, err = c.do(ctx, c.http, http.MethodPut, "/weaver", nil, body)
	return err
}

func sessionPath(id int64, rest string) string {
	return "/sessions/" + strconv.FormatInt(id, 10) + rest
}

// callOption adjusts how do maps a status.
type callOption func(status int) error

// notFinishedOn503 maps a 503 to ErrNotFinished, for the calls loom may fail
// to finish in time (Pause and Kill).
func notFinishedOn503(status int) error {
	if status == http.StatusServiceUnavailable {
		return ErrNotFinished
	}
	return nil
}

// lookupUnsupportedOn404or405 maps the statuses of a loom without the session
// lookup to ErrLookupUnsupported, for FindSessions alone.
func lookupUnsupportedOn404or405(status int) error {
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return ErrLookupUnsupported
	}
	return nil
}

// workspaceSetupUnsupportedOn404or405 maps the statuses of a loom without the
// workspace routes to ErrWorkspaceSetupUnsupported, for EnsureWorkspace and
// SetWorkspaceOrigin.
func workspaceSetupUnsupportedOn404or405(status int) error {
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return ErrWorkspaceSetupUnsupported
	}
	return nil
}

// do sends one request and maps loom's status to the package's errors. It
// never puts the token or a body in an error.
func (c *Client) do(ctx context.Context, hc *http.Client, method, path string, query url.Values, body []byte, opts ...callOption) ([]byte, error) {
	target := c.baseURL + "/api/v1" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rdr)
	if err != nil {
		return nil, fmt.Errorf("building loom request %s %s: %w", method, path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// connected is set when any attempt obtains a connection, a pooled one
	// included, and never cleared: Go may retry a request on a fresh connection
	// after a dead pooled one, and that case stays "maybe sent".
	var connected atomic.Bool
	req = req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	}))
	resp, err := hc.Do(req)
	if err != nil {
		if !connected.Load() {
			return nil, fmt.Errorf("%w: %s %s: %v", ErrNotSent, method, path, err)
		}
		return nil, fmt.Errorf("%w: %s %s: %v", ErrUnreachable, method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("%w: reading %s %s: %v", ErrUnreachable, method, path, err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return data, nil
	}
	for _, opt := range opts {
		if err := opt(resp.StatusCode); err != nil {
			return nil, err
		}
	}
	return nil, statusError(method, path, resp.StatusCode, data)
}

// statusError maps a non-2xx status from loom to the package's errors.
func statusError(method, path string, status int, data []byte) error {
	switch {
	case status == http.StatusUnauthorized:
		return ErrUnauthorized
	case status == http.StatusNotFound:
		return ErrNotFound
	case status == http.StatusBadRequest || status == http.StatusConflict:
		return &RejectedError{Status: status, Message: errorText(data)}
	default:
		return fmt.Errorf("%w: %s %s answered %d", ErrUnreachable, method, path, status)
	}
}

// errorText is loom's {"error": "..."} message, or the trimmed body.
func errorText(data []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil && e.Error != "" {
		return e.Error
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}
