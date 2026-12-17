package serenaclient

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// This file is the only place Serena's text is read. Serena writes its answers
// for a model and their shape changes between releases, so every rule here is
// pinned by the answers recorded in testdata/serena-2.1.0.

// tooLongPrefix starts the answer Serena gives, instead of data, when its
// result passes max_answer_chars.
const tooLongPrefix = "The answer is too long"

type rawLocation struct {
	StartLine *int `json:"start_line"`
	EndLine   *int `json:"end_line"`
}

// lines returns the location as 1-based inclusive lines. Serena counts from 0.
func (l *rawLocation) lines(what string) (start, end int, err error) {
	if l == nil {
		return 0, 0, fmt.Errorf("%w: %s has no body_location", ErrBadAnswer, what)
	}
	if l.StartLine == nil {
		return 0, 0, fmt.Errorf("%w: %s has no start_line", ErrBadAnswer, what)
	}
	if l.EndLine == nil {
		return 0, 0, fmt.Errorf("%w: %s has no end_line", ErrBadAnswer, what)
	}
	return *l.StartLine + 1, *l.EndLine + 1, nil
}

type rawSymbol struct {
	NamePath     *string                `json:"name_path"`
	Kind         *string                `json:"kind"`
	RelativePath *string                `json:"relative_path"`
	BodyLocation *rawLocation           `json:"body_location"`
	Body         *string                `json:"body"`
	Children     map[string][]rawMember `json:"children"`
}

type rawMember struct {
	Name         *string                `json:"name"`
	BodyLocation *rawLocation           `json:"body_location"`
	Body         *string                `json:"body"`
	Children     map[string][]rawMember `json:"children"`
}

// parseSymbols reads the JSON list find_symbol answers with.
func parseSymbols(text string) ([]model.CodeSymbol, error) {
	if strings.HasPrefix(strings.TrimSpace(text), tooLongPrefix) {
		return nil, ErrTooLarge
	}
	var raw []rawSymbol
	if err := decodeLenient(text, &raw); err != nil {
		return nil, fmt.Errorf("%w: symbols: %v", ErrBadAnswer, err)
	}
	out := make([]model.CodeSymbol, 0, len(raw))
	for i, r := range raw {
		if r.NamePath == nil {
			return nil, fmt.Errorf("%w: symbol %d has no name_path", ErrBadAnswer, i)
		}
		if r.Kind == nil {
			return nil, fmt.Errorf("%w: symbol %q has no kind", ErrBadAnswer, *r.NamePath)
		}
		if r.RelativePath == nil {
			return nil, fmt.Errorf("%w: symbol %q has no relative_path", ErrBadAnswer, *r.NamePath)
		}
		start, end, err := r.BodyLocation.lines("symbol " + strconv.Quote(*r.NamePath))
		if err != nil {
			return nil, err
		}
		sym := model.CodeSymbol{
			Name:      nameOf(*r.NamePath),
			NamePath:  *r.NamePath,
			Kind:      *r.Kind,
			Path:      *r.RelativePath,
			StartLine: start,
			EndLine:   end,
			Body:      r.Body,
		}
		if sym.Children, err = members(sym.NamePath, r.Children); err != nil {
			return nil, err
		}
		out = append(out, sym)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.StartLine != b.StartLine {
			return a.StartLine < b.StartLine
		}
		return a.NamePath < b.NamePath
	})
	return out, nil
}

// decodeLenient unmarshals text, ignoring fields it does not know, and rejects
// text that holds anything but one JSON value.
func decodeLenient(text string, v any) error {
	dec := json.NewDecoder(strings.NewReader(text))
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("unexpected text after the JSON value")
	}
	return nil
}

var overloadSuffix = regexp.MustCompile(`\[\d+\]$`)

// nameOf is a symbol's own name: the last segment of its name path without an
// overload index.
func nameOf(namePath string) string {
	name := namePath
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return overloadSuffix.ReplaceAllString(name, "")
}

// members flattens a children map (kind to list) into one list sorted by start
// line and name, and rebuilds Serena's name paths: a member's is its parent's
// plus "/" and its name, plus "[i]" when siblings share the name, i counting
// them in sorted order from 0.
func members(parentNamePath string, children map[string][]rawMember) ([]model.CodeSymbol, error) {
	if len(children) == 0 {
		return nil, nil
	}
	kinds := make([]string, 0, len(children))
	for k := range children {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)

	type member struct {
		sym      model.CodeSymbol
		children map[string][]rawMember
	}
	var all []member
	for _, kind := range kinds {
		for i, m := range children[kind] {
			if m.Name == nil {
				return nil, fmt.Errorf("%w: a %s member of %q has no name", ErrBadAnswer, kind, parentNamePath)
			}
			start, end, err := m.BodyLocation.lines(fmt.Sprintf("%s member %q of %q", kind, *m.Name, parentNamePath))
			if err != nil {
				return nil, fmt.Errorf("member %d: %w", i, err)
			}
			all = append(all, member{
				sym:      model.CodeSymbol{Name: *m.Name, Kind: kind, StartLine: start, EndLine: end, Body: m.Body},
				children: m.Children,
			})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i].sym, all[j].sym
		if a.StartLine != b.StartLine {
			return a.StartLine < b.StartLine
		}
		return a.Name < b.Name
	})

	total := map[string]int{}
	for _, m := range all {
		total[m.sym.Name]++
	}
	seen := map[string]int{}
	out := make([]model.CodeSymbol, 0, len(all))
	for _, m := range all {
		sym := m.sym
		sym.NamePath = parentNamePath + "/" + sym.Name
		if total[sym.Name] > 1 {
			sym.NamePath += "[" + strconv.Itoa(seen[sym.Name]) + "]"
		}
		seen[sym.Name]++
		var err error
		if sym.Children, err = members(sym.NamePath, m.children); err != nil {
			return nil, err
		}
		out = append(out, sym)
	}
	return out, nil
}

type rawReference struct {
	NamePath *string      `json:"name_path"`
	Location *rawLocation `json:"body_location"`
	Snippet  *string      `json:"content_around_reference"`
}

// snippetLine is one line of content_around_reference: "  >" marks the line
// that refers to the symbol, "..." the lines around it. The rest of the line
// after "<n>:" is the file's text, colons and all.
var snippetLine = regexp.MustCompile(`^(  >|\.\.\.) *(\d+):(.*)$`)

// parseReferences reads the JSON object find_referencing_symbols answers with:
// file path, then the referring symbol's kind, then a list of references.
func parseReferences(text string) ([]model.CodeSymbolReference, error) {
	if strings.HasPrefix(strings.TrimSpace(text), tooLongPrefix) {
		return nil, ErrTooLarge
	}
	var raw map[string]map[string][]rawReference
	if err := decodeLenient(text, &raw); err != nil {
		return nil, fmt.Errorf("%w: references: %v", ErrBadAnswer, err)
	}
	if raw == nil {
		return nil, fmt.Errorf("%w: references: null", ErrBadAnswer)
	}
	out := []model.CodeSymbolReference{}
	for path, byKind := range raw {
		for kind, refs := range byKind {
			for _, r := range refs {
				ref, err := buildReference(path, kind, r)
				if err != nil {
					return nil, err
				}
				out = append(out, ref)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return symbolNamePath(out[i].Symbol) < symbolNamePath(out[j].Symbol)
	})
	return out, nil
}

// symbolNamePath is the name path of a reference's enclosing symbol, "" for none,
// so a reference outside any symbol sorts first among those on its line.
func symbolNamePath(s *model.CodeSymbol) string {
	if s == nil {
		return ""
	}
	return s.NamePath
}

func buildReference(path, kind string, r rawReference) (model.CodeSymbolReference, error) {
	if r.Snippet == nil {
		return model.CodeSymbolReference{}, fmt.Errorf("%w: a reference in %q has no content_around_reference", ErrBadAnswer, path)
	}
	ref := model.CodeSymbolReference{Path: path, Before: []string{}, After: []string{}}
	found := false
	for _, line := range strings.Split(*r.Snippet, "\n") {
		m := snippetLine.FindStringSubmatch(line)
		if m == nil {
			return model.CodeSymbolReference{}, fmt.Errorf("%w: a snippet line in %q is %q", ErrBadAnswer, path, line)
		}
		switch {
		case m[1] == "  >" && found:
			return model.CodeSymbolReference{}, fmt.Errorf("%w: a snippet in %q marks two lines", ErrBadAnswer, path)
		case m[1] == "  >":
			n, err := strconv.Atoi(m[2])
			if err != nil {
				return model.CodeSymbolReference{}, fmt.Errorf("%w: line number %q in %q", ErrBadAnswer, m[2], path)
			}
			found = true
			ref.Line = n + 1
			ref.Text = m[3]
		case found:
			ref.After = append(ref.After, m[3])
		default:
			ref.Before = append(ref.Before, m[3])
		}
	}
	if !found {
		return model.CodeSymbolReference{}, fmt.Errorf("%w: a snippet in %q marks no line", ErrBadAnswer, path)
	}
	if kind == "File" {
		return ref, nil
	}
	if r.NamePath == nil {
		return model.CodeSymbolReference{}, fmt.Errorf("%w: a reference in %q has no name_path", ErrBadAnswer, path)
	}
	start, end, err := r.Location.lines("reference " + strconv.Quote(*r.NamePath))
	if err != nil {
		return model.CodeSymbolReference{}, err
	}
	ref.Symbol = &model.CodeSymbol{
		Name:      nameOf(*r.NamePath),
		NamePath:  *r.NamePath,
		Kind:      kind,
		StartLine: start,
		EndLine:   end,
	}
	return ref, nil
}

var toolErrorPrefix = regexp.MustCompile(`^Error executing tool \S+: `)

var multipleSymbols = regexp.MustCompile(`Found multiple \d+ symbols matching`)

// checkoutPath matches an absolute path to a checkout's root or to a file in it,
// whichever repository's: the path starts at a slash, so a prefix glued to it
// (path=/…) stays. Group 1 is the checkout's ID, group 2 the slash that ends
// the root, empty when the path stops there.
var checkoutPath = regexp.MustCompile(`/[^\s'"(]*/checkouts/([0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12})(/?)`)

// classifyToolError turns the text of an isError answer into one of the
// package's errors. repoID names the checkout whose absolute path Serena put in
// the text; it is rewritten as a repository path, and another repository's
// path is left as it is.
func classifyToolError(text string, repoID uuid.UUID) error {
	text = toolErrorPrefix.ReplaceAllString(strings.TrimSpace(text), "")
	text = checkoutPath.ReplaceAllStringFunc(text, func(match string) string {
		m := checkoutPath.FindStringSubmatch(match)
		switch {
		case m[1] != repoID.String():
			return match
		case m[2] == "/":
			return ""
		}
		return "."
	})

	switch {
	case strings.HasPrefix(text, "FileNotFoundError:"):
		return ErrPathNotFound
	case strings.Contains(text, "No symbol matching"):
		return ErrSymbolNotFound
	case multipleSymbols.MatchString(text):
		return &AmbiguousError{Candidates: candidates(text)}
	case strings.Contains(text, "Cannot extract symbols from file"),
		strings.Contains(text, "Explicitly requested symbols in"):
		return ErrFileUnsupported
	}
	return &QueryError{Text: text}
}

// candidates reads the name paths from the JSON list after "They are:", nil
// when it is not there or does not parse.
func candidates(text string) []string {
	_, list, ok := strings.Cut(text, "They are:")
	if !ok {
		return nil
	}
	var entries []struct {
		NamePath string `json:"name_path"`
	}
	if err := json.NewDecoder(bytes.NewReader([]byte(strings.TrimSpace(list)))).Decode(&entries); err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.NamePath)
	}
	return out
}
