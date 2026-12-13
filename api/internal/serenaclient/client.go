package serenaclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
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
	URL, Token string        // the supervisor's, as config.Serena holds them
	HTTPClient *http.Client  // nil: &http.Client{}; contexts bound each call, so it needs no timeout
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
}

// New returns a Client for the supervisor at opts.URL.
func New(opts Options) *Client {
	c := &Client{
		url:       strings.TrimRight(opts.URL, "/"),
		token:     opts.Token,
		http:      opts.HTTPClient,
		deadline:  opts.Deadline,
		holdBound: opts.HoldBound,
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

// call runs one tool in one MCP session of its own and returns the tool's
// text and the commit the supervisor says the instance holds. It has three
// separate steps, each classified from what the recorder saw: opening the
// session, the tool call, and closing the session.
func (c *Client) call(ctx context.Context, repoID uuid.UUID, tool string, args map[string]any) (text, commit string, err error) {
	ctx, cancel := context.WithTimeout(ctx, c.deadline)
	defer cancel()

	rec := newRecorder(c.http.Transport, c.token)

	// Open the session.
	mc, err := client.NewStreamableHttpClient(
		c.url+"/repos/"+repoID.String()+"/mcp",
		transport.WithHTTPBasicClient(&http.Client{Transport: rec}),
		transport.WithLogger(nopLogger{}),
	)
	if err != nil {
		return "", "", fmt.Errorf("serena client: %w", err)
	}
	// Close it: a DELETE the call does not wait for.
	defer func() { go func() { _ = mc.Close() }() }()

	if err := mc.Start(ctx); err != nil {
		return "", "", c.classify(ctx, rec, err, false)
	}
	_, err = mc.Initialize(ctx, mcp.InitializeRequest{Params: mcp.InitializeParams{
		ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcp.Implementation{Name: "weaver-api", Version: "1"},
	}})
	if err != nil || recorded(rec) {
		return "", "", c.classify(ctx, rec, err, false)
	}

	// The tool call.
	req := mcp.CallToolRequest{Params: mcp.CallToolParams{Name: tool, Arguments: args}}
	res, err := mc.CallTool(ctx, req)
	if err != nil || recorded(rec) {
		return "", "", c.classify(ctx, rec, err, true)
	}

	commit, _, _ = rec.snapshot()
	if commit == "" {
		return "", "", fmt.Errorf("%w: the supervisor's answer names no commit", ErrUnavailable)
	}
	var parts []string
	for _, content := range res.Content {
		if t, ok := content.(mcp.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	text = strings.Join(parts, "\n")
	if res.IsError {
		return "", "", classifyToolError(text, repoID)
	}
	return text, commit, nil
}

// recorded reports whether the recorder saw a failure or an oversized answer.
func recorded(rec *recorder) bool {
	_, f, tooLarge := rec.snapshot()
	return f != nil || tooLarge
}

// classify turns a failed step into one of the package's errors. err is
// mcp-go's error, nil when only the recorder saw something; sent says the tool
// call had been sent.
func (c *Client) classify(ctx context.Context, rec *recorder, err error, sent bool) error {
	_, f, tooLarge := rec.snapshot()
	switch {
	case tooLarge:
		return ErrTooLarge
	case f != nil:
		return supervisorError(f)
	case !sent && (ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)):
		if err == nil {
			err = ctx.Err()
		}
		return fmt.Errorf("%w: %w", ErrBusy, err)
	case err == nil:
		return ErrUnavailable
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
