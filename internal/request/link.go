package request

import (
	"slices"
	"strings"
)

// linksStyle is whether a template directory's document links to its own
// style sheet: a `<link rel="stylesheet" href="style.css">` (or
// `./style.css`) outside an HTML comment, which a browser opening the
// directory loads. Such a document is sent style.css as a file, which its
// link loads in the same place in the cascade, and not as the request's
// css as well; one without the link is sent it as css, applied before the
// document's own styles. The link was a resource_not_found warning, and
// two cold runs of 2026-12-10 wanted it kept so the template previews
// styled in a browser (t106).
//
// A link marked alternate is not one: a browser does not apply it.
func linksStyle(html string) bool {
	for i := 0; i < len(html); {
		j := strings.IndexByte(html[i:], '<')
		if j < 0 {
			return false
		}
		i += j
		rest := html[i:]
		if strings.HasPrefix(rest, "<!--") {
			end := strings.Index(rest[4:], "-->")
			if end < 0 {
				return false
			}
			i += 4 + end + 3
			continue
		}
		if len(rest) > 5 && strings.EqualFold(rest[1:5], "link") && strings.ContainsRune(" \t\n\r\f/>", rune(rest[5])) {
			attrs, n := tagAttrs(rest[5:])
			rel := strings.Fields(strings.ToLower(attrs["rel"]))
			href := strings.TrimSpace(attrs["href"])
			if slices.Contains(rel, "stylesheet") && !slices.Contains(rel, "alternate") && (href == styleFile || href == "./"+styleFile) {
				return true
			}
			i += 5 + n
			continue
		}
		i++
	}
	return false
}

// tagAttrs reads a tag's attributes up to its `>`, the names in lower
// case, the first of a name kept, as a browser keeps it; and how many
// bytes it read.
func tagAttrs(s string) (map[string]string, int) {
	attrs := map[string]string{}
	i := 0
	for i < len(s) {
		for i < len(s) && strings.ContainsRune(" \t\n\r\f/", rune(s[i])) {
			i++
		}
		if i >= len(s) || s[i] == '>' {
			break
		}
		start := i
		for i < len(s) && !strings.ContainsRune(" \t\n\r\f/>=", rune(s[i])) {
			i++
		}
		name := strings.ToLower(s[start:i])
		for i < len(s) && strings.ContainsRune(" \t\n\r\f", rune(s[i])) {
			i++
		}
		value := ""
		if i < len(s) && s[i] == '=' {
			i++
			for i < len(s) && strings.ContainsRune(" \t\n\r\f", rune(s[i])) {
				i++
			}
			value, i = attrValue(s, i)
		}
		if _, seen := attrs[name]; !seen && name != "" {
			attrs[name] = value
		}
	}
	return attrs, min(i+1, len(s))
}

// attrValue is the value that starts at s[i]: quoted, to its closing
// quote, or bare, to a space or the tag's end; and where it stops.
func attrValue(s string, i int) (string, int) {
	if i < len(s) && (s[i] == '"' || s[i] == '\'') {
		q := s[i]
		end := strings.IndexByte(s[i+1:], q)
		if end < 0 {
			return s[i+1:], len(s)
		}
		return s[i+1 : i+1+end], i + 1 + end + 1
	}
	start := i
	for i < len(s) && !strings.ContainsRune(" \t\n\r\f>", rune(s[i])) {
		i++
	}
	return s[start:i], i
}
