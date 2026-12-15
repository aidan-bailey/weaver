package assistant

import (
	"fmt"
	"strconv"
	"strings"
)

// RunItem is the work item an unattended run was queued for, named the way a
// tool call names an item. The zero value is no item: nothing matches it.
type RunItem struct {
	// Namespace is the slug of the item's namespace.
	Namespace string
	// ProjectKey is the key of the item's project.
	ProjectKey string
	// Number is the item's number in its project.
	Number int
}

// Known reports whether the run knows its item: the zero value, which a run
// has after a failed item lookup, does not.
func (i RunItem) Known() bool {
	return i.ProjectKey != ""
}

// DisplayID is the item's KEY-N.
func (i RunItem) DisplayID() string {
	return fmt.Sprintf("%s-%d", i.ProjectKey, i.Number)
}

// defaultNamespace is the slug "", "d" and "default" all name.
const defaultNamespace = "default"

// normalizeNamespace maps the spellings of the default namespace to
// "default", as mcp/refs.go does, and leaves any other slug alone.
func normalizeNamespace(ns string) string {
	ns = strings.TrimSpace(ns)
	if ns == "" || ns == "d" || ns == defaultNamespace {
		return defaultNamespace
	}
	return ns
}

// Matches reports whether ref, an item reference as a tool call gives it
// (KEY-N or namespace/KEY-N), names this item. The key compares ignoring
// case and a given namespace compares exactly; a reference that does not
// parse, or any reference to the zero RunItem, matches nothing.
func (i RunItem) Matches(ref string) bool {
	if !i.Known() {
		return false
	}
	ns, rest, hasNS := strings.Cut(strings.TrimSpace(ref), "/")
	if !hasNS {
		rest, ns = ns, ""
	}
	rest = strings.TrimSpace(rest)
	dash := strings.LastIndex(rest, "-")
	if dash <= 0 || dash == len(rest)-1 {
		return false
	}
	number, err := strconv.Atoi(rest[dash+1:])
	if err != nil || number <= 0 || number != i.Number {
		return false
	}
	if !strings.EqualFold(rest[:dash], i.ProjectKey) {
		return false
	}
	return !hasNS || normalizeNamespace(ns) == normalizeNamespace(i.Namespace)
}
