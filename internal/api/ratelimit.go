package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// RateLimit is what an answer's RateLimit header says of one of the
// server's limits (draft-ietf-httpapi-ratelimit-headers): how many more
// requests it lets through at once now, and how long until it lets
// through one more than that.
type RateLimit struct {
	// Policy names the limit, as RateLimit-Policy does: "minute", "day".
	Policy string
	// Left is how many more requests go through at once now: a=.
	Left int
	// Reset is how long until one more does: w=, whole seconds, at most
	// 2^31 of them.
	Reset time.Duration
}

// RateLimits reads the RateLimit headers of an answer: a list of limits
// such as `"minute";a=9;w=2, "day";a=99;w=25910`. A limit it cannot
// read, or that lacks a= or w=, is left out, so an answer with none, or
// with one in another shape, gives none.
func RateLimits(header http.Header) []RateLimit {
	var limits []RateLimit
	for _, line := range header.Values("RateLimit") {
		for _, member := range splitOutsideQuotes(line, ',') {
			if l, ok := rateLimit(member); ok {
				limits = append(limits, l)
			}
		}
	}
	return limits
}

// rateLimit reads one member of the list: a name, then its parameters.
func rateLimit(member string) (RateLimit, bool) {
	parts := splitOutsideQuotes(member, ';')
	name, ok := unquote(strings.TrimSpace(parts[0]))
	if !ok || name == "" {
		return RateLimit{}, false
	}
	l := RateLimit{Policy: name, Left: -1, Reset: -1}
	for _, p := range parts[1:] {
		key, value, _ := strings.Cut(strings.TrimSpace(p), "=")
		// A later parameter of a name replaces an earlier one (RFC 9651).
		switch key {
		case "a":
			l.Left = count(value)
		case "w":
			if n := count(value); n >= 0 {
				l.Reset = time.Duration(min(n, maxDeltaSeconds)) * time.Second
			} else {
				l.Reset = -1
			}
		}
	}
	return l, l.Left >= 0 && l.Reset >= 0
}

// count is a parameter's value as a number of no sign, -1 when it is not
// one. A number past what an int holds is the largest it holds: a long
// wait, or more left than any run asks for.
func count(value string) int {
	if value == "" || value[0] == '-' || value[0] == '+' {
		return -1
	}
	n, err := strconv.Atoi(value)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return -1
	}
	return n
}

// splitOutsideQuotes is s cut at each sep not inside a quoted string,
// where a backslash escapes the character after it.
func splitOutsideQuotes(s string, sep byte) []string {
	var parts []string
	quoted, escaped, start := false, false, 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case escaped:
			escaped = false
		case quoted && c == '\\':
			escaped = true
		case c == '"':
			quoted = !quoted
		case !quoted && c == sep:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}

// unquote is a name as written: a token as it stands, or a quoted string
// with its quotes and escapes taken out. A quoted string not closed, or
// with more after its close, is not a name.
func unquote(s string) (string, bool) {
	if !strings.HasPrefix(s, `"`) {
		return s, !strings.ContainsAny(s, `"\`)
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			if i+1 == len(s) {
				return "", false
			}
			i++
			b.WriteByte(s[i])
		case '"':
			return b.String(), i == len(s)-1
		default:
			b.WriteByte(c)
		}
	}
	return "", false
}
