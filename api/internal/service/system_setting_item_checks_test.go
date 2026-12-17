package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
)

// fakeItemCheckQueue is the ItemCheckQueue SystemSettingService writes to and
// reads from; every call is counted.
type fakeItemCheckQueue struct {
	markCalls  int
	countCalls int
	markNow    time.Time
	waiting    int
	markErr    error
	countErr   error
}

func (f *fakeItemCheckQueue) MarkAllOpenDue(_ context.Context, now time.Time) (int64, error) {
	f.markCalls++
	f.markNow = now
	return int64(f.waiting), f.markErr
}

func (f *fakeItemCheckQueue) CountWaiting(_ context.Context) (int, error) {
	f.countCalls++
	return f.waiting, f.countErr
}

// changeRecorder records every onChange call, in order.
type changeRecorder struct {
	mu   sync.Mutex
	keys []string
}

func (c *changeRecorder) record(_ context.Context, key string, _ json.RawMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keys = append(c.keys, key)
}

func (c *changeRecorder) saw(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, k := range c.keys {
		if k == key {
			n++
		}
	}
	return n
}

// itemChecksFixture is a service over the in-memory repository with a queue.
type itemChecksFixture struct {
	svc     *SystemSettingService
	repo    *mockSystemSettingRepo
	queue   *fakeItemCheckQueue
	changes *changeRecorder
}

func newItemChecksFixture() *itemChecksFixture {
	svc, repo := newTestSystemSettingService()
	f := &itemChecksFixture{svc: svc, repo: repo, queue: &fakeItemCheckQueue{}, changes: &changeRecorder{}}
	svc.SetItemChecks(f.queue)
	svc.SetOnChange(f.changes.record)
	return f
}

func (f *itemChecksFixture) put(key, value string) {
	f.repo.settings[key] = &model.SystemSetting{Key: key, Value: json.RawMessage(value)}
}

// prerequisites stores semantic search on and a model provider holding a key.
func (f *itemChecksFixture) prerequisites() {
	f.put(model.SettingFeatureSemanticSearch, `true`)
	f.put(model.SettingModelProvider, `{"provider":"anthropic","model":"claude-haiku-5-5","api_key":"ciphertext"}`)
}

func (f *itemChecksFixture) stored(key string) string {
	if s, ok := f.repo.settings[key]; ok {
		return string(s.Value)
	}
	return "<absent>"
}

func (f *itemChecksFixture) turnOn(t *testing.T) {
	t.Helper()
	f.prerequisites()
	if _, err := f.svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`)); err != nil {
		t.Fatalf("turning item checks on: %v", err)
	}
	f.queue.markCalls = 0
	f.changes.keys = nil
}

func requireKeyedError(t *testing.T, err error, key string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got no error, want %s", key)
	}
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("error %v is not a validation error", err)
	}
	var keyed *model.KeyedError
	if !errors.As(err, &keyed) || keyed.Key != key {
		t.Fatalf("error %v, want key %q", err, key)
	}
}

const pauseJSON = `{"reason":"key_rejected","message":"The provider rejected the key.","since":"2026-12-13T10:00:00Z","retry_at":"2026-12-13T10:02:00Z"}`

func TestSetItemChecks_NeedsSemanticSearch(t *testing.T) {
	for name, stored := range map[string]string{"absent": "", "off": `false`} {
		t.Run(name, func(t *testing.T) {
			f := newItemChecksFixture()
			f.prerequisites()
			delete(f.repo.settings, model.SettingFeatureSemanticSearch)
			if stored != "" {
				f.put(model.SettingFeatureSemanticSearch, stored)
			}
			_, err := f.svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`))
			requireKeyedError(t, err, "item_checks_needs_semantic_search")
			if got := f.stored(model.SettingFeatureItemChecks); got != "<absent>" {
				t.Fatalf("item checks stored as %s", got)
			}
			if f.queue.markCalls != 0 {
				t.Fatalf("backfill ran %d times", f.queue.markCalls)
			}
		})
	}
}

func TestSetItemChecks_NeedsModelKey(t *testing.T) {
	for name, stored := range map[string]string{"absent": "", "empty key": `{"provider":"anthropic","api_key":""}`} {
		t.Run(name, func(t *testing.T) {
			f := newItemChecksFixture()
			f.put(model.SettingFeatureSemanticSearch, `true`)
			if stored != "" {
				f.put(model.SettingModelProvider, stored)
			}
			_, err := f.svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`))
			requireKeyedError(t, err, "item_checks_needs_model_key")
			if got := f.stored(model.SettingFeatureItemChecks); got != "<absent>" {
				t.Fatalf("item checks stored as %s", got)
			}
			if f.queue.markCalls != 0 {
				t.Fatalf("backfill ran %d times", f.queue.markCalls)
			}
		})
	}
}

func TestSetItemChecks_ValueMustBeBoolean(t *testing.T) {
	for _, v := range []string{`"yes"`, `1`, `null`, `{}`} {
		f := newItemChecksFixture()
		f.prerequisites()
		_, err := f.svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(v))
		if err == nil {
			t.Fatalf("value %s: no error", v)
		}
		requireKeyedError(t, err, "item_checks_value_invalid")
		if got := f.stored(model.SettingFeatureItemChecks); got != "<absent>" {
			t.Fatalf("value %s: stored as %s", v, got)
		}
	}
}

func TestSetItemChecks_OnBackfillsAndClearsPause(t *testing.T) {
	f := newItemChecksFixture()
	f.prerequisites()
	f.put(model.SettingItemChecksStatus, pauseJSON)
	before := time.Now().UTC()

	if _, err := f.svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	if f.queue.markCalls != 1 {
		t.Fatalf("MarkAllOpenDue called %d times, want 1", f.queue.markCalls)
	}
	if f.queue.markNow.Before(before) || f.queue.markNow.Location() != time.UTC {
		t.Fatalf("backfill time %v is not a fresh UTC time", f.queue.markNow)
	}
	if got := f.stored(model.SettingItemChecksStatus); got != "<absent>" {
		t.Fatalf("pause still stored: %s", got)
	}
	if got := f.stored(model.SettingFeatureItemChecks); got != "true" {
		t.Fatalf("item checks stored as %s", got)
	}
	if f.changes.saw(model.SettingFeatureItemChecks) != 1 {
		t.Fatalf("onChange keys = %v", f.changes.keys)
	}
}

func TestSetItemChecks_OnWithoutQueueStillTurnsOn(t *testing.T) {
	svc, repo := newTestSystemSettingService()
	repo.settings[model.SettingFeatureSemanticSearch] = &model.SystemSetting{Key: model.SettingFeatureSemanticSearch, Value: json.RawMessage(`true`)}
	repo.settings[model.SettingModelProvider] = &model.SystemSetting{Key: model.SettingModelProvider, Value: json.RawMessage(`{"api_key":"c"}`)}
	if _, err := svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	if string(repo.settings[model.SettingFeatureItemChecks].Value) != "true" {
		t.Fatal("item checks not on")
	}
}

func TestSetItemChecks_OnTwiceBackfillsOnce(t *testing.T) {
	f := newItemChecksFixture()
	f.prerequisites()
	for i := 0; i < 2; i++ {
		if _, err := f.svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`)); err != nil {
			t.Fatal(err)
		}
	}
	if f.queue.markCalls != 1 {
		t.Fatalf("MarkAllOpenDue called %d times, want 1", f.queue.markCalls)
	}
	// A pause the worker wrote while it is on stays: setting true again changes nothing.
	f.put(model.SettingItemChecksStatus, pauseJSON)
	if _, err := f.svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	if got := f.stored(model.SettingItemChecksStatus); got == "<absent>" {
		t.Fatal("setting true while on cleared the pause")
	}
}

func TestSetItemChecks_BackfillErrorLeavesItOff(t *testing.T) {
	f := newItemChecksFixture()
	f.prerequisites()
	f.put(model.SettingItemChecksStatus, pauseJSON)
	f.queue.markErr = errors.New("db down")

	_, err := f.svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`))
	if err == nil || !errors.Is(err, f.queue.markErr) {
		t.Fatalf("error = %v, want the backfill's", err)
	}
	if got := f.stored(model.SettingFeatureItemChecks); got != "<absent>" {
		t.Fatalf("item checks stored as %s", got)
	}
	if got := f.stored(model.SettingItemChecksStatus); got == "<absent>" {
		t.Fatal("a failed turn-on cleared the pause")
	}
	if len(f.changes.keys) != 0 {
		t.Fatalf("onChange saw %v", f.changes.keys)
	}
}

func TestSetItemChecks_OffNeedsNothing(t *testing.T) {
	f := newItemChecksFixture()
	f.put(model.SettingFeatureItemChecks, `true`)
	if _, err := f.svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`false`)); err != nil {
		t.Fatal(err)
	}
	if got := f.stored(model.SettingFeatureItemChecks); got != "false" {
		t.Fatalf("stored as %s", got)
	}
	if f.queue.markCalls != 0 || f.queue.countCalls != 0 {
		t.Fatalf("queue touched: mark %d, count %d", f.queue.markCalls, f.queue.countCalls)
	}
	if f.changes.saw(model.SettingFeatureItemChecks) != 1 {
		t.Fatalf("onChange keys = %v", f.changes.keys)
	}
}

func TestSetItemChecks_DeleteIsOff(t *testing.T) {
	f := newItemChecksFixture()
	f.put(model.SettingFeatureItemChecks, `true`)
	if err := f.svc.Delete(context.Background(), adminInfo(), model.SettingFeatureItemChecks); err != nil {
		t.Fatal(err)
	}
	if got := f.stored(model.SettingFeatureItemChecks); got != "<absent>" {
		t.Fatalf("stored as %s", got)
	}
	if f.queue.markCalls != 0 {
		t.Fatal("deleting the switch backfilled")
	}
	if f.changes.saw(model.SettingFeatureItemChecks) != 1 {
		t.Fatalf("onChange keys = %v", f.changes.keys)
	}
}

func TestSetItemChecks_NonAdminForbidden(t *testing.T) {
	f := newItemChecksFixture()
	f.prerequisites()
	_, err := f.svc.Set(context.Background(), userInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`))
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("error = %v, want ErrForbidden", err)
	}
	if f.queue.markCalls != 0 || f.stored(model.SettingFeatureItemChecks) != "<absent>" {
		t.Fatal("a non-admin changed something")
	}
}

func TestSemanticSearchOff_TurnsItemChecksOff(t *testing.T) {
	cases := map[string]func(f *itemChecksFixture) error{
		"set false": func(f *itemChecksFixture) error {
			_, err := f.svc.Set(context.Background(), adminInfo(), model.SettingFeatureSemanticSearch, json.RawMessage(`false`))
			return err
		},
		"delete": func(f *itemChecksFixture) error {
			return f.svc.Delete(context.Background(), adminInfo(), model.SettingFeatureSemanticSearch)
		},
	}
	for name, off := range cases {
		t.Run(name+" with item checks on", func(t *testing.T) {
			f := newItemChecksFixture()
			f.turnOn(t)
			if err := off(f); err != nil {
				t.Fatal(err)
			}
			if got := f.stored(model.SettingFeatureItemChecks); got != "false" {
				t.Fatalf("item checks stored as %s", got)
			}
			if f.changes.saw(model.SettingFeatureSemanticSearch) != 1 || f.changes.saw(model.SettingFeatureItemChecks) != 1 {
				t.Fatalf("onChange keys = %v", f.changes.keys)
			}
		})
		t.Run(name+" with item checks off", func(t *testing.T) {
			f := newItemChecksFixture()
			f.put(model.SettingFeatureSemanticSearch, `true`)
			if err := off(f); err != nil {
				t.Fatal(err)
			}
			if got := f.stored(model.SettingFeatureItemChecks); got != "<absent>" {
				t.Fatalf("item checks written: %s", got)
			}
			if f.changes.saw(model.SettingFeatureItemChecks) != 0 {
				t.Fatalf("onChange keys = %v", f.changes.keys)
			}
		})
	}
}

func TestSemanticSearchOn_LeavesItemChecksAlone(t *testing.T) {
	f := newItemChecksFixture()
	f.put(model.SettingOllamaAvailable, `true`)
	f.put(model.SettingFeatureItemChecks, `true`)
	if _, err := f.svc.Set(context.Background(), adminInfo(), model.SettingFeatureSemanticSearch, json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	if got := f.stored(model.SettingFeatureItemChecks); got != "true" {
		t.Fatalf("item checks stored as %s", got)
	}
}

// failingUpsertRepo fails the upsert of one key.
type failingUpsertRepo struct {
	*mockSystemSettingRepo
	failKey string
}

func (r failingUpsertRepo) Upsert(ctx context.Context, s *model.SystemSetting) error {
	if s.Key == r.failKey {
		return errors.New("write failed")
	}
	return r.mockSystemSettingRepo.Upsert(ctx, s)
}

func TestSemanticSearchOff_ItemChecksWriteFailureIsReturned(t *testing.T) {
	repo := failingUpsertRepo{mockSystemSettingRepo: newMockSystemSettingRepo(), failKey: model.SettingFeatureItemChecks}
	svc := NewSystemSettingService(repo)
	repo.settings[model.SettingFeatureSemanticSearch] = &model.SystemSetting{Key: model.SettingFeatureSemanticSearch, Value: json.RawMessage(`true`)}
	repo.settings[model.SettingFeatureItemChecks] = &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`true`)}

	_, err := svc.Set(context.Background(), adminInfo(), model.SettingFeatureSemanticSearch, json.RawMessage(`false`))
	if err == nil {
		t.Fatal("a failed item checks write was swallowed")
	}
	if got := string(repo.settings[model.SettingFeatureSemanticSearch].Value); got != "false" {
		t.Fatalf("semantic search stored as %s", got)
	}
}

// failingGetRepo fails the read of one key, as a database error would.
type failingGetRepo struct {
	*mockSystemSettingRepo
	failKey string
}

func (r failingGetRepo) Get(ctx context.Context, key string) (*model.SystemSetting, error) {
	if key == r.failKey {
		return nil, errors.New("read failed")
	}
	return r.mockSystemSettingRepo.Get(ctx, key)
}

// A failed read of the switch must not read as "off": the model provider stays
// stored, and the cascade reports the failure instead of leaving item checks on
// with semantic search off.
func TestDeleteModelProvider_RefusesWhenTheSwitchCannotBeRead(t *testing.T) {
	repo := failingGetRepo{mockSystemSettingRepo: newMockSystemSettingRepo(), failKey: model.SettingFeatureItemChecks}
	svc := NewSystemSettingService(repo)
	repo.settings[model.SettingModelProvider] = &model.SystemSetting{Key: model.SettingModelProvider, Value: json.RawMessage(`{"api_key":"ciphertext"}`)}
	repo.settings[model.SettingFeatureItemChecks] = &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`true`)}

	err := svc.DeleteModelProvider(context.Background(), adminInfo())
	if err == nil {
		t.Fatal("the key was removed although the switch could not be read")
	}
	if errors.Is(err, model.ErrValidation) {
		t.Fatalf("error %v is the model_provider_in_use refusal; a failed read is a server error", err)
	}
	if _, ok := repo.settings[model.SettingModelProvider]; !ok {
		t.Fatal("the model provider was deleted")
	}
}

func TestSemanticSearchOff_ReportsAFailedReadOfTheSwitch(t *testing.T) {
	for name, off := range map[string]func(svc *SystemSettingService) error{
		"set false": func(svc *SystemSettingService) error {
			_, err := svc.Set(context.Background(), adminInfo(), model.SettingFeatureSemanticSearch, json.RawMessage(`false`))
			return err
		},
		"delete": func(svc *SystemSettingService) error {
			return svc.Delete(context.Background(), adminInfo(), model.SettingFeatureSemanticSearch)
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo := failingGetRepo{mockSystemSettingRepo: newMockSystemSettingRepo(), failKey: model.SettingFeatureItemChecks}
			svc := NewSystemSettingService(repo)
			repo.settings[model.SettingFeatureSemanticSearch] = &model.SystemSetting{Key: model.SettingFeatureSemanticSearch, Value: json.RawMessage(`true`)}
			repo.settings[model.SettingFeatureItemChecks] = &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`true`)}

			if err := off(svc); err == nil {
				t.Fatal("a failed read of the item checks switch was read as off and swallowed")
			}
			// The switch is read before semantic search is written, so a refusal
			// leaves both as they were.
			if _, ok := repo.settings[model.SettingFeatureSemanticSearch]; !ok || string(repo.settings[model.SettingFeatureSemanticSearch].Value) != "true" {
				t.Fatal("semantic search was changed although the switch could not be read")
			}
		})
	}
}

// A failed read of the switch while turning it on is an error, not "off": off
// would run the backfill and clear the pause for a switch that may already be on.
func TestSetItemChecks_OnWithUnreadableSwitchIsAnError(t *testing.T) {
	repo := failingGetRepo{mockSystemSettingRepo: newMockSystemSettingRepo(), failKey: model.SettingFeatureItemChecks}
	svc := NewSystemSettingService(repo)
	queue := &fakeItemCheckQueue{}
	svc.SetItemChecks(queue)
	repo.settings[model.SettingFeatureSemanticSearch] = &model.SystemSetting{Key: model.SettingFeatureSemanticSearch, Value: json.RawMessage(`true`)}
	repo.settings[model.SettingModelProvider] = &model.SystemSetting{Key: model.SettingModelProvider, Value: json.RawMessage(`{"api_key":"c"}`)}
	repo.settings[model.SettingItemChecksStatus] = &model.SystemSetting{Key: model.SettingItemChecksStatus, Value: json.RawMessage(pauseJSON)}

	_, err := svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`))
	if err == nil || errors.Is(err, model.ErrValidation) {
		t.Fatalf("error = %v, want a server error", err)
	}
	if queue.markCalls != 0 {
		t.Fatalf("backfill ran %d times", queue.markCalls)
	}
	if _, ok := repo.settings[model.SettingItemChecksStatus]; !ok {
		t.Fatal("the pause was cleared")
	}
	if _, ok := repo.settings[model.SettingFeatureItemChecks]; ok {
		t.Fatal("item checks was stored")
	}
}

// semanticSearchFlipRepo reads semantic search as stored until it has been read
// readsBeforeFlip times, and as off after.
type semanticSearchFlipRepo struct {
	*mockSystemSettingRepo
	readsBeforeFlip int
	reads           int
}

func (r *semanticSearchFlipRepo) Get(ctx context.Context, key string) (*model.SystemSetting, error) {
	if key == model.SettingFeatureSemanticSearch {
		r.reads++
		if r.reads > r.readsBeforeFlip {
			return &model.SystemSetting{Key: key, Value: json.RawMessage(`false`)}, nil
		}
	}
	return r.mockSystemSettingRepo.Get(ctx, key)
}

// scriptedReadRepo answers the nth read of one key (counting from 1) from
// script, which returns nil, nil to let the stored value through.
type scriptedReadRepo struct {
	*mockSystemSettingRepo
	key    string
	script func(n int) (*model.SystemSetting, error)
	reads  int
}

func (r *scriptedReadRepo) Get(ctx context.Context, key string) (*model.SystemSetting, error) {
	if key == r.key {
		r.reads++
		if s, err := r.script(r.reads); s != nil || err != nil {
			return s, err
		}
	}
	return r.mockSystemSettingRepo.Get(ctx, key)
}

// itemChecksReadAs scripts the reads of the item checks switch: the first
// answers off, the second what the test passes.
func itemChecksReadAs(second *model.SystemSetting, secondErr error) func(n int) (*model.SystemSetting, error) {
	return func(n int) (*model.SystemSetting, error) {
		switch n {
		case 1:
			return &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`false`)}, nil
		case 2:
			return second, secondErr
		}
		return nil, nil
	}
}

// Another admin may turn item checks on between the read that fails fast and
// the cascade, so the cascade decides on a second read.
func TestSemanticSearchOff_CascadeReadsTheSwitchAfterTheWrite(t *testing.T) {
	on := &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`true`)}
	for name, tc := range map[string]struct {
		second    *model.SystemSetting
		secondErr error
	}{
		"turned on in between":       {second: on},
		"second read fails":          {secondErr: errors.New("read failed")},
		"still off after both reads": {second: &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`false`)}},
	} {
		for _, via := range []string{"set false", "delete"} {
			t.Run(name+" "+via, func(t *testing.T) {
				repo := &scriptedReadRepo{mockSystemSettingRepo: newMockSystemSettingRepo(), key: model.SettingFeatureItemChecks, script: itemChecksReadAs(tc.second, tc.secondErr)}
				svc := NewSystemSettingService(repo)
				repo.settings[model.SettingFeatureSemanticSearch] = &model.SystemSetting{Key: model.SettingFeatureSemanticSearch, Value: json.RawMessage(`true`)}
				var err error
				if via == "set false" {
					_, err = svc.Set(context.Background(), adminInfo(), model.SettingFeatureSemanticSearch, json.RawMessage(`false`))
				} else {
					err = svc.Delete(context.Background(), adminInfo(), model.SettingFeatureSemanticSearch)
				}
				if err != nil {
					t.Fatal(err)
				}
				_, stored := repo.settings[model.SettingFeatureItemChecks]
				wantOff := tc.second != nil && string(tc.second.Value) == "true" || tc.secondErr != nil
				if wantOff && (!stored || string(repo.settings[model.SettingFeatureItemChecks].Value) != "false") {
					t.Fatalf("item checks stored as %v, want false: semantic search is off", repo.settings[model.SettingFeatureItemChecks])
				}
				if !wantOff && stored {
					t.Fatal("item checks was written although it read off")
				}
			})
		}
	}
}

// A failed re-read of semantic search after item checks was stored on is a
// server error, and item checks goes back off.
func TestSetItemChecks_OnWithUnreadableSemanticSearchRecheckIsAServerError(t *testing.T) {
	repo := &scriptedReadRepo{mockSystemSettingRepo: newMockSystemSettingRepo(), key: model.SettingFeatureSemanticSearch, script: func(n int) (*model.SystemSetting, error) {
		if n > 1 {
			return nil, errors.New("read failed")
		}
		return nil, nil
	}}
	svc := NewSystemSettingService(repo)
	repo.settings[model.SettingFeatureSemanticSearch] = &model.SystemSetting{Key: model.SettingFeatureSemanticSearch, Value: json.RawMessage(`true`)}
	repo.settings[model.SettingModelProvider] = &model.SystemSetting{Key: model.SettingModelProvider, Value: json.RawMessage(`{"api_key":"c"}`)}

	_, err := svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`))
	if err == nil || errors.Is(err, model.ErrValidation) {
		t.Fatalf("error = %v, want a server error", err)
	}
	if got := string(repo.settings[model.SettingFeatureItemChecks].Value); got != "false" {
		t.Fatalf("item checks stored as %s", got)
	}
}

func TestSetItemChecks_OnLosesToSemanticSearchTurnedOffMeanwhile(t *testing.T) {
	repo := &semanticSearchFlipRepo{mockSystemSettingRepo: newMockSystemSettingRepo(), readsBeforeFlip: 1}
	svc := NewSystemSettingService(repo)
	changes := &changeRecorder{}
	svc.SetOnChange(changes.record)
	repo.settings[model.SettingFeatureSemanticSearch] = &model.SystemSetting{Key: model.SettingFeatureSemanticSearch, Value: json.RawMessage(`true`)}
	repo.settings[model.SettingModelProvider] = &model.SystemSetting{Key: model.SettingModelProvider, Value: json.RawMessage(`{"api_key":"c"}`)}

	_, err := svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`))
	requireKeyedError(t, err, "item_checks_needs_semantic_search")
	if got := string(repo.settings[model.SettingFeatureItemChecks].Value); got != "false" {
		t.Fatalf("item checks stored as %s", got)
	}
	// The hook hears the write that landed and the one that undid it, in order.
	if changes.saw(model.SettingFeatureItemChecks) != 2 {
		t.Fatalf("onChange keys = %v", changes.keys)
	}
}

func TestSetItemChecks_OnKeepsItWhenSemanticSearchStaysOn(t *testing.T) {
	repo := &semanticSearchFlipRepo{mockSystemSettingRepo: newMockSystemSettingRepo(), readsBeforeFlip: 2}
	svc := NewSystemSettingService(repo)
	repo.settings[model.SettingFeatureSemanticSearch] = &model.SystemSetting{Key: model.SettingFeatureSemanticSearch, Value: json.RawMessage(`true`)}
	repo.settings[model.SettingModelProvider] = &model.SystemSetting{Key: model.SettingModelProvider, Value: json.RawMessage(`{"api_key":"c"}`)}

	if _, err := svc.Set(context.Background(), adminInfo(), model.SettingFeatureItemChecks, json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	if got := string(repo.settings[model.SettingFeatureItemChecks].Value); got != "true" {
		t.Fatalf("item checks stored as %s", got)
	}
}

func TestItemChecksStored(t *testing.T) {
	ctx := context.Background()
	repo := newMockSystemSettingRepo()
	if on, err := itemChecksStored(ctx, repo); on || err != nil {
		t.Errorf("absent = %v, %v; want false, nil", on, err)
	}
	repo.settings[model.SettingFeatureItemChecks] = &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`"yes"`)}
	if on, err := itemChecksStored(ctx, repo); on || err != nil {
		t.Errorf("not a boolean = %v, %v; want false, nil", on, err)
	}
	repo.settings[model.SettingFeatureItemChecks].Value = json.RawMessage(`true`)
	if on, err := itemChecksStored(ctx, repo); !on || err != nil {
		t.Errorf("true = %v, %v; want true, nil", on, err)
	}
	failing := failingGetRepo{mockSystemSettingRepo: repo, failKey: model.SettingFeatureItemChecks}
	if on, err := itemChecksStored(ctx, failing); on || err == nil {
		t.Errorf("failed read = %v, %v; want an error", on, err)
	}
}

func TestDeleteModelProvider_RefusedWhileItemChecksOn(t *testing.T) {
	f := newItemChecksFixture()
	f.turnOn(t)
	before := f.stored(model.SettingModelProvider)

	err := f.svc.DeleteModelProvider(context.Background(), adminInfo())
	requireKeyedError(t, err, "model_provider_in_use")
	if got := f.stored(model.SettingModelProvider); got != before {
		t.Fatalf("model provider changed to %s", got)
	}

	f.put(model.SettingFeatureItemChecks, `false`)
	if err := f.svc.DeleteModelProvider(context.Background(), adminInfo()); err != nil {
		t.Fatal(err)
	}
	if got := f.stored(model.SettingModelProvider); got != "<absent>" {
		t.Fatalf("model provider still stored: %s", got)
	}
}

func TestSetModelProvider_ClearsItemChecksPause(t *testing.T) {
	f := newItemChecksFixture()
	f.put(model.SettingItemChecksStatus, pauseJSON)
	if _, err := f.svc.SetModelProvider(context.Background(), adminInfo(), model.ModelProviderConfig{APIKey: "ciphertext"}); err != nil {
		t.Fatal(err)
	}
	if got := f.stored(model.SettingItemChecksStatus); got != "<absent>" {
		t.Fatalf("pause still stored: %s", got)
	}
}

func TestGetPublic_IncludesItemChecks(t *testing.T) {
	f := newItemChecksFixture()
	f.put(model.SettingFeatureItemChecks, `true`)
	f.put(model.SettingItemChecksStatus, pauseJSON)
	got, err := f.svc.GetPublic(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(got[model.SettingFeatureItemChecks]) != "true" {
		t.Fatalf("public settings = %v", got)
	}
	if _, ok := got[model.SettingItemChecksStatus]; ok {
		t.Fatal("the paused state is public")
	}
}

func TestItemChecksStatus(t *testing.T) {
	ctx := context.Background()
	t.Run("off", func(t *testing.T) {
		f := newItemChecksFixture()
		f.put(model.SettingItemChecksStatus, pauseJSON)
		got, err := f.svc.ItemChecksStatus(ctx, adminInfo())
		if err != nil {
			t.Fatal(err)
		}
		if got.Enabled || got.Waiting != 0 || got.Paused != nil {
			t.Fatalf("status = %+v", got)
		}
		if f.queue.countCalls != 0 {
			t.Fatal("the queue was counted while off")
		}
	})
	t.Run("on", func(t *testing.T) {
		f := newItemChecksFixture()
		f.turnOn(t)
		f.queue.waiting = 12
		f.put(model.SettingItemChecksStatus, pauseJSON)
		got, err := f.svc.ItemChecksStatus(ctx, adminInfo())
		if err != nil {
			t.Fatal(err)
		}
		if !got.Enabled || got.Waiting != 12 || got.Paused == nil || got.Paused.Reason != "key_rejected" {
			t.Fatalf("status = %+v", got)
		}
	})
	t.Run("on, not paused", func(t *testing.T) {
		f := newItemChecksFixture()
		f.turnOn(t)
		got, err := f.svc.ItemChecksStatus(ctx, adminInfo())
		if err != nil || got.Paused != nil {
			t.Fatalf("status = %+v, err %v", got, err)
		}
	})
	t.Run("on without a queue", func(t *testing.T) {
		svc, repo := newTestSystemSettingService()
		repo.settings[model.SettingFeatureItemChecks] = &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`true`)}
		got, err := svc.ItemChecksStatus(ctx, adminInfo())
		if err != nil || !got.Enabled || got.Waiting != 0 {
			t.Fatalf("status = %+v, err %v", got, err)
		}
	})
	t.Run("count error", func(t *testing.T) {
		f := newItemChecksFixture()
		f.turnOn(t)
		f.queue.countErr = errors.New("db down")
		if _, err := f.svc.ItemChecksStatus(ctx, adminInfo()); !errors.Is(err, f.queue.countErr) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("non-admin", func(t *testing.T) {
		f := newItemChecksFixture()
		if _, err := f.svc.ItemChecksStatus(ctx, userInfo()); !errors.Is(err, model.ErrForbidden) {
			t.Fatalf("error = %v, want ErrForbidden", err)
		}
	})
}

func TestRecheckAllItems(t *testing.T) {
	ctx := context.Background()
	t.Run("off", func(t *testing.T) {
		f := newItemChecksFixture()
		_, err := f.svc.RecheckAllItems(ctx, adminInfo())
		requireKeyedError(t, err, "item_checks_off")
		if f.queue.markCalls != 0 {
			t.Fatal("marked while off")
		}
	})
	t.Run("on", func(t *testing.T) {
		f := newItemChecksFixture()
		f.turnOn(t)
		f.queue.waiting = 7
		f.put(model.SettingItemChecksStatus, pauseJSON)
		got, err := f.svc.RecheckAllItems(ctx, adminInfo())
		if err != nil {
			t.Fatal(err)
		}
		if f.queue.markCalls != 1 {
			t.Fatalf("MarkAllOpenDue called %d times", f.queue.markCalls)
		}
		if f.stored(model.SettingItemChecksStatus) != "<absent>" {
			t.Fatal("pause not cleared")
		}
		if !got.Enabled || got.Waiting != 7 || got.Paused != nil {
			t.Fatalf("status = %+v", got)
		}
	})
	t.Run("mark error", func(t *testing.T) {
		f := newItemChecksFixture()
		f.turnOn(t)
		f.queue.markErr = errors.New("db down")
		f.put(model.SettingItemChecksStatus, pauseJSON)
		if _, err := f.svc.RecheckAllItems(ctx, adminInfo()); !errors.Is(err, f.queue.markErr) {
			t.Fatalf("error = %v", err)
		}
		if f.stored(model.SettingItemChecksStatus) == "<absent>" {
			t.Fatal("pause cleared by a failed recheck")
		}
	})
	t.Run("without a queue", func(t *testing.T) {
		svc, repo := newTestSystemSettingService()
		repo.settings[model.SettingFeatureItemChecks] = &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`true`)}
		if _, err := svc.RecheckAllItems(ctx, adminInfo()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("non-admin", func(t *testing.T) {
		f := newItemChecksFixture()
		f.turnOn(t)
		if _, err := f.svc.RecheckAllItems(ctx, userInfo()); !errors.Is(err, model.ErrForbidden) {
			t.Fatalf("error = %v, want ErrForbidden", err)
		}
		if f.queue.markCalls != 0 {
			t.Fatal("a non-admin marked items")
		}
	})
}

func TestGenericWritesOfTheStatusKey(t *testing.T) {
	// Pins today's behaviour: the generic routes treat item_checks_status as
	// any other setting.
	f := newItemChecksFixture()
	if _, err := f.svc.Set(context.Background(), adminInfo(), model.SettingItemChecksStatus, json.RawMessage(pauseJSON)); err != nil {
		t.Fatal(err)
	}
	if f.stored(model.SettingItemChecksStatus) != pauseJSON {
		t.Fatal("the generic Set did not store the status")
	}
	if err := f.svc.Delete(context.Background(), adminInfo(), model.SettingItemChecksStatus); err != nil {
		t.Fatal(err)
	}
	if f.stored(model.SettingItemChecksStatus) != "<absent>" {
		t.Fatal("the generic Delete did not remove the status")
	}
}
