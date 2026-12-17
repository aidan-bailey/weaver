package modelprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// DefaultRequestTimeout bounds each attempt at a call to the provider, not the
// whole call: the SDK retries a failed attempt twice by default, so one JSON
// call can take several times this plus backoff. A caller that needs a hard
// bound passes a context with a deadline, or option.WithMaxRetries to New.
const DefaultRequestTimeout = 2 * time.Minute

// Client makes structured-output calls to the configured model.
type Client struct {
	sdk    anthropic.Client
	model  string
	apiKey string
}

// String names the client's model and never prints the key, which the struct
// holds in clear and in the SDK client's headers. It has a value receiver, so
// a Client printed by value is covered as a *Client is.
func (c Client) String() string { return fmt.Sprintf("modelprovider.Client{Model:%q}", c.model) }

// GoString is String, for %#v.
func (c Client) GoString() string { return c.String() }

// New builds a client for cfg. The SDK's environment defaults are off:
// ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL and the like never change which key or
// host a call uses, and the HTTP client never follows a redirect, which would
// carry the key to another host. opts come last, so a test's options win.
func New(cfg Config, opts ...option.RequestOption) *Client {
	all := []option.RequestOption{
		option.WithoutEnvironmentDefaults(),
		// Not option.WithAPIKey: in SDK v2 that sends "Authorization: Bearer",
		// and the key goes in x-api-key as the Anthropic API documents and as
		// gateways in front of it expect. The SDK's foundry client does the same.
		option.WithHeader("X-Api-Key", cfg.APIKey),
		option.WithRequestTimeout(DefaultRequestTimeout),
		option.WithHTTPClient(NoRedirectHTTPClient()),
	}
	if cfg.BaseURL != "" {
		all = append(all, option.WithBaseURL(cfg.BaseURL))
	}
	all = append(all, opts...)
	return &Client{sdk: anthropic.NewClient(all...), model: cfg.Model, apiKey: cfg.APIKey}
}

// Request is one structured-output call.
type Request struct {
	System    string
	User      string
	Schema    map[string]any // a JSON schema object, additionalProperties false throughout
	MaxTokens int64
	// Effort is sent as output_config.effort when non-empty: low, medium, high,
	// xhigh or max. Empty leaves the model's default.
	Effort string
}

// Usage is the tokens one call used.
type Usage struct{ InputTokens, OutputTokens int64 }

// JSON sends req and returns the model's answer, which the API constrains to
// req.Schema. A failure is an *Error, except a request that is invalid before
// anything is sent and an ended ctx, which comes back wrapping the ctx's error.
func (c *Client) JSON(ctx context.Context, req Request) (json.RawMessage, Usage, error) {
	switch {
	case req.User == "":
		return nil, Usage{}, errors.New("model provider request has no user message")
	case req.Schema == nil:
		return nil, Usage{}, errors.New("model provider request has no schema")
	case req.MaxTokens <= 0:
		return nil, Usage{}, errors.New("model provider request has no max tokens")
	}

	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(c.model),
		MaxTokens: req.MaxTokens,
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(req.User))},
		OutputConfig: anthropic.OutputConfigParam{
			Format: anthropic.JSONOutputFormatParam{Schema: req.Schema},
		},
	}
	if req.Effort != "" {
		params.OutputConfig.Effort = anthropic.OutputConfigEffort(req.Effort)
	}
	if req.System != "" {
		params.System = []anthropic.TextBlockParam{{Text: req.System}}
	}

	msg, err := c.sdk.Messages.New(ctx, params)
	if err != nil {
		return nil, Usage{}, mapError(ctx, err, c.apiKey)
	}
	usage := Usage{InputTokens: msg.Usage.InputTokens, OutputTokens: msg.Usage.OutputTokens}

	switch msg.StopReason {
	case anthropic.StopReasonRefusal:
		return nil, usage, &Error{Kind: KindRefused, Message: "the model refused to answer"}
	case anthropic.StopReasonMaxTokens:
		return nil, usage, &Error{Kind: KindBadOutput, Message: "the answer was cut off at the token limit"}
	}

	var text strings.Builder
	for _, block := range msg.Content {
		if tb, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(tb.Text)
		}
	}
	out := strings.TrimSpace(text.String())
	if out == "" {
		return nil, usage, &Error{Kind: KindBadOutput, Message: "the answer has no text"}
	}
	if !json.Valid([]byte(out)) {
		return nil, usage, &Error{Kind: KindBadOutput, Message: "the answer is not JSON"}
	}
	return json.RawMessage(out), usage, nil
}
