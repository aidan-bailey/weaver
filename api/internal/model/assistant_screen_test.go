package model

import "testing"

func TestNormalizeScreenTitle(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Layouts", "Layouts"},
		{"  \tTwo layouts\n ", "Two layouts"},
		{"Line\r\nbreak", "Linebreak"},
		{"Zero\x00width", "Zerowidth"},
		{" \t\n ", ""},
	} {
		if got := NormalizeScreenTitle(c.in); got != c.want {
			t.Errorf("NormalizeScreenTitle(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
