package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// errAssistantLimitInvalid refuses a value of assistant_max_chats or
// assistant_run_concurrency that is not a whole number in range.
func errAssistantLimitInvalid(key string) error {
	return model.NewKeyedError(model.ErrValidation, "assistant_limit_invalid",
		fmt.Sprintf("%s must be a whole number from %d to %d", key, model.AssistantLimitMin, model.AssistantLimitMax),
		map[string]string{
			"setting": key,
			"min":     strconv.Itoa(model.AssistantLimitMin),
			"max":     strconv.Itoa(model.AssistantLimitMax),
		})
}

// errAssistantTooManyChats refuses a send that needs a process while all of
// the user's max live chats are busy; max is the limit that applied.
func errAssistantTooManyChats(max int) error {
	return model.NewKeyedError(model.ErrConflict, "assistant_too_many_chats",
		"close or finish another assistant chat first", map[string]string{"max": strconv.Itoa(max)})
}

// assistantLimitSetting decodes and checks a value of assistant_max_chats or
// assistant_run_concurrency: a JSON integer from model.AssistantLimitMin to
// model.AssistantLimitMax. ok is false for any other key; err is the keyed
// refusal for a value out of range or not a whole number.
func assistantLimitSetting(key string, raw json.RawMessage) (n int, ok bool, err error) {
	if key != model.SettingAssistantMaxChats && key != model.SettingAssistantRunConcurrency {
		return 0, false, nil
	}
	// null decodes to 0 without an error, and the range check refuses it.
	if json.Unmarshal(raw, &n) != nil || n < model.AssistantLimitMin || n > model.AssistantLimitMax {
		return 0, true, errAssistantLimitInvalid(key)
	}
	return n, true, nil
}

// assistantLimit reads one of the limit settings: its value and true when one
// is stored, def and false when unset. A read error or a stored value that
// fails validation logs a warning and gives def, so a broken setting never
// stops a chat from starting or the dispatcher from passing.
func assistantLimit(ctx context.Context, settings AssistantSettings, key string, def int) (int, bool) {
	if settings == nil {
		return def, false
	}
	st, err := settings.Get(ctx, key)
	if errors.Is(err, model.ErrNotFound) {
		return def, false
	}
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("key", key).Int("default", def).Msg("reading an assistant limit; using its default")
		return def, false
	}
	n, _, err := assistantLimitSetting(key, st.Value)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("key", key).Int("default", def).Msg("stored assistant limit is invalid; using its default")
		return def, false
	}
	return n, true
}

// maxChats is how many live claude processes one user may hold now: the
// admin's assistant_max_chats, else model.DefaultAssistantMaxChats.
func (s *AssistantService) maxChats(ctx context.Context) int {
	n, _ := assistantLimit(ctx, s.settings, model.SettingAssistantMaxChats, model.DefaultAssistantMaxChats)
	return n
}

// runConcurrencyDefault is the run limit when assistant_run_concurrency is
// unset: ASSISTANT_RUN_CONCURRENCY, else 2.
func runConcurrencyDefault(env int) int {
	if env <= 0 {
		return assistantRunDefaultConcurrency
	}
	return env
}

// runLimit is how many unattended runs may go at once now: the admin's
// assistant_run_concurrency, else the service's default.
func (s *AssistantRunService) runLimit(ctx context.Context) int {
	n, _ := assistantLimit(ctx, s.settings, model.SettingAssistantRunConcurrency, s.concurrency)
	return n
}
