// Package near finds what a mistyped word was most likely meant to be.
package near

import (
	"sort"
	"strings"
)

// Nearest returns the candidates a mistyped word was most likely meant to
// be: those it is the start of, and those one or two keystrokes away. Only
// the closest are returned, three at most, and none when nothing is close,
// since a wrong guess costs a reader more than no guess.
//
// Leading dashes are ignored on both sides, so -jsn is near --json.
func Nearest(given string, candidates []string) []string {
	g := strings.TrimLeft(given, "-")
	if g == "" {
		return nil
	}
	type scored struct {
		name string
		d    int
	}
	var near []scored
	for _, c := range candidates {
		name := strings.TrimLeft(c, "-")
		d := distance(g, name)
		if len(g) >= 2 && strings.HasPrefix(name, g) {
			d = min(d, 1)
		}
		// A word within two edits of a word no longer than two edits is
		// near everything.
		if d <= 2 && d < len(g) {
			near = append(near, scored{c, d})
		}
	}
	sort.SliceStable(near, func(i, j int) bool { return near[i].d < near[j].d })
	var out []string
	for _, s := range near {
		if s.d > near[0].d || len(out) == 3 {
			break
		}
		out = append(out, s.name)
	}
	return out
}

// DidYouMean is the end of an "unknown ..." sentence: nothing, or
// "; did you mean `a` or `b`?".
func DidYouMean(names []string) string {
	if len(names) == 0 {
		return ""
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = "`" + n + "`"
	}
	last := quoted[len(quoted)-1]
	if len(quoted) == 1 {
		return "; did you mean " + last + "?"
	}
	return "; did you mean " + strings.Join(quoted[:len(quoted)-1], ", ") + " or " + last + "?"
}

// distance is the number of single-character insertions, deletions and
// substitutions between two words (Levenshtein's). Names here are ASCII.
func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
