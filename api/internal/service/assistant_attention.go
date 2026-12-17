package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/attention"
	"github.com/aidan-bailey/weaver/internal/model"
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
// and is returned with an error too. A refused call reports no usage, so after
// a retry it is the retry's; the sum is kept for a provider that reports some.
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

// startJudgedTurn clears an item chat's stored verdict as its turn gen starts
// and records the attention turn ClearAttention returns on st, which the
// turn's end judges against. This is the late-answer guard: ClearAttention
// bumps the row's counter, and SetAttention writes only while the row is still
// at the turn it judged, so the answer of a judgement still running for an
// earlier turn matches no row. Call it after claiming the turn and before
// SendTurn, holding the conv lock but not s.mu. A failed clear is retried once
// at once; if that fails too the turn stays unjudged (attnTurn 0), and a
// judgement still out for an earlier turn can store its verdict.
func (s *AssistantService) startJudgedTurn(ctx context.Context, row *model.AssistantConversation, st *assistantState, gen int) {
	if s.judge == nil || row.WorkItemID == nil || row.Temporary {
		return
	}
	turn, err := s.repo.ClearAttention(ctx, row.ID)
	if err != nil {
		turn, err = s.repo.ClearAttention(ctx, row.ID)
	}
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", row.ID.String()).Msg("clearing an assistant chat's verdict")
		return
	}
	s.mu.Lock()
	if st.turnGen == gen {
		st.attnTurn = turn
	}
	s.mu.Unlock()
}

// clearAttention drops an item chat's stored verdict when the chat starts
// over or closes, logging a failure.
func (s *AssistantService) clearAttention(ctx context.Context, conv uuid.UUID) {
	if _, err := s.repo.ClearAttention(ctx, conv); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("clearing an assistant chat's verdict")
	}
}

// attentionJob is one finished turn to judge: its conversation, the attention
// turn it ran under, who started it with what, its last reply, and when it
// ended (UTC).
type attentionJob struct {
	conv         uuid.UUID
	turn         int64
	from, prompt string
	reply        string
	at           time.Time
}

// judgeTurn judges a finished item chat turn and stores the verdict for the
// turn it ran under. It runs on its own goroutine, after the state's lock is
// released, so a turn's end never waits on the model provider. Its log lines
// and its server log entry carry the conversation, the verdict or error kind,
// the duration and the token usage, never the prompt, the reply or the gist.
// Call it as `go s.judgeTurn(s.bg, job)` after `s.judging.Add(1)`; ctx is the
// service's background context, which carries its logger.
func (s *AssistantService) judgeTurn(ctx context.Context, j attentionJob) {
	defer s.judging.Done()
	ctx = zerolog.Ctx(ctx).With().Str("conversation_id", j.conv.String()).Logger().WithContext(ctx)
	if !s.waitingOn(ctx) {
		return
	}
	ref, err := s.repo.GetItemRef(ctx, j.conv)
	if errors.Is(err, model.ErrNotFound) {
		return // the item was deleted
	}
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("loading an assistant chat's item to judge its turn")
		return
	}
	start := time.Now()
	ans, usage, err := s.judge.Judge(ctx, attention.Turn{ItemDisplayID: ref.DisplayID(), ItemTitle: ref.Title,
		From: j.from, Prompt: j.prompt, Reply: j.reply})
	took := time.Since(start)
	switch {
	case errors.Is(err, modelprovider.ErrNotConfigured), errors.Is(err, modelprovider.ErrKeyUnreadable):
		log.Ctx(ctx).Debug().Err(err).Msg("no usable model provider key; assistant chat turn not judged")
		return
	case err != nil:
		ev := log.Ctx(ctx).Warn().Err(err).Dur("duration", took).
			Int64("input_tokens", usage.InputTokens).Int64("output_tokens", usage.OutputTokens)
		// The key is always judge_failed: the kind is a fixed set of words that
		// has no translation of its own, so it goes in metadata.
		var meta map[string]any
		if kind := judgeErrorKind(err); kind != "" {
			ev = ev.Str("kind", kind)
			meta = map[string]any{"kind": kind}
		}
		ev.Msg("judging an assistant chat turn")
		s.recordJudged(ctx, j.conv, ref.WorkItemID, took, usage, assistantJudgeFailed, meta)
		return
	}
	landed, err := s.repo.SetAttention(ctx, j.conv, j.turn, model.AssistantAttention{Verdict: ans.Verdict, Gist: ans.Gist, At: j.at})
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("storing an assistant chat turn's verdict")
		s.recordJudged(ctx, j.conv, ref.WorkItemID, took, usage, assistantJudgeUnstored, map[string]any{"verdict": ans.Verdict})
		return
	}
	log.Ctx(ctx).Info().Str("verdict", ans.Verdict).Dur("duration", took).Bool("stored", landed).
		Int64("input_tokens", usage.InputTokens).Int64("output_tokens", usage.OutputTokens).
		Msg("judged an assistant chat turn")
	s.recordJudged(ctx, j.conv, ref.WorkItemID, took, usage, "", map[string]any{"verdict": ans.Verdict, "stored": landed})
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
