package codegraph

import (
	"fmt"
	"strings"
	"testing"
)

func TestComment(t *testing.T) {
	var fifteen, nearest []string
	for i := 1; i <= 15; i++ {
		fifteen = append(fifteen, fmt.Sprintf("// line %d", i))
		if i > 1 {
			nearest = append(nearest, fmt.Sprintf("line %d", i))
		}
	}
	decorators := strings.Repeat("@traced\n", 200)

	tests := []struct {
		name   string
		source string // the definition is its last line
		want   string
	}{
		{"a // block", "x := 1\n// Place prices an order.\n//   It saves it too.\nfunc Place() {}", "Place prices an order. It saves it too."},
		{"a /** block", "/**\n * Asks the API.\n * Twice.\n */\nexport function ask() {}", "Asks the API. Twice."},
		{"an empty line inside", "// One.\n//\n// Two.\nfunc f() {}", "One.  Two."},
		{"a /* */ line", "/* Asks the API. */\nfunction ask() {}", "Asks the API."},
		{"a # block", "#!/usr/bin/env python\n# Reads orders.\ndef read():", "/usr/bin/env python Reads orders."},
		{"a -- block", "-- Every order.\nCREATE TABLE orders (", "Every order."},
		{"indented, with CRLF", "\t// Indented.\r\n\tfunc f() {}", "Indented."},
		{"a decorator in between", "# Kept.\n@cached(size=1)\ndef f():", "Kept."},
		{"an export default in between", "/** The page. */\nexport default\nfunction Page() {}", "The page."},
		{"an export default that opens a call", "// The row.\nexport default memo(\nfunction Row() {}", "The row."},
		{"an export default of its own", "// About Foo.\nexport default function Foo() {}\nfunction bar() {}", ""},
		{"an export default that ends as a comment does", "// About x.\nexport default x /* one */\nfunction bar() {}", ""},
		{"a Rust attribute in between", "/// Doc.\n#[derive(Debug)]\nstruct X", "Doc."},
		{"an inner Rust attribute in between", "/// Doc.\n#![allow(dead_code)]\nstruct X", "Doc."},
		{"a long line under a short one", "// Head.\n// " + strings.Repeat("é", 500) + "\nfunc f() {}", "Head. " + strings.Repeat("é", 394)},
		{"a blank line in between", "// Far away.\n\nfunc f() {}", ""},
		{"code in between", "// About x.\nx := 1\nfunc f() {}", ""},
		{"line 1", "func f() {}", ""},
		{"15 lines", strings.Join(fifteen, "\n") + "\nfunc f() {}", strings.Join(nearest, " ")},
		{"401 characters", "// " + strings.Repeat("é", 401) + "\nfunc f() {}", strings.Repeat("é", 400)},
		{"bytes that are no text", "// caf\xe9\nfunc f() {}", "caf\uFFFD"},
		{"more decorators than are read", "// Too far.\n" + decorators + "def f():", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines := strings.Split(tt.source, "\n")
			if got := commentAbove(lines, len(lines)); got != tt.want {
				t.Errorf("commentAbove() = %q, want %q", got, tt.want)
			}
		})
	}
}
