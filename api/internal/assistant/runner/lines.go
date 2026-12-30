package runner

import (
	"slices"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// keptLines is how many lines that are over a lineList remembers.
const keptLines = 50

// givenLine is a line and the sequence number its events come after.
type givenLine struct {
	assistant.LiveLine
	after int64
}

// lineList is the lines one process, or a chat's ended ones, was given, oldest first, and where each
// stands: queued, started, ended (its turn is over) or cancelled (over, and
// never read). It keeps every line that is not over and the last keptLines
// that are.
type lineList struct{ lines []givenLine }

func isOver(l givenLine) bool {
	return l.State == assistant.LineEnded || l.State == assistant.LineCancelled
}

func (l *lineList) index(id string) int {
	return slices.IndexFunc(l.lines, func(x givenLine) bool { return x.ID == id })
}

// add records a line about to be written, whose events come after after.
func (l *lineList) add(id string, after int64) {
	l.lines = append(l.lines, givenLine{assistant.LiveLine{ID: id, State: assistant.LineQueued}, after})
}

// get is the line id, if the list has it.
func (l *lineList) get(id string) (givenLine, bool) {
	i := l.index(id)
	if i < 0 {
		return givenLine{}, false
	}
	return l.lines[i], true
}

// live is the list as Live gives it.
func (l *lineList) live() []assistant.LiveLine {
	out := make([]assistant.LiveLine, len(l.lines))
	for i, x := range l.lines {
		out[i] = x.LiveLine
	}
	return out
}

// remove forgets a line whose write failed.
func (l *lineList) remove(id string) {
	l.lines = slices.DeleteFunc(l.lines, func(x givenLine) bool { return x.ID == id })
}

func (l *lineList) known(id string) bool { return l.index(id) >= 0 }

// busy is whether any line is not over.
func (l *lineList) busy() bool {
	return slices.ContainsFunc(l.lines, func(x givenLine) bool { return !isOver(x) })
}

// started is whether a turn has taken a line in and not ended.
func (l *lineList) started() bool {
	return slices.ContainsFunc(l.lines, func(x givenLine) bool { return x.State == assistant.LineStarted })
}

// finish ends line i as state.
func (l *lineList) finish(i int, state string) {
	l.lines[i].State = state
	l.trim()
}

// trim drops the oldest finished lines over keptLines.
func (l *lineList) trim() {
	over := 0
	for _, x := range l.lines {
		if isOver(x) {
			over++
		}
	}
	l.lines = slices.DeleteFunc(l.lines, func(x givenLine) bool {
		if over <= keptLines || !isOver(x) {
			return false
		}
		over--
		return true
	})
}

// adopt takes over the lines of a process that has ended. The turn of one that
// had started is over. One that was still queued is forgotten: this process
// didn't read it, but one of an earlier runner may have, and what claude does with
// its id when it is written again says which (apply).
func (l *lineList) adopt(ended lineList) {
	for _, x := range ended.lines {
		l.remove(x.ID)
		if x.State == assistant.LineQueued {
			continue
		}
		if x.State == assistant.LineStarted {
			x.State = assistant.LineEnded
		}
		l.lines = append(l.lines, x)
	}
	l.trim()
}

// apply records a lifecycle state and returns the state to announce:
// LineStarted, LineCancelled (the line was dropped with no started, so no turn
// read it), or "" for nothing. A queued line that is completed was read by an
// earlier process: Claude Code ignores a line its session has finished. It is
// announced as started, and no turn of it follows.
func (l *lineList) apply(id, state string) string {
	i := l.index(id)
	if i < 0 || isOver(l.lines[i]) {
		return ""
	}
	started := l.lines[i].State == assistant.LineStarted
	switch state {
	case "started":
		if !started {
			l.lines[i].State = assistant.LineStarted
			return assistant.LineStarted
		}
	case "completed", "cancelled":
		if !started && state == "completed" {
			l.finish(i, assistant.LineEnded)
			return assistant.LineStarted
		}
		if started {
			l.finish(i, assistant.LineEnded)
			return ""
		}
		l.finish(i, assistant.LineCancelled)
		return assistant.LineCancelled
	}
	return ""
}

// endTurn ends what a result ends: every started line, and every listed one.
// It returns the lines the turn took in without reporting them started: the
// listed ones that were still queued or, when the result lists none and no
// line has started (a Claude Code with no lifecycle lines), the oldest.
func (l *lineList) endTurn(listed []string) []string {
	var ending, takenIn []string
	for _, x := range l.lines {
		switch {
		case x.State == assistant.LineStarted:
			ending = append(ending, x.ID)
		case x.State == assistant.LineQueued && slices.Contains(listed, x.ID):
			ending = append(ending, x.ID)
			takenIn = append(takenIn, x.ID)
		}
	}
	if len(listed) == 0 && len(ending) == 0 {
		if i := slices.IndexFunc(l.lines, func(x givenLine) bool { return !isOver(x) }); i >= 0 {
			ending = []string{l.lines[i].ID}
			takenIn = ending
		}
	}
	for _, id := range ending {
		l.finish(l.index(id), assistant.LineEnded)
	}
	return takenIn
}
