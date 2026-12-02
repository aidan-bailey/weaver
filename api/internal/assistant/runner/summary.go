package runner

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	summaryValueRunes = 60
	summaryTotalRunes = 200
)

// identKeys name the thing a tool acts on; the first one present leads the
// summary without a label.
var identKeys = []string{"display_id", "project_key", "milestone_id", "queue_id", "id"}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

func valueString(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

// Summarize renders a tool call as one line for the panel, e.g.
// "update_work_item TF-141: status → Done".
func Summarize(tool string, input json.RawMessage) string {
	var fields map[string]json.RawMessage
	if len(input) == 0 || json.Unmarshal(input, &fields) != nil || len(fields) == 0 {
		return tool
	}
	head := tool
	for _, k := range identKeys {
		if v, ok := fields[k]; ok {
			head += " " + cutRunes(valueString(v), summaryValueRunes)
			delete(fields, k)
			break
		}
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + " → " + cutRunes(valueString(fields[k]), summaryValueRunes)
	}
	out := head
	if len(parts) > 0 {
		out += ": " + strings.Join(parts, ", ")
	}
	if utf8.RuneCountInString(out) > summaryTotalRunes {
		out = string([]rune(out)[:summaryTotalRunes-1]) + "…"
	}
	return out
}
