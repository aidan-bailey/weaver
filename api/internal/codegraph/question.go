package codegraph

// What a question names outright.

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// namedIn gives the nodes a question names exactly, at most most of them: the whole question when
// it is a name, or else each of its words that reads as a name and fits in the same case. The
// nodes of one name are the most linked first.
func (x *Index) namedIn(question string, most int) []int {
	if found := x.fits(question); len(found) > 0 && len(found) <= MaxFits {
		return nodesOf(found[:min(most, len(found))])
	}
	var named []int
	taken := make(map[int]bool)
	for _, field := range strings.Fields(question) {
		word := nameIn(field)
		if !readsAsName(word) {
			continue
		}
		found := x.names.exact.lookup(word, x.names.longestPath)
		if len(found) == 0 {
			found = x.refsOfID(word)
		}
		if len(found) > MaxFits {
			continue
		}
		for _, n := range nodesOf(found) {
			if len(named) < most && !taken[n] {
				named = append(named, n)
				taken[n] = true
			}
		}
	}
	return named
}

// readsAsName reports a word that is likely the name of something in code: one with a capital
// after a small letter, "_", ".", "/" or "(".
func readsAsName(word string) bool {
	if strings.ContainsAny(word, "_./(") {
		return true
	}
	small := false
	for _, r := range word {
		if small && isCapital(r) {
			return true
		}
		small = isSmall(r)
	}
	return false
}

// nameIn is a word of a question without what surrounds a name in it: quotes, punctuation at its
// end, "'s", and brackets that enclose it or have no partner in the word.
func nameIn(word string) string {
	var open []int               // where each unclosed bracket is
	partner := make(map[int]int) // a bracket's place -> its partner's
	for i, r := range word {
		switch r {
		case '(', '[', '{', '<':
			open = append(open, i)
		case ')', ']', '}', '>':
			if len(open) > 0 && closes(word[open[len(open)-1]], r) {
				at := open[len(open)-1]
				open = open[:len(open)-1]
				partner[at], partner[i] = i, at
			}
		}
	}

	from, to := 0, len(word)
	for from < to {
		first, firstSize := utf8.DecodeRuneInString(word[from:to])
		last, lastSize := utf8.DecodeLastRuneInString(word[from:to])
		before, beforeSize := utf8.DecodeLastRuneInString(word[from : to-lastSize])
		other, paired := partner[from]
		_, lastPaired := partner[to-lastSize]
		switch {
		case isQuote(first):
			from += firstSize
		case isQuote(last) || strings.ContainsRune(".,;:!?…", last):
			to -= lastSize
		case last == 's' && (before == '\'' || before == '’'):
			to -= lastSize + beforeSize
		case isBracket(first) && paired && other == to-lastSize:
			from, to = from+firstSize, to-lastSize
		case isBracket(first) && !paired:
			from += firstSize
		case isBracket(last) && !lastPaired:
			to -= lastSize
		default:
			return word[from:to]
		}
	}
	return ""
}

func closes(open byte, r rune) bool {
	return strings.IndexByte("([{<", open) == strings.IndexRune(")]}>", r)
}

func isQuote(r rune) bool {
	return r == '`' || unicode.Is(unicode.Quotation_Mark, r) // the mark has " and ' too
}

func isBracket(r rune) bool { return strings.ContainsRune("()[]{}<>", r) }
