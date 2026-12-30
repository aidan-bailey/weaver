package codegraph

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Names, comments, paths and questions are cut into words the same way, so that a question's
// words find the same words in code.

// commonWords say nothing about where to look. They are left out of a question.
var commonWords = setOf(`a an the is are was be been do does did how what where which who when why
	that this these those of to in on at for from by with and or not it its as if then than can may
	must into over under out about there here use uses used using make makes made get gets happen
	happens i we you code function functions one all any each s`)

// irregular maps a verb form that no ending leads back from to its verb.
var irregular = map[string]string{
	"sent": "send", "built": "build", "drawn": "draw", "drew": "draw", "ran": "run", "kept": "keep",
	"held": "hold", "wrote": "write", "written": "write", "found": "find", "chose": "choose",
	"chosen": "choose", "laid": "lay", "tries": "try", "tried": "try",
}

// endings are tried in this order. The first that ends a word and leaves minStem letters before
// it is cut, and put comes in its place.
var endings = []struct{ cut, put string }{
	{"ifications", "if"}, {"ification", "if"}, {"ifying", "if"}, {"ifies", "if"}, {"ified", "if"}, {"ify", "if"},
	{"ications", ""}, {"ication", ""}, {"ations", ""}, {"ation", ""}, {"ings", ""}, {"ing", ""},
	{"ies", "y"}, {"ied", "y"},
	{"ers", ""}, {"er", ""}, {"ed", ""}, {"es", ""}, {"s", ""},
}

const (
	minStem = 3 // letters
	// A word of fewer letters keeps a doubled last letter and a final e.
	minTrimmed = 4
)

func setOf(list string) map[string]bool {
	set := make(map[string]bool)
	for _, w := range strings.Fields(list) {
		set[w] = true
	}
	return set
}

// wordsOf is the words of a text, each in the form it is matched in.
func wordsOf(text string) []string {
	var words []string
	eachWord(text, func(word string) {
		if form := wordForm(word); form != "" {
			words = append(words, form)
		}
	})
	return words
}

// wordForm is the form a word is matched in: in lower case, without a common English ending. It is
// "" for a lone s, which is what is left of "'s" and of the plural of "ID".
func wordForm(word string) string {
	w := strings.ToLower(word)
	if w == "s" {
		return ""
	}
	if verb, ok := irregular[w]; ok {
		w = verb
	}
	for _, e := range endings {
		stem, ok := strings.CutSuffix(w, e.cut)
		if !ok || utf8.RuneCountInString(stem) < minStem {
			continue
		}
		// "class" and "status" do not end in the s of a plural.
		if e.cut == "s" && (strings.HasSuffix(stem, "s") || strings.HasSuffix(stem, "u")) {
			continue
		}
		w = stem + e.put
		break
	}
	if utf8.RuneCountInString(w) >= minTrimmed {
		last, size := utf8.DecodeLastRuneInString(w)
		before, _ := utf8.DecodeLastRuneInString(w[:len(w)-size])
		if last == before && last != 'l' && last != 's' && unicode.IsLetter(last) {
			w = w[:len(w)-size]
		}
	}
	if utf8.RuneCountInString(w) >= minTrimmed {
		w = strings.TrimSuffix(w, "e")
	}
	return w
}

func isCapital(r rune) bool { return unicode.IsUpper(r) || unicode.IsTitle(r) }

func isSmall(r rune) bool { return unicode.IsLower(r) }

// isUncased reports a letter of a script without case.
func isUncased(r rune) bool { return unicode.IsLetter(r) && !isCapital(r) && !isSmall(r) }

// runOf is where the run of runes that is accepts ends, from start, and where its last such rune
// begins. A combining mark belongs to the rune before it.
func runOf(text string, start int, is func(rune) bool) (end, last int) {
	end, last = start, start
	for end < len(text) {
		r, size := utf8.DecodeRuneInString(text[end:])
		switch {
		case is(r):
			last = end
		case end == start || !unicode.IsMark(r):
			return end, last
		}
		end += size
	}
	return end, last
}

// eachWord calls do with each word of a text, as typed: words end at digits, punctuation and
// changes of case, and a run of letters without case is one word.
func eachWord(text string, do func(word string)) {
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		end := i + size
		switch {
		case isCapital(r):
			var last int
			end, last = runOf(text, i, isCapital)
			next, nextSize := utf8.DecodeRuneInString(text[end:])
			if !isSmall(next) {
				break
			}
			switch after, _ := utf8.DecodeRuneInString(text[end+nextSize:]); {
			case last == i: // "Server"
				end, _ = runOf(text, end, isSmall)
			case next == 's' && !unicode.IsLetter(after): // "IDs": the capitals, then a lone s
			default: // "HTTPServer": the last capital starts the next word
				end = last
			}
		case isSmall(r):
			end, _ = runOf(text, i, isSmall)
		case isUncased(r):
			end, _ = runOf(text, i, isUncased)
		case unicode.IsDigit(r):
			end, _ = runOf(text, i, unicode.IsDigit)
		default:
			i = end
			continue
		}
		do(text[i:end])
		i = end
	}
}
