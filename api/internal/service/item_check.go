package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/modelprovider"
)

// DefaultItemCheckDelay is how long after an item's latest change its check
// becomes due, when ItemCheckDeps.Delay is zero.
const DefaultItemCheckDelay = 2 * time.Minute

const (
	// itemCheckBudget is how long one item_check.run tick keeps claiming work.
	itemCheckBudget = 2 * time.Minute
	// itemCheckLease is how long a claimed row stays out of other workers' reach.
	itemCheckLease = 10 * time.Minute
	// itemCheckConcurrency is how many checks one worker process runs at once.
	// Nothing limits it across processes, so N worker replicas run up to
	// 4×N at once.
	itemCheckConcurrency = 4
	// itemCheckCandidates is how many nearby items a check shows the model.
	itemCheckCandidates = 5
	// itemCheckCallTimeout bounds one model call.
	itemCheckCallTimeout = 2 * time.Minute
	// itemCheckMaxTokens is the most output tokens a call may use.
	itemCheckMaxTokens = 16000
	// itemCheckMaxWait is the longest a changed item waits for its check,
	// however often it changes meanwhile.
	itemCheckMaxWait = 10 * time.Minute
	// itemCheckDefer is how long an item without an embedding waits.
	itemCheckDefer = 5 * time.Minute
	// itemCheckStoreDefer is how long a row waits after a store error.
	itemCheckStoreDefer = time.Minute
	// itemCheckPauseRetry is how long a paused worker waits before it probes.
	itemCheckPauseRetry = 2 * time.Minute
	// itemCheckLastErrorRunes caps the error kept on a queue row.
	itemCheckLastErrorRunes = 500

	pauseReasonNotConfigured = "not_configured"
	pauseReasonKeyUnreadable = "key_unreadable"
	pauseReasonUnavailable   = "unavailable"
)

// ItemCheckStore is the item-check queue and findings in Postgres.
type ItemCheckStore interface {
	MarkDue(ctx context.Context, ids []uuid.UUID, now time.Time, delay, maxWait time.Duration) error
	Claim(ctx context.Context, now, until time.Time, limit int) ([]model.ItemCheckClaim, error)
	Release(ctx context.Context, itemID uuid.UUID) error
	Defer(ctx context.Context, itemID uuid.UUID, next time.Time) error
	Retry(ctx context.Context, itemID uuid.UUID, seq int64, attempts int, next time.Time, lastErr string) error
	GiveUp(ctx context.Context, itemID uuid.UUID, seq int64, attempts int, lastErr string) error
	ItemState(ctx context.Context, itemID uuid.UUID) (string, error)
	CommentItem(ctx context.Context, commentID uuid.UUID) (uuid.UUID, error)
	Nearest(ctx context.Context, itemID uuid.UUID, limit int, openOnly bool) ([]uuid.UUID, bool, error)
	CheckItems(ctx context.Context, ids []uuid.UUID) ([]model.ItemCheckItem, error)
	ApplyCheck(ctx context.Context, a model.ItemCheckApply) error
	MarkChecked(ctx context.Context, itemID uuid.UUID, seq int64, now time.Time) error
	StopReporting(ctx context.Context, itemID uuid.UUID) error
	ForgetItem(ctx context.Context, itemID uuid.UUID) error
	FindingPartners(ctx context.Context, itemID uuid.UUID) ([]uuid.UUID, error)
	MarkAllOpenDue(ctx context.Context, now time.Time) (int64, error)
}

// ItemCheckModel is the one call the check makes (*modelprovider.Client).
type ItemCheckModel interface {
	JSON(ctx context.Context, req modelprovider.Request) (json.RawMessage, modelprovider.Usage, error)
}

// ItemCheckModelFactory builds the client from the stored setting, once a tick,
// and names the model for the input hash.
type ItemCheckModelFactory func(ctx context.Context) (ItemCheckModel, string, error)

// ItemCheckDeps is what ItemCheckService is built from.
type ItemCheckDeps struct {
	Store    ItemCheckStore
	Settings SystemSettingRepositoryInterface
	Model    ItemCheckModelFactory
	Delay    time.Duration    // 0 means DefaultItemCheckDelay
	Now      func() time.Time // nil means time.Now in UTC
}

// ItemCheckService queues work items for a check when they change, and runs
// the checks: it asks a model whether an open item duplicates, overlaps,
// conflicts with or has made stale another item, and keeps the findings.
type ItemCheckService struct {
	store    ItemCheckStore
	settings SystemSettingRepositoryInterface
	factory  ItemCheckModelFactory
	delay    time.Duration
	now      func() time.Time
}

// NewItemCheckService returns an ItemCheckService over the given dependencies.
func NewItemCheckService(d ItemCheckDeps) *ItemCheckService {
	now := d.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	delay := d.Delay
	if delay == 0 {
		delay = DefaultItemCheckDelay
	}
	return &ItemCheckService{store: d.Store, settings: d.Settings, factory: d.Model, delay: delay, now: now}
}

// itemChecksEnabled reads the feature switch: a missing, unreadable or
// unparsable setting means off.
func itemChecksEnabled(ctx context.Context, settings SystemSettingRepositoryInterface) bool {
	setting, err := settings.Get(ctx, model.SettingFeatureItemChecks)
	if err != nil {
		return false
	}
	var on bool
	if err := json.Unmarshal(setting.Value, &on); err != nil {
		return false
	}
	return on
}

// itemChecksStored reads the feature switch for a guard that must not guess:
// absent or not a JSON boolean is off, as itemChecksEnabled reads it, but a
// failure to read it is the error, since "off" would let the guard let through
// what it exists to stop.
func itemChecksStored(ctx context.Context, settings SystemSettingRepositoryInterface) (bool, error) {
	setting, err := settings.Get(ctx, model.SettingFeatureItemChecks)
	if errors.Is(err, model.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading the item checks setting: %w", err)
	}
	var on bool
	if err := json.Unmarshal(setting.Value, &on); err != nil {
		return false, nil
	}
	return on, nil
}

// readItemChecksPause reads the paused state the worker keeps; nil when the
// worker is not paused. An unparsable value reads as not paused.
func readItemChecksPause(ctx context.Context, settings SystemSettingRepositoryInterface) (*model.ItemChecksPause, error) {
	setting, err := settings.Get(ctx, model.SettingItemChecksStatus)
	if errors.Is(err, model.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the item checks status: %w", err)
	}
	var p model.ItemChecksPause
	if err := json.Unmarshal(setting.Value, &p); err != nil {
		return nil, nil
	}
	return &p, nil
}

// clearItemChecksPause removes the paused state; clearing one that is absent
// is not an error.
func clearItemChecksPause(ctx context.Context, settings SystemSettingRepositoryInterface) error {
	err := settings.Delete(ctx, model.SettingItemChecksStatus)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return fmt.Errorf("clearing the item checks status: %w", err)
	}
	return nil
}

func writeItemChecksPause(ctx context.Context, settings SystemSettingRepositoryInterface, p model.ItemChecksPause) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encoding the item checks status: %w", err)
	}
	if err := settings.Upsert(ctx, &model.SystemSetting{Key: model.SettingItemChecksStatus, Value: raw}); err != nil {
		return fmt.Errorf("writing the item checks status: %w", err)
	}
	return nil
}

// --- Marking ---

// markDue queues the items for a check after the service's delay.
func (s *ItemCheckService) markDue(ctx context.Context, ids []uuid.UUID) error {
	ids = distinctIDs(ids)
	if len(ids) == 0 {
		return nil
	}
	if err := s.store.MarkDue(ctx, ids, s.now(), s.delay, itemCheckMaxWait); err != nil {
		return fmt.Errorf("marking items due for a check: %w", err)
	}
	return nil
}

func distinctIDs(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// MarkDue queues exactly the given items for a check (the store keeps only the
// open ones). It does nothing while item checks are off.
func (s *ItemCheckService) MarkDue(ctx context.Context, itemIDs []uuid.UUID) error {
	if len(itemIDs) == 0 || !itemChecksEnabled(ctx, s.settings) {
		return nil
	}
	return s.markDue(ctx, itemIDs)
}

// EmbeddingsRebuilt queues every open item for a check, once the embedding
// backfill has finished: a check that ran while it was still running searched
// a partial or stale neighbour set. It does nothing while item checks are off.
// The unchanged-input skip keeps the checks that follow cheap, and a repeat is
// harmless.
func (s *ItemCheckService) EmbeddingsRebuilt(ctx context.Context) error {
	if !itemChecksEnabled(ctx, s.settings) {
		return nil
	}
	if _, err := s.store.MarkAllOpenDue(ctx, s.now()); err != nil {
		return fmt.Errorf("marking every open item due after the embedding backfill: %w", err)
	}
	return nil
}

// ItemChanged queues the checks an item's change calls for, once the item was
// indexed or deleted: an open item and its neighbours are checked again, a
// closed one stops reporting and its neighbours are checked again, a deleted
// one is forgotten. Everything that reported on, or was reported with, the item
// is checked again too.
func (s *ItemCheckService) ItemChanged(ctx context.Context, itemID uuid.UUID) error {
	if !itemChecksEnabled(ctx, s.settings) {
		return nil
	}
	state, err := s.store.ItemState(ctx, itemID)
	if err != nil {
		return fmt.Errorf("reading the state of item %s: %w", itemID, err)
	}
	switch state {
	case model.ItemCheckStateGone:
		partners, err := s.store.FindingPartners(ctx, itemID)
		if err != nil {
			return fmt.Errorf("reading the finding partners of item %s: %w", itemID, err)
		}
		if err := s.store.ForgetItem(ctx, itemID); err != nil {
			return fmt.Errorf("forgetting item %s: %w", itemID, err)
		}
		return s.markDue(ctx, partners)
	case model.ItemCheckStateClosed:
		partners, near, err := s.partnersAndNeighbours(ctx, itemID)
		if err != nil {
			return err
		}
		if err := s.store.StopReporting(ctx, itemID); err != nil {
			return fmt.Errorf("stopping item %s reporting: %w", itemID, err)
		}
		return s.markDue(ctx, append(near, partners...))
	case model.ItemCheckStateOpen:
		partners, near, err := s.partnersAndNeighbours(ctx, itemID)
		if err != nil {
			return err
		}
		ids := append([]uuid.UUID{itemID}, near...)
		return s.markDue(ctx, append(ids, partners...))
	default:
		// The store answers open, closed or gone; anything else is a bug that
		// queueing or forgetting the item would hide.
		return fmt.Errorf("item %s is in the unknown state %q", itemID, state)
	}
}

func (s *ItemCheckService) partnersAndNeighbours(ctx context.Context, itemID uuid.UUID) (partners, near []uuid.UUID, err error) {
	partners, err = s.store.FindingPartners(ctx, itemID)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the finding partners of item %s: %w", itemID, err)
	}
	near, _, err = s.store.Nearest(ctx, itemID, itemCheckCandidates, true)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the items nearest to item %s: %w", itemID, err)
	}
	return partners, near, nil
}

// CommentChanged is ItemChanged for the item a comment belongs to. A comment
// that no longer exists is not an error.
func (s *ItemCheckService) CommentChanged(ctx context.Context, commentID uuid.UUID) error {
	if !itemChecksEnabled(ctx, s.settings) {
		return nil
	}
	itemID, err := s.store.CommentItem(ctx, commentID)
	if errors.Is(err, model.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("finding the item of comment %s: %w", commentID, err)
	}
	return s.ItemChanged(ctx, itemID)
}

// --- The tick ---

// Advance is the item_check.run worker's tick. It does nothing while item
// checks are off or paused. Otherwise it claims due items, up to four at a
// time, and checks each against the model until nothing is due or the budget
// is spent. After a pause's retry time it probes: one item at a time, until a
// call succeeds.
func (s *ItemCheckService) Advance(ctx context.Context) error {
	if !itemChecksEnabled(ctx, s.settings) {
		return nil
	}
	paused, err := readItemChecksPause(ctx, s.settings)
	if err != nil {
		return err
	}
	if paused != nil && s.now().Before(paused.RetryAt) {
		return nil
	}

	client, modelName, err := s.factory(ctx)
	switch {
	case errors.Is(err, modelprovider.ErrNotConfigured):
		s.pause(ctx, paused, pauseReasonNotConfigured, "No model provider is configured.")
		return nil
	case errors.Is(err, modelprovider.ErrKeyUnreadable):
		s.pause(ctx, paused, pauseReasonKeyUnreadable, "The stored model provider key cannot be decrypted.")
		return nil
	case err != nil:
		return fmt.Errorf("building the item check model client: %w", err)
	}

	t := &itemCheckTick{s: s, client: client, modelName: modelName}
	start := s.now()
	for ctx.Err() == nil && s.now().Sub(start) < itemCheckBudget {
		if !itemChecksEnabled(ctx, s.settings) {
			break
		}
		limit := itemCheckConcurrency
		if paused != nil {
			limit = 1
		}
		claims, err := s.store.Claim(ctx, s.now(), s.now().Add(itemCheckLease), limit)
		if err != nil {
			return fmt.Errorf("claiming items to check: %w", err)
		}
		if len(claims) == 0 {
			if paused != nil {
				// Nothing waits on the provider.
				s.clearPause(ctx)
			}
			break
		}
		failure, succeeded := t.runBatch(ctx, claims)
		if failure != nil {
			s.pause(ctx, paused, failure.reason, failure.message)
			break
		}
		if succeeded && paused != nil {
			s.clearPause(ctx)
			paused = nil
		}
	}
	return t.firstStoreErr
}

// pause records that the model cannot be called, keeping the start of an
// existing pause. A failure to write it is logged: the next tick finds no pause
// and fails the same way.
func (s *ItemCheckService) pause(ctx context.Context, existing *model.ItemChecksPause, reason, message string) {
	now := s.now().UTC()
	since := now
	if existing != nil && !existing.Since.IsZero() {
		since = existing.Since
	}
	p := model.ItemChecksPause{Reason: reason, Message: message, Since: since, RetryAt: now.Add(itemCheckPauseRetry)}
	if err := writeItemChecksPause(context.WithoutCancel(ctx), s.settings, p); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("item checks: recording the pause failed")
		return
	}
	log.Ctx(ctx).Warn().Str("reason", reason).Msg("item checks: paused")
}

func (s *ItemCheckService) clearPause(ctx context.Context) {
	if err := clearItemChecksPause(context.WithoutCancel(ctx), s.settings); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("item checks: clearing the pause failed")
		return
	}
	log.Ctx(ctx).Info().Msg("item checks: resumed")
}

// providerFailure is a failure every call would share.
type providerFailure struct{ reason, message string }

// itemCheckTick is the state of one Advance tick.
type itemCheckTick struct {
	s         *ItemCheckService
	client    ItemCheckModel
	modelName string

	// providerDown is set by the first provider-level failure: checks that have
	// not started their call yet are released instead.
	providerDown atomic.Bool

	mu            sync.Mutex
	failure       *providerFailure
	succeeded     bool
	firstStoreErr error
}

// runBatch checks the claimed rows at once and waits for all of them.
func (t *itemCheckTick) runBatch(ctx context.Context, claims []model.ItemCheckClaim) (*providerFailure, bool) {
	t.failure, t.succeeded = nil, false
	var wg sync.WaitGroup
	for _, c := range claims {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t.checkOne(ctx, c)
		}()
	}
	wg.Wait()
	return t.failure, t.succeeded
}

// Outcomes of a check, as logged.
const (
	outcomeApplied   = "applied"
	outcomeUnchanged = "unchanged"
	outcomeNoInput   = "no_input"
	outcomeDeferred  = "deferred"
	outcomeClosed    = "closed"
	outcomeGone      = "gone"
	outcomeRetry     = "retry"
	outcomeGaveUp    = "gave_up"
	outcomePaused    = "paused"
	outcomeReleased  = "released"
	outcomeShutdown  = "shutdown"
	outcomeStoreErr  = "store_error"
)

// checkOne runs one claimed row's check and settles the row whatever happens.
func (t *itemCheckTick) checkOne(ctx context.Context, c model.ItemCheckClaim) {
	s := t.s
	outcome, usage, err := t.check(ctx, c)
	if err != nil {
		if ctx.Err() != nil {
			// A shutdown cut a store call short; the row goes back to the queue.
			outcome = outcomeShutdown
			t.release(ctx, c.WorkItemID)
		} else {
			outcome = outcomeStoreErr
			log.Ctx(ctx).Error().Err(err).Str("item_id", c.WorkItemID.String()).Msg("item checks: a check failed in the store")
			t.mu.Lock()
			if t.firstStoreErr == nil {
				t.firstStoreErr = err
			}
			t.mu.Unlock()
			next := s.now().Add(itemCheckStoreDefer)
			if derr := s.store.Defer(context.WithoutCancel(ctx), c.WorkItemID, next); derr != nil {
				log.Ctx(ctx).Error().Err(derr).Str("item_id", c.WorkItemID.String()).Msg("item checks: deferring the row failed; its lease will expire")
			}
		}
	}
	log.Ctx(ctx).Debug().Str("item_id", c.WorkItemID.String()).Str("outcome", outcome).
		Int64("input_tokens", usage.InputTokens).Int64("output_tokens", usage.OutputTokens).
		Msg("item checks: check finished")
}

func (t *itemCheckTick) release(ctx context.Context, id uuid.UUID) {
	if err := t.s.store.Release(context.WithoutCancel(ctx), id); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("item_id", id.String()).Msg("item checks: releasing the row failed; its lease will expire")
	}
}

// check does one row's work. A non-nil error is a store error the caller
// defers the row for; every other outcome has settled the row already.
func (t *itemCheckTick) check(ctx context.Context, c model.ItemCheckClaim) (string, modelprovider.Usage, error) {
	s := t.s
	var usage modelprovider.Usage
	id := c.WorkItemID

	subjects, err := s.store.CheckItems(ctx, []uuid.UUID{id})
	if err != nil {
		return "", usage, fmt.Errorf("loading item %s: %w", id, err)
	}
	if len(subjects) == 0 {
		if err := s.store.ForgetItem(ctx, id); err != nil {
			return "", usage, fmt.Errorf("forgetting item %s: %w", id, err)
		}
		return outcomeGone, usage, nil
	}
	subject := subjects[0]
	if !subject.Open() {
		if err := s.store.StopReporting(ctx, id); err != nil {
			return "", usage, fmt.Errorf("stopping item %s reporting: %w", id, err)
		}
		return outcomeClosed, usage, nil
	}

	nearIDs, embedded, err := s.store.Nearest(ctx, id, itemCheckCandidates, false)
	if err != nil {
		return "", usage, fmt.Errorf("reading the items nearest to item %s: %w", id, err)
	}
	if !embedded {
		if err := s.store.Defer(ctx, id, s.now().Add(itemCheckDefer)); err != nil {
			return "", usage, fmt.Errorf("deferring item %s: %w", id, err)
		}
		return outcomeDeferred, usage, nil
	}
	var candidates []model.ItemCheckItem
	if len(nearIDs) > 0 {
		candidates, err = s.store.CheckItems(ctx, nearIDs)
		if err != nil {
			return "", usage, fmt.Errorf("loading the candidates of item %s: %w", id, err)
		}
	}

	user := buildItemCheckUserMessage(subject, candidates)
	hash := itemCheckInputHash(itemCheckSystemPrompt, t.modelName, user)
	if hash == c.InputHash {
		// ApplyCheck replaces what the subject reports, so a skip must not use it.
		if err := s.store.MarkChecked(ctx, id, c.Seq, s.now()); err != nil {
			return "", usage, fmt.Errorf("marking item %s checked: %w", id, err)
		}
		return outcomeUnchanged, usage, nil
	}
	apply := model.ItemCheckApply{SubjectID: id, Seq: c.Seq, InputHash: hash, Findings: []model.ItemFindingUpsert{}}
	if len(candidates) == 0 && len(subject.Comments) == 0 {
		return outcomeNoInput, usage, t.apply(ctx, apply)
	}

	if t.providerDown.Load() {
		if err := s.store.Release(ctx, id); err != nil {
			return "", usage, fmt.Errorf("releasing item %s: %w", id, err)
		}
		return outcomeReleased, usage, nil
	}

	callCtx, cancel := context.WithTimeout(ctx, itemCheckCallTimeout)
	raw, usage, err := t.client.JSON(callCtx, modelprovider.Request{
		System:    itemCheckSystemPrompt,
		User:      user,
		Schema:    itemCheckSchema(),
		MaxTokens: itemCheckMaxTokens,
	})
	cancel()
	if err != nil {
		return t.callFailed(ctx, c, usage, err)
	}

	findings, perr := parseItemCheckFindings(raw, subject, candidates)
	if perr != nil {
		return t.spendAttempt(ctx, c, usage, perr)
	}
	apply.Findings = findings
	if err := t.apply(ctx, apply); err != nil {
		return t.applyFailed(ctx, c, usage, err)
	}
	t.mu.Lock()
	t.succeeded = true
	t.mu.Unlock()
	return outcomeApplied, usage, nil
}

func (t *itemCheckTick) apply(ctx context.Context, a model.ItemCheckApply) error {
	if a.Now.IsZero() {
		a.Now = t.s.now()
	}
	if err := t.s.store.ApplyCheck(ctx, a); err != nil {
		return fmt.Errorf("applying the check of item %s: %w", a.SubjectID, err)
	}
	return nil
}

// callFailed settles a row whose model call failed.
func (t *itemCheckTick) callFailed(ctx context.Context, c model.ItemCheckClaim, usage modelprovider.Usage, err error) (string, modelprovider.Usage, error) {
	var perr *modelprovider.Error
	isProvider := errors.As(err, &perr)
	switch {
	case ctx.Err() != nil:
		// The worker is shutting down, not the provider failing.
		t.release(ctx, c.WorkItemID)
		return outcomeShutdown, usage, nil
	case isProvider && perr.ProviderLevel():
		t.providerFailed(string(perr.Kind), perr.Message)
	case !isProvider && errors.Is(err, context.DeadlineExceeded):
		// The call outlived its own deadline while the tick was live.
		t.providerFailed(pauseReasonUnavailable, "A call to the model provider timed out.")
	default:
		return t.spendAttempt(ctx, c, usage, err)
	}
	if rerr := t.s.store.Release(context.WithoutCancel(ctx), c.WorkItemID); rerr != nil {
		return "", usage, fmt.Errorf("releasing item %s: %w", c.WorkItemID, rerr)
	}
	return outcomePaused, usage, nil
}

// applyFailed settles a row whose model call succeeded but whose result the
// store would not take. The call was paid for and the next claim would pay again
// (the hash is stored only by a successful apply), so this is the item's own
// failure: it spends an attempt, and Advance still returns the store error. A
// shutdown that cut the store call short is not a failure, and goes back to the
// caller as the store error it is.
func (t *itemCheckTick) applyFailed(ctx context.Context, c model.ItemCheckClaim, usage modelprovider.Usage, err error) (string, modelprovider.Usage, error) {
	if ctx.Err() != nil {
		return "", usage, err
	}
	log.Ctx(ctx).Error().Err(err).Str("item_id", c.WorkItemID.String()).Msg("item checks: the store refused a check's result")
	t.mu.Lock()
	if t.firstStoreErr == nil {
		t.firstStoreErr = err
	}
	t.mu.Unlock()
	return t.spendAttempt(ctx, c, usage, err)
}

// providerFailed records the first provider-level failure of the batch and
// tells the checks that have not called the model yet to stand down.
func (t *itemCheckTick) providerFailed(reason, message string) {
	t.providerDown.Store(true)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.failure == nil {
		t.failure = &providerFailure{reason: reason, message: message}
	}
}

// spendAttempt counts a failure of this one item: it is retried after a
// backoff, or left alone once it has failed too often.
func (t *itemCheckTick) spendAttempt(ctx context.Context, c model.ItemCheckClaim, usage modelprovider.Usage, cause error) (string, modelprovider.Usage, error) {
	s := t.s
	attempts := c.Attempts + 1
	lastErr := cutRunes(strings.ReplaceAll(cause.Error(), "\x00", ""), itemCheckLastErrorRunes)
	delay, giveUp := retryDelay(attempts)
	if giveUp {
		if err := s.store.GiveUp(ctx, c.WorkItemID, c.Seq, attempts, lastErr); err != nil {
			return "", usage, fmt.Errorf("giving up on item %s: %w", c.WorkItemID, err)
		}
		return outcomeGaveUp, usage, nil
	}
	if err := s.store.Retry(ctx, c.WorkItemID, c.Seq, attempts, s.now().Add(delay), lastErr); err != nil {
		return "", usage, fmt.Errorf("scheduling a retry of item %s: %w", c.WorkItemID, err)
	}
	return outcomeRetry, usage, nil
}
