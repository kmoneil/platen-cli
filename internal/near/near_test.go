package near

import (
	"strings"
	"testing"
)

func TestNearest(t *testing.T) {
	names := []string{"render", "validate", "examples", "skill", "version", "help"}
	cases := []struct {
		given string
		want  string
	}{
		{"rendr", "render"},
		{"redner", "render"},
		{"validat", "validate"},
		{"val", "validate"},
		{"example", "examples"},
		{"skil", "skill"},
		{"x", ""},
		{"document", ""},
		{"", ""},
	}
	for _, c := range cases {
		got := strings.Join(Nearest(c.given, names), ",")
		if got != c.want {
			t.Errorf("Nearest(%q) = %q, want %q", c.given, got, c.want)
		}
	}
	if got := DidYouMean([]string{"a", "b", "c"}); got != "; did you mean `a`, `b` or `c`?" {
		t.Errorf("DidYouMean of three = %q", got)
	}
}
