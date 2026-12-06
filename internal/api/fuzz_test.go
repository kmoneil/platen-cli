package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Whatever stands where the server's problem document should (a proxy's
// page, a problem document, bytes that are not text), refusal makes an
// error of it that reads as text, with no wait less than none and the
// status the answer came with.
func FuzzRefusal(f *testing.F) {
	f.Add(503, "text/html; charset=utf-8", "", []byte("<html><head><title>502 Bad Gateway</title></head><body>nginx</body></html>"))
	f.Add(429, "application/problem+json", "30", []byte(`{"type":"https://pdf.littleguy.dev/docs/errors#rate_limited","code":"rate_limited","title":"Too many requests","detail":"wait","status":429,"request_id":"r1"}`))
	f.Add(422, "application/problem+json", "", []byte(`{"code":"strict_failed","title":"t","warnings":[{"code":"field_missing","message":"m","subject":"s","line":1,"column":2}],"warnings_dropped":3,"line":4,"column":5}`))
	f.Add(400, "application/json", "Wed, 21 Oct 2015 07:28:00 GMT", []byte(`{"code":"bad_parameter","title":"w"}`))
	f.Add(302, "", "", []byte{})
	f.Add(500, "text/plain", "-1", []byte("\xff\xfe not text"))
	f.Add(403, "text/html", "", []byte("<TITLE>Forbidden &amp; gone</TITLE>"))
	f.Add(400, "AppliCAtion/json", "Wed, 01 OCt 2700 0:00:00 GMT", []byte(`{"title":"0"}`))
	f.Fuzz(func(t *testing.T, status int, contentType, retry string, body []byte) {
		status = 300 + int(uint(status)%300)
		res := &http.Response{
			StatusCode: status,
			Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
			Header:     http.Header{"Content-Type": {contentType}, "Retry-After": {retry}, "Location": {"/elsewhere"}},
			Body:       io.NopCloser(bytes.NewReader(body)),
		}
		err := refusal(res)
		if err == nil {
			t.Fatal("refusal returned no error")
		}
		if !utf8.ValidString(err.Error()) || err.Error() == "" {
			t.Errorf("the error does not read as text: %q", err.Error())
		}
		var p *Problem
		if errors.As(err, &p) && (p.RetryAfter < 0 || p.RetryAfter > maxDeltaSeconds || p.Status != status) {
			t.Errorf("problem: retryAfter %d, status %d (answered %d)", p.RetryAfter, p.Status, status)
		}
	})
}

// What excerpt quotes from a body of text is text: a title or a line,
// never cut inside a character, whatever the body holds before it.
func FuzzExcerpt(f *testing.F) {
	for _, s := range []string{
		"<html><head><title>502 Bad Gateway</title></head></html>", "upstream connect error\nmore",
		strings.Repeat("İ", 4) + "<title>x</title>", "Ⱥ<TITLE>y</TITLE>", "<title>&amp;é</title>", strings.Repeat("é", 130),
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		got := excerpt(body)
		if !utf8.Valid(body) || got == "an empty body" {
			return
		}
		text, err := strconv.Unquote(strings.TrimSuffix(got, "..."))
		if err != nil || text == "" || !utf8.ValidString(text) {
			t.Errorf("excerpt(%q) = %s: not a quoted piece of text (%v)", body, got, err)
		}
	})
}

// A RateLimit header, whatever it holds, gives limits with a name, none
// left below zero and a wait of none to 2^31 seconds.
func FuzzRateLimits(f *testing.F) {
	for _, s := range []string{`"minute";a=9;w=2, "day";a=99;w=25910`, `minute;a=0;w=2`, `"a,b;c";a=1;w=1`, `"d\"e";a=2;w=2`, `"x\`, `limit=10, remaining=1, reset=7`, `"m";a=99999999999999999999;w=-1`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		for _, l := range RateLimits(http.Header{"Ratelimit": {line}}) {
			if l.Policy == "" || l.Left < 0 || l.Reset < 0 || l.Reset > maxDeltaSeconds*time.Second || l.Reset%time.Second != 0 {
				t.Errorf("RateLimits(%q) gave %+v", line, l)
			}
		}
	})
}

// A Cache-Control header lets an answer be kept for no time, or some:
// never less than none nor more than 2^31 seconds, and a max-age written
// as a number of seconds in that range is that long exactly. A Retry-After
// is a wait of none to 2^31 seconds.
func FuzzMaxAge(f *testing.F) {
	for _, s := range []string{"max-age=300", "public, max-age=60", "no-store", `max-age="5"`, "max-age=-1", "MAX-AGE=10, no-cache", "max-age=99999999999", "Wed, 01 Oct 2700 00:00:00 GMT", "30", "-1"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, header string) {
		d := maxAge(header)
		if d < 0 || d > maxDeltaSeconds*time.Second {
			t.Errorf("maxAge(%q) = %v", header, d)
		}
		if name, value, ok := strings.Cut(header, "="); ok && strings.EqualFold(name, "max-age") {
			if n, err := strconv.ParseUint(value, 10, 64); err == nil && n > 0 && n <= maxDeltaSeconds && d != time.Duration(n)*time.Second {
				t.Errorf("maxAge(%q) = %v, want %d s", header, d, n)
			}
		}
		if n := retryAfter(header, time.Unix(0, 0)); n < 0 || n > maxDeltaSeconds {
			t.Errorf("retryAfter(%q) = %d", header, n)
		}
	})
}

// answering is a transport whose every answer is the one given.
type answering struct {
	header http.Header
	body   []byte
}

func (a answering) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK", Header: a.header,
		Body: io.NopCloser(bytes.NewReader(a.body)), Request: r,
	}, nil
}

// A 200 whose body is anything: a render is an error, or a document of one
// format whose bytes have the hash it is given with; a verdict is valid
// or says why not; a GET is a JSON object, kept for no longer than 2^31
// seconds. An error reads as text.
func FuzzAnswer(f *testing.F) {
	pdf := []byte("%PDF-1.7\n%%EOF\n")
	sum := sha256.Sum256(pdf)
	good, _ := json.Marshal(map[string]any{"pdf": pdf, "pages": 1, "size": len(pdf), "sha256": hex.EncodeToString(sum[:]), "render_ms": 3, "renderer": "r1", "warnings": []any{}})
	for _, s := range []string{
		string(good),
		`{"png":"iVBORw0KGgo=","pages":2,"page":1,"width":10,"height":20,"sha256":"","warnings":[{"code":"c","message":"m","line":1,"column":2}]}`,
		`{"pdf":"JVBERg==","png":"iVBO"}`, `{"pdf":"JVBERg==","size":99}`, `{"pdf":"JVBERg==","sha256":"00"}`, `{"pdf":"not base64"}`,
		`{"valid":true,"error":null,"warnings":[],"pages":1,"size":4000,"sha256":"ab","render_ms":3,"renderer":"r1"}`,
		`{"valid":false,"error":null}`, `{"valid":false,"error":{"code":"template_invalid","title":"t","line":1,"column":1}}`,
		`{"fonts":{"families":["Inter"]}}`, `[]`, `"x"`, ``, `{`, "\xff",
	} {
		f.Add(uint8(0), "max-age=3600", `"minute";a=9;w=2`, []byte(s))
		f.Add(uint8(1), "no-store", "", []byte(s))
		f.Add(uint8(2), "public, max-age=99999999999", `"day";a=-1;w=x`, []byte(s))
	}
	f.Fuzz(func(t *testing.T, which uint8, cacheControl, rateLimit string, body []byte) {
		c := New("https://pdf.example", "fuzz")
		c.Retries = 0
		c.HTTP = &http.Client{Transport: answering{
			header: http.Header{"Content-Type": {"application/json"}, "Cache-Control": {cacheControl}, "Ratelimit": {rateLimit}},
			body:   body,
		}}
		ctx := context.Background()
		var err error
		switch which % 3 {
		case 0:
			var a *Answer
			if a, err = c.Render(ctx, []byte(`{}`)); err == nil {
				got := sha256.Sum256(a.Bytes)
				if len(a.Bytes) == 0 || (a.Format != "pdf" && a.Format != "png") || a.SHA256 != hex.EncodeToString(got[:]) {
					t.Errorf("render answered %d bytes of %q with the hash %s", len(a.Bytes), a.Format, a.SHA256)
				}
			}
		case 1:
			var v *Verdict
			if v, err = c.Validate(ctx, []byte(`{}`)); err == nil && !v.Valid && v.Refused == nil {
				t.Errorf("a verdict that is not valid and gives no reason: %s", body)
			}
		default:
			var raw json.RawMessage
			var age time.Duration
			if raw, age, err = c.Get(ctx, "/v1/capabilities"); err == nil {
				var o map[string]json.RawMessage
				if json.Unmarshal(raw, &o) != nil || o == nil || age < 0 || age > maxDeltaSeconds*time.Second {
					t.Errorf("get answered %s, kept for %v", raw, age)
				}
			}
		}
		if err != nil && (err.Error() == "" || !utf8.ValidString(err.Error())) {
			t.Errorf("the error does not read as text: %q", err.Error())
		}
	})
}
