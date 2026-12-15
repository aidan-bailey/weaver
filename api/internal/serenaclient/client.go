package serenaclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/aidan-bailey/weaver/internal/model"
)

// The limits a result is held to, and the numbers a call reads under.
const (
	MaxOverviewEntries = 1000      // entries of an overview, a symbol and each of its members counting one
	MaxFindSymbols     = 100       // symbols a search returns
	MaxBodyBytes       = 256 << 10 // bytes of symbol bodies a search returns
	MaxReferences      = 200       // references to a symbol

	// maxAnswerChars is the max_answer_chars every tool call carries. Serena's
	// default is 150,000 characters, which a large file's overview passes.
	maxAnswerChars = 1000000
	// maxResponseBytes is how much of one HTTP response body a call reads.
	maxResponseBytes = 4 << 20
	// maxErrorBody is how much of an error response's body a call keeps.
	maxErrorBody = 4 << 10
	// maxBadAnswerText is how much of an unreadable answer its error quotes.
	maxBadAnswerText = 500

	// commitHeader is the header the supervisor names the commit an instance
	// holds in.
	commitHeader = "X-Weaver-Commit"

	defaultDeadline  = 10 * time.Second
	defaultHoldBound = 245 * time.Second
)

// Options configures a Client.
type Options struct {
	URL, Token string // the supervisor's, as config.Serena holds them
	// HTTPClient gives only its Transport (nil: the default one). The client
	// builds its own http.Client for each call, with redirects refused, so
	// Timeout, CheckRedirect and Jar are ignored; contexts bound each call.
	HTTPClient *http.Client
	Deadline   time.Duration // a call's bound for opening its session and asking; 0: 10 seconds
	HoldBound  time.Duration // the longest a tool call may hold a repository's slot; 0: 245 seconds
}

// Client asks Serena for code symbols, through the supervisor, one MCP session
// per call.
type Client struct {
	url       string
	token     string
	http      *http.Client
	deadline  time.Duration
	holdBound time.Duration

	mu    sync.Mutex
	slots map[uuid.UUID]*repoSlot // one per repository, kept for the Client's life

	// afterInitialize, when set (by tests), runs once a session is open and
	// before the tool call is sent, so a test can let the deadline pass there.
	afterInitialize func()
}

// New returns a Client for the supervisor at opts.URL.
func New(opts Options) *Client {
	c := &Client{
		url:       strings.TrimRight(opts.URL, "/"),
		token:     opts.Token,
		http:      opts.HTTPClient,
		deadline:  opts.Deadline,
		holdBound: opts.HoldBound,
		slots:     map[uuid.UUID]*repoSlot{},
	}
	if c.http == nil {
		c.http = &http.Client{}
	}
	if c.deadline == 0 {
		c.deadline = defaultDeadline
	}
	if c.holdBound == 0 {
		c.holdBound = defaultHoldBound
	}
	return c
}

// Overview lists the top-level symbols of the file at path, each with its
// members one level down.
func (c *Client) Overview(ctx context.Context, repoID uuid.UUID, path string) (model.CodeSymbolOverview, error) {
	// A name path pattern of "/" with substring matching matches every symbol.
	// Serena does not document it; the overview relies on it.
	const tool = "find_symbol"
	text, commit, err := c.call(ctx, repoID, tool, map[string]any{
		"name_path_pattern":  "/",
		"substring_matching": true,
		"relative_path":      path,
		"depth":              1,
		"include_body":       false,
		"max_answer_chars":   maxAnswerChars,
	})
	if err != nil {
		return model.CodeSymbolOverview{}, err
	}
	symbols, err := parseSymbols(text)
	if err != nil {
		return model.CodeSymbolOverview{}, badAnswer(tool, text, err)
	}
	symbols, truncated := capEntries(symbols, MaxOverviewEntries)
	return model.CodeSymbolOverview{Commit: commit, Path: path, Symbols: symbols, Truncated: truncated}, nil
}

// Find searches the repository, or q.Path, for symbols named q.Name.
func (c *Client) Find(ctx context.Context, repoID uuid.UUID, q model.CodeSymbolQuery) (model.CodeSymbolMatches, error) {
	const tool = "find_symbol"
	text, commit, err := c.call(ctx, repoID, tool, map[string]any{
		"name_path_pattern":  q.Name,
		"relative_path":      q.Path,
		"include_body":       q.Body,
		"substring_matching": q.Substring,
		"depth":              0,
		"max_answer_chars":   maxAnswerChars,
	})
	if err != nil {
		return model.CodeSymbolMatches{}, err
	}
	symbols, err := parseSymbols(text)
	if err != nil {
		return model.CodeSymbolMatches{}, badAnswer(tool, text, err)
	}
	truncated := false
	if len(symbols) > MaxFindSymbols {
		symbols, truncated = symbols[:MaxFindSymbols], true
	}
	if capBodies(symbols, MaxBodyBytes) {
		truncated = true
	}
	return model.CodeSymbolMatches{Commit: commit, Symbols: symbols, Truncated: truncated}, nil
}

// References lists where the symbol with name path name, declared in the file
// at path, is referred to.
func (c *Client) References(ctx context.Context, repoID uuid.UUID, name, path string) (model.CodeSymbolReferences, error) {
	const tool = "find_referencing_symbols"
	text, commit, err := c.call(ctx, repoID, tool, map[string]any{
		"name_path":        name,
		"relative_path":    path,
		"max_answer_chars": maxAnswerChars,
	})
	if err != nil {
		return model.CodeSymbolReferences{}, err
	}
	refs, err := parseReferences(text)
	if err != nil {
		return model.CodeSymbolReferences{}, badAnswer(tool, text, err)
	}
	truncated := false
	if len(refs) > MaxReferences {
		refs, truncated = refs[:MaxReferences], true
	}
	return model.CodeSymbolReferences{Commit: commit, References: refs, Truncated: truncated}, nil
}

// badAnswer adds the tool and the start of the text to a parse failure. The
// caller logs it: this package does not.
func badAnswer(tool, text string, err error) error {
	if !errors.Is(err, ErrBadAnswer) {
		return err
	}
	if len(text) > maxBadAnswerText {
		text = text[:maxBadAnswerText]
	}
	return fmt.Errorf("serena %s answer %q: %w", tool, text, err)
}

// capEntries keeps the first limit entries of symbols in output order: a
// symbol, then its members, then the next symbol. A symbol's members may be
// cut part-way. It reports whether anything was left out.
func capEntries(symbols []model.CodeSymbol, limit int) ([]model.CodeSymbol, bool) {
	left := limit
	return capLevel(symbols, &left)
}

func capLevel(symbols []model.CodeSymbol, left *int) ([]model.CodeSymbol, bool) {
	if len(symbols) == 0 {
		return symbols, false
	}
	out := make([]model.CodeSymbol, 0, len(symbols))
	for _, s := range symbols {
		if *left == 0 {
			return out, true
		}
		*left--
		var cut bool
		s.Children, cut = capLevel(s.Children, left)
		out = append(out, s)
		if cut {
			return out, true
		}
	}
	return out, false
}

// capBodies keeps the bodies of symbols, in order, while they fit in limit
// bytes together, and drops the first that does not and every one after it.
// It reports whether any was dropped.
func capBodies(symbols []model.CodeSymbol, limit int) bool {
	used, dropped := 0, false
	var walk func([]model.CodeSymbol)
	walk = func(list []model.CodeSymbol) {
		for i := range list {
			if b := list[i].Body; b != nil {
				if dropped || used+len(*b) > limit {
					list[i].Body, dropped = nil, true
				} else {
					used += len(*b)
				}
			}
			walk(list[i].Children)
		}
	}
	walk(symbols)
	return dropped
}

// callResult is what a tool call ended in.
type callResult struct {
	text, commit string
	err          error
}

// call runs one tool in one MCP session of its own and returns the tool's
// text and the commit the supervisor says the instance holds. It takes the
// repository's slot first, then has separate steps, each classified from what
// the recorder saw: opening the session, the tool call, and closing the
// session.
//
// The tool call runs on its own goroutine, on a context that outlives the
// deadline: when the deadline passes first, call returns ErrWarming and the
// goroutine keeps the slot, and the session open, until Serena answers or the
// hold bound ends the call. It then frees the slot and closes the session.
// A caller that cancels after the tool call was sent (a client that went
// away) is treated the same, since Serena is still on the call: the slot is
// held and the caller gets ErrWarming.
func (c *Client) call(ctx context.Context, repoID uuid.UUID, tool string, args map[string]any) (text, commit string, err error) {
	ctx, cancel := context.WithTimeout(ctx, c.deadline)
	defer cancel()

	slot := c.slotFor(repoID)
	gen, err := slot.acquire(ctx)
	if err != nil {
		return "", "", err
	}

	rec := newRecorder(c.http.Transport, c.token)
	mc, err := client.NewStreamableHttpClient(
		c.url+"/repos/"+repoID.String()+"/mcp",
		// A redirect would carry the token to another host: hand it to the
		// recorder as the status it is.
		transport.WithHTTPBasicClient(&http.Client{
			Transport:     rec,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}),
		transport.WithLogger(nopLogger{}),
	)
	if err != nil {
		slot.release(gen)
		return "", "", fmt.Errorf("serena client: %w", err)
	}

	// Open the session. Start binds nothing to its context here (the
	// transport only keeps it for a GET stream, which is off).
	if err := mc.Start(ctx); err != nil {
		slot.release(gen)
		go func() { _ = mc.Close() }()
		return "", "", c.classify(ctx, rec, err, false)
	}
	_, err = mc.Initialize(ctx, mcp.InitializeRequest{Params: mcp.InitializeParams{
		ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcp.Implementation{Name: "weaver-api", Version: "1"},
	}})
	if err != nil || recorded(rec) {
		slot.release(gen)
		go func() { _ = mc.Close() }()
		return "", "", c.classify(ctx, rec, err, false)
	}

	if c.afterInitialize != nil {
		c.afterInitialize()
	}
	if ctx.Err() != nil {
		// The deadline passed before the tool call was sent: nobody waits for
		// it, so send nothing and free what this call holds.
		slot.release(gen)
		go func() { _ = mc.Close() }()
		return "", "", fmt.Errorf("%w: %w", ErrBusy, ctx.Err())
	}

	// The tool call, which the deadline does not end.
	done := make(chan callResult, 1) // buffered: a caller that gave up never receives
	go func() {
		callCtx, cancelCall := context.WithTimeout(context.Background(), c.holdBound)
		defer cancelCall()
		done <- c.callTool(callCtx, mc, rec, repoID, tool, args)
		// Send first: a caller that holds after this release finds the answer.
		slot.release(gen)
		_ = mc.Close()
	}()

	select {
	case r := <-done:
		return r.text, r.commit, r.err
	case <-ctx.Done():
		// The answer may have come in as the deadline fired, and select picks
		// at random when both are ready.
		select {
		case r := <-done:
			return r.text, r.commit, r.err
		default:
		}
		if slot.hold(gen) {
			return "", "", ErrWarming
		}
		r := <-done // answered while the deadline passed
		return r.text, r.commit, r.err
	}
}

// callTool asks the session for the tool and reads the answer.
func (c *Client) callTool(ctx context.Context, mc *client.Client, rec *recorder, repoID uuid.UUID, tool string, args map[string]any) callResult {
	req := mcp.CallToolRequest{Params: mcp.CallToolParams{Name: tool, Arguments: args}}
	res, err := mc.CallTool(ctx, req)
	if err != nil || recorded(rec) {
		return callResult{err: c.classify(ctx, rec, err, true)}
	}

	commit, _, _ := rec.snapshot()
	if commit == "" {
		return callResult{err: fmt.Errorf("%w: the supervisor's answer names no commit", ErrUnavailable)}
	}
	var parts []string
	for _, content := range res.Content {
		if t, ok := content.(mcp.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	text := strings.Join(parts, "\n")
	if res.IsError {
		return callResult{err: classifyToolError(text, repoID)}
	}
	return callResult{text: text, commit: commit}
}

// slotFor returns the slot of a repository, made on first use.
func (c *Client) slotFor(repoID uuid.UUID) *repoSlot {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.slots[repoID]
	if !ok {
		s = newRepoSlot()
		c.slots[repoID] = s
	}
	return s
}

// recorded reports whether the recorder saw a failure or an oversized answer.
func recorded(rec *recorder) bool {
	_, f, tooLarge := rec.snapshot()
	return f != nil || tooLarge
}

// classify turns a failed step into one of the package's errors. err is
// mcp-go's error, nil when only the recorder saw something; sent says the tool
// call had been sent. Every caller passes an err or a recorder that recorded
// (a failure or an oversized answer), and the recorder's cases return first,
// so err is never nil past them.
func (c *Client) classify(ctx context.Context, rec *recorder, err error, sent bool) error {
	_, f, tooLarge := rec.snapshot()
	switch {
	case tooLarge:
		return ErrTooLarge
	case f != nil:
		return supervisorError(f)
	case !sent && (ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)):
		return fmt.Errorf("%w: %w", ErrBusy, err)
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

// supervisorError maps a status the supervisor answered with (or Serena
// through it) to an error.
func supervisorError(f *failure) error {
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(f.body, &body)
	switch {
	case f.status == http.StatusNotFound && body.Error == "not found":
		return &NotReadyError{State: "not_listed"}
	case f.status == http.StatusServiceUnavailable:
		switch body.Error {
		case "preparing", "starting", "error":
			return &NotReadyError{State: body.Error}
		case "unsupported":
			return ErrUnsupported
		}
	}
	return fmt.Errorf("%w: the supervisor answered %d", ErrUnavailable, f.status)
}

// nopLogger keeps mcp-go's transport from writing to the process's log.
type nopLogger struct{}

func (nopLogger) Infof(string, ...any)  {}
func (nopLogger) Errorf(string, ...any) {}
