package near

import "testing"

// The distance between names is an edit distance: none to itself, the
// same either way, at most the longer's length; Nearest and DidYouMean
// never panic, and Nearest names only candidates.
func FuzzNearest(f *testing.F) {
	f.Add("lines", "line", "bar")
	f.Add("", "--update", "\xff")
	f.Add("ünïcode", "unicode", "ü")
	f.Fuzz(func(t *testing.T, given, a, b string) {
		if d := distance(a, a); d != 0 {
			t.Errorf("distance(%q, itself) = %d", a, d)
		}
		if d, e := distance(a, b), distance(b, a); d != e || d > max(len(a), len(b)) {
			t.Errorf("distance(%q, %q) = %d, the other way %d", a, b, d, e)
		}
		for _, n := range Nearest(given, []string{a, b}) {
			if n != a && n != b {
				t.Errorf("Nearest(%q) named %q", given, n)
			}
		}
		_ = DidYouMean(Nearest(given, []string{a, b}))
	})
}
