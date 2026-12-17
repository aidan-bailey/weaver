package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/attention"
	"github.com/aidan-bailey/weaver/internal/modelprovider"
)

const (
	// attentionSlots is how many judge calls run at once.
	attentionSlots = 3
	// attentionTimeout bounds one Judge call, the wait for a slot included.
	attentionTimeout = 30 * time.Second
	// attentionMaxTokens bounds the answer: a verdict and a one-line gist.
	attentionMaxTokens = 2048
	// attentionEffort is the effort a call asks for.
	attentionEffort = "low"
)

// AttentionJudge judges finished chat turns through the model provider.
type AttentionJudge struct {
	settings modelprovider.SettingsReader
	dec      modelprovider.Decryptor
	opts     []option.RequestOption
	slots    chan struct{}
	timeout  time.Duration

	mu       sync.Mutex
	noEffort map[string]bool // models whose API refused the effort parameter
}

// NewAttentionJudge builds a judge that reads the model provider setting on
// every call. opts reach the provider client last, so a test's options win.
func NewAttentionJudge(settings modelprovider.SettingsReader, dec modelprovider.Decryptor, opts ...option.RequestOption) *AttentionJudge {
	return &AttentionJudge{
		settings: settings,
		dec:      dec,
		opts:     opts,
		slots:    make(chan struct{}, attentionSlots),
		timeout:  attentionTimeout,
		noEffort: map[string]bool{},
	}
}

// Judge waits for one of attentionSlots and makes the call, the wait included,
// within the timeout. A model whose API refuses the effort parameter is asked
// again without it, and remembered. The usage is what the calls made spent,
// summed over a retry, and is returned with an error too.
func (j *AttentionJudge) Judge(ctx context.Context, t attention.Turn) (attention.Answer, modelprovider.Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, j.timeout)
	defer cancel()

	select {
	case j.slots <- struct{}{}:
		defer func() { <-j.slots }()
	case <-ctx.Done():
		return attention.Answer{}, modelprovider.Usage{}, fmt.Errorf("waiting to judge a chat turn: %w", ctx.Err())
	}

	cfg, err := modelprovider.LoadConfig(ctx, j.settings, j.dec)
	if err != nil {
		return attention.Answer{}, modelprovider.Usage{}, fmt.Errorf("loading the model provider: %w", err)
	}
	user, err := json.Marshal(attention.NewRequest(t))
	if err != nil {
		return attention.Answer{}, modelprovider.Usage{}, fmt.Errorf("encoding the turn: %w", err)
	}
	req := modelprovider.Request{
		System:    attention.SystemPrompt,
		User:      string(user),
		Schema:    attention.Schema(),
		MaxTokens: attentionMaxTokens,
	}
	client := modelprovider.New(cfg, j.opts...)

	sendEffort := !j.refusesEffort(cfg.Model)
	if sendEffort {
		req.Effort = attentionEffort
	}
	raw, usage, err := client.JSON(ctx, req)
	var perr *modelprovider.Error
	if err != nil && sendEffort && errors.As(err, &perr) && perr.Kind == modelprovider.KindBadRequest {
		req.Effort = ""
		var retry modelprovider.Usage
		raw, retry, err = client.JSON(ctx, req)
		usage.InputTokens += retry.InputTokens
		usage.OutputTokens += retry.OutputTokens
		if err == nil {
			j.markRefusesEffort(cfg.Model)
			log.Ctx(ctx).Info().Str("model", cfg.Model).Msg("model provider refused the effort parameter; judging without it")
		}
	}
	if err != nil {
		return attention.Answer{}, usage, fmt.Errorf("judging a chat turn: %w", err)
	}
	ans, err := attention.ParseAnswer(raw)
	if err != nil {
		return attention.Answer{}, usage, fmt.Errorf("judging a chat turn: %w", err)
	}
	return ans, usage, nil
}

func (j *AttentionJudge) refusesEffort(model string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.noEffort[model]
}

func (j *AttentionJudge) markRefusesEffort(model string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.noEffort[model] = true
}

// The kinds judgeErrorKind gives an error that is not the provider's.
const (
	judgeKindTimeout   = "timeout"    // the call or its wait for a slot ran out of time
	judgeKindBadAnswer = "bad_answer" // the model answered, but not with a verdict
	judgeKindOther     = "other"
)

// judgeErrorKind is the kind a failed judgement logs and records: the
// provider's own kind for a *modelprovider.Error (empty when it has none), else
// a coarse one, so an operator can tell a slow provider from a model that does
// not follow the schema.
func judgeErrorKind(err error) string {
	var perr *modelprovider.Error
	switch {
	case errors.As(err, &perr):
		return string(perr.Kind)
	case errors.Is(err, context.DeadlineExceeded):
		return judgeKindTimeout
	case errors.Is(err, attention.ErrBadAnswer):
		return judgeKindBadAnswer
	default:
		return judgeKindOther
	}
}
