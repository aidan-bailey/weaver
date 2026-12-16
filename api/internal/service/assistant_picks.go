package service

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	picksBlockStart = "[Weaver screen picks: what the user clicked on screens you showed, oldest first]"
	picksBlockEnd   = "[End screen picks]"

	pickTitleMax  = model.AssistantScreenTitleMaxRunes
	pickChoiceMax = 100 // runes, also an element id
	pickTextMax   = 200 // runes
)

var (
	errAssistantScreenUnknown = model.NewKeyedError(model.ErrValidation, "assistant_screen_unknown",
		"a pick names a screen this chat doesn't have; send again without it", nil)
	errAssistantPicksTooMany = model.NewKeyedError(model.ErrValidation, "assistant_picks_too_many",
		fmt.Sprintf("a message takes at most %d picks", model.AssistantPicksMax),
		map[string]string{"max": fmt.Sprint(model.AssistantPicksMax)})
)

// buildPicksBlock renders picks as the data block that sits between a turn's
// tag block and the user's words, or "" for none. Every value goes through
// cleanText and is then quoted with %q, which escapes a newline, a line or
// paragraph separator and a direction mark, so no value can end its line or
// the block.
func buildPicksBlock(picks []model.AssistantStoredPick) string {
	if len(picks) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(picksBlockStart)
	for _, p := range picks {
		fmt.Fprintf(&b, "\n- Screen %d %q: choice %q, text %q", p.ScreenNumber,
			cleanText(p.Title, pickTitleMax), cleanText(p.Choice, pickChoiceMax), cleanText(p.Text, pickTextMax))
		if p.ID != "" {
			fmt.Fprintf(&b, ", element %q", cleanText(p.ID, pickChoiceMax))
		}
	}
	b.WriteString("\n" + picksBlockEnd)
	return b.String()
}

// resolvePicks names each pick by its screen's number and title, in the order
// sent. More than model.AssistantPicksMax, or a pick on a screen conv doesn't
// hold, refuses the send. With no picks it never touches the store.
func (s *AssistantService) resolvePicks(ctx context.Context, conv uuid.UUID, picks []model.AssistantPick) ([]model.AssistantStoredPick, error) {
	if len(picks) == 0 {
		return nil, nil
	}
	if len(picks) > model.AssistantPicksMax {
		return nil, errAssistantPicksTooMany
	}
	if s.screens == nil {
		return nil, model.ErrUnavailable
	}
	ids := make([]uuid.UUID, len(picks))
	for i, p := range picks {
		ids[i] = p.Screen
	}
	screens, err := s.screens.ScreensByID(ctx, conv, ids)
	if err != nil {
		return nil, fmt.Errorf("loading the screens of the picks: %w", err)
	}
	out := make([]model.AssistantStoredPick, len(picks))
	for i, p := range picks {
		sc, ok := screens[p.Screen]
		if !ok {
			return nil, errAssistantScreenUnknown
		}
		out[i] = model.AssistantStoredPick{ScreenNumber: sc.Number, Title: cleanText(sc.Title, pickTitleMax),
			Choice: cleanText(p.Choice, pickChoiceMax), Text: cleanText(p.Text, pickTextMax), ID: cleanText(p.ID, pickChoiceMax)}
	}
	return out, nil
}

// personTurnPrompt is what the attention judge is told a person's turn was:
// their text, or for a turn of picks alone, the last pick. The pick's words
// are the agent-written page's, so they are quoted with %q as in the picks
// block; a pick with no words is named by its screen alone.
func personTurnPrompt(text string, picks []model.AssistantStoredPick) string {
	if text != "" || len(picks) == 0 {
		return text
	}
	last := picks[len(picks)-1]
	picked := cmp.Or(last.Text, last.Choice)
	if picked == "" {
		return fmt.Sprintf("Picked a choice on screen %d", last.ScreenNumber)
	}
	return fmt.Sprintf("Picked on screen %d: %q", last.ScreenNumber, picked)
}
