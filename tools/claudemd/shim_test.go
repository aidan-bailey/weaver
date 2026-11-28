package main

import (
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The tests read as testify's assert and require, but tools/ is stdlib-only,
// so these two values carry the handful of checks they use. assert reports
// and carries on (t.Errorf); require stops the test (t.Fatalf).
var (
	assert  = checker{fail: (*testing.T).Errorf}
	require = checker{fail: (*testing.T).Fatalf}
)

type checker struct {
	fail func(t *testing.T, format string, args ...any)
}

// say formats the optional message testify takes after the values.
func say(msg []any) string {
	if len(msg) == 0 {
		return ""
	}
	if f, ok := msg[0].(string); ok {
		return ": " + fmt.Sprintf(f, msg[1:]...)
	}
	return ": " + fmt.Sprint(msg...)
}

func (c checker) Empty(t *testing.T, v any, msg ...any) {
	t.Helper()
	if rv := reflect.ValueOf(v); v != nil && rv.Len() != 0 {
		c.fail(t, "want empty, got %#v%s", v, say(msg))
	}
}

func (c checker) Len(t *testing.T, v any, n int, msg ...any) {
	t.Helper()
	if got := reflect.ValueOf(v).Len(); got != n {
		c.fail(t, "want length %d, got %d: %#v%s", n, got, v, say(msg))
	}
}

func (c checker) Equal(t *testing.T, want, got any, msg ...any) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		c.fail(t, "want %#v, got %#v%s", want, got, say(msg))
	}
}

// Contains is membership for a []string and substring for a string.
func (c checker) Contains(t *testing.T, in any, want string, msg ...any) {
	t.Helper()
	if !contains(in, want) {
		c.fail(t, "%#v does not contain %q%s", in, want, say(msg))
	}
}

func (c checker) NotContains(t *testing.T, in any, want string, msg ...any) {
	t.Helper()
	if contains(in, want) {
		c.fail(t, "%#v contains %q%s", in, want, say(msg))
	}
}

func contains(in any, want string) bool {
	switch v := in.(type) {
	case string:
		return strings.Contains(v, want)
	case []string:
		for _, s := range v {
			if s == want {
				return true
			}
		}
	}
	return false
}

// ElementsMatch compares two string lists ignoring order.
func (c checker) ElementsMatch(t *testing.T, want, got []string, msg ...any) {
	t.Helper()
	w, g := append([]string{}, want...), append([]string{}, got...)
	sort.Strings(w)
	sort.Strings(g)
	if len(w) == 0 && len(g) == 0 {
		return
	}
	if !reflect.DeepEqual(w, g) {
		c.fail(t, "elements differ:\nwant %#v\ngot  %#v%s", w, g, say(msg))
	}
}

func (c checker) NoError(t *testing.T, err error, msg ...any) {
	t.Helper()
	if err != nil {
		c.fail(t, "unexpected error: %v%s", err, say(msg))
	}
}

func (c checker) FileExists(t *testing.T, p string, msg ...any) {
	t.Helper()
	if fi, err := os.Stat(p); err != nil || fi.IsDir() {
		c.fail(t, "no file at %s%s", p, say(msg))
	}
}

func (c checker) GreaterOrEqual(t *testing.T, got, floor int, msg ...any) {
	t.Helper()
	if got < floor {
		c.fail(t, "want >= %d, got %d%s", floor, got, say(msg))
	}
}

// TestShim_Fails pins the shim: a checker that never failed would pass every
// test in this package.
func TestShim_Fails(t *testing.T) {
	var failures []string
	c := checker{fail: func(_ *testing.T, f string, args ...any) { failures = append(failures, fmt.Sprintf(f, args...)) }}
	c.Empty(t, []string{"x"})
	c.Len(t, []string{}, 1)
	c.Equal(t, 1, 2)
	c.Contains(t, []string{"a"}, "b")
	c.Contains(t, "abc", "z")
	c.NotContains(t, []string{"a"}, "a")
	c.ElementsMatch(t, []string{"a"}, []string{"b"})
	c.ElementsMatch(t, []string{"a"}, nil)
	c.NoError(t, fmt.Errorf("boom"))
	c.FileExists(t, t.TempDir())
	c.GreaterOrEqual(t, 1, 2)
	if len(failures) != 11 {
		t.Fatalf("want 11 failures, got %d: %q", len(failures), failures)
	}
	failures = nil
	c.Empty(t, []string{})
	c.Empty(t, "")
	c.Len(t, "ab", 2)
	c.Equal(t, []string{"a"}, []string{"a"})
	c.Contains(t, "abc", "b")
	c.NotContains(t, []string{"a"}, "b")
	c.ElementsMatch(t, []string{"a", "b"}, []string{"b", "a"})
	c.ElementsMatch(t, nil, []string{})
	c.NoError(t, nil)
	c.GreaterOrEqual(t, 2, 2)
	if len(failures) != 0 {
		t.Fatalf("want no failures, got %q", failures)
	}
}
