package runner

import (
	"slices"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// keptLines is how many lines that are over a lineList remembers.
const keptLines = 50

// lineList is the lines one process was given, oldest first, and where each
// stands: queued, started, ended (its turn is over) or cancelled (over, and
// never read). It keeps every line that is not over and the last keptLines
// that are.
type lineList struct{ lines []assistant.LiveLine }

func isOver(l assistant.LiveLine) bool {
	return l.State == assistant.LineEnded || l.State == assistant.LineCancelled
}

func (l *lineList) index(id string) int {
	return slices.IndexFunc(l.lines, func(x assistant.LiveLine) bool { return x.ID == id })
}

// add records a line about to be written.
func (l *lineList) add(id string) {
	l.lines = append(l.lines, assistant.LiveLine{ID: id, State: assistant.LineQueued})
}

// remove forgets a line whose write failed.
func (l *lineList) remove(id string) {
	l.lines = slices.DeleteFunc(l.lines, func(x assistant.LiveLine) bool { return x.ID == id })
}

func (l *lineList) known(id string) bool { return l.index(id) >= 0 }

// busy is whether any line is not over.
func (l *lineList) busy() bool {
	return slices.ContainsFunc(l.lines, func(x assistant.LiveLine) bool { return !isOver(x) })
}

// started is whether a turn has taken a line in and not ended.
func (l *lineList) started() bool {
	return slices.ContainsFunc(l.lines, func(x assistant.LiveLine) bool { return x.State == assistant.LineStarted })
}

// finish ends line i as state and drops the oldest finished line over keptLines.
func (l *lineList) finish(i int, state string) {
	l.lines[i].State = state
	over := 0
	for _, x := range l.lines {
		if isOver(x) {
			over++
		}
	}
	if over > keptLines {
		oldest := slices.IndexFunc(l.lines, isOver)
		l.lines = slices.Delete(l.lines, oldest, oldest+1)
	}
}

// apply records a lifecycle state and returns the state to announce:
// LineStarted, LineCancelled (the line ended with no started, so no turn read
// it), or "" for nothing.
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
		if i := slices.IndexFunc(l.lines, func(x assistant.LiveLine) bool { return !isOver(x) }); i >= 0 {
			ending = []string{l.lines[i].ID}
			takenIn = ending
		}
	}
	for _, id := range ending {
		l.finish(l.index(id), assistant.LineEnded)
	}
	return takenIn
}
