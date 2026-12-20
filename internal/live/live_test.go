//go:build live

package live

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/examples"
)

// EnvRecorded names the directory of a fresh set of recordings, written
// by scripts/record.sh with PLATEN_RECORD_OUT. make live sets both.
const EnvRecorded = "PLATEN_RECORDED"

func client(t *testing.T) *api.Client {
	t.Helper()
	base, err := api.ResolveBaseURL(os.Getenv(api.EnvBaseURL))
	if err != nil {
		t.Fatal(err)
	}
	return api.New(base, api.UserAgent("live-test"))
}

// Each recording the tests answer with, recorded again just now, has the
// shape it had: the same status and headers, the same fields with the
// same kinds of value, the same problem code, and a document of the same
// format whose bytes have the hash the answer gives. Values are not
// compared: a request id, a wait, or the renderer's version may change
// and the client read them the same. A recording whose bytes changed is
// logged: make record would rewrite it, and the diff is the review.
func TestTheRecordingsStillHold(t *testing.T) {
	fresh := os.Getenv(EnvRecorded)
	if fresh == "" {
		t.Skip("set " + EnvRecorded + " to a directory scripts/record.sh wrote: make live does")
	}
	files, err := filepath.Glob(filepath.Join(apitest.Dir(t), "*.http"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no recordings: %v", err)
	}
	uncounted := countsNothing(t, fresh)
	var changed []string
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".http")
		if strings.HasSuffix(name, ".byhand") {
			continue
		}
		t.Run(name, func(t *testing.T) {
			if _, err := os.Stat(filepath.Join(fresh, name+".http")); err != nil && uncounted && (name == "unauthorized" || name == "rate_limited") {
				t.Skip("a server that counts nothing refuses no key and never says to wait, so record.sh did not record it")
			}
			was := apitest.Load(t, name)
			now := apitest.LoadFrom(t, fresh, name)
			if now.Status != was.Status {
				t.Errorf("status %d, was %d", now.Status, was.Status)
			}
			for _, h := range []string{"Content-Type", "Cache-Control"} {
				if now.Header.Get(h) != was.Header.Get(h) {
					t.Errorf("%s %q, was %q", h, now.Header.Get(h), was.Header.Get(h))
				}
			}
			// The client reads these, so one that comes or goes is a
			// change to it; their values are fixed by record.sh.
			for _, h := range []string{"Retry-After", "RateLimit", "RateLimit-Policy"} {
				if uncounted && h != "Retry-After" {
					continue
				}
				if (now.Header.Get(h) == "") != (was.Header.Get(h) == "") {
					t.Errorf("%s %q, was %q", h, now.Header.Get(h), was.Header.Get(h))
				}
			}
			sameShape(t, was.Body, now.Body)
			if name == "validate_filter_refused" {
				sameDetail(t, was.Body, now.Body)
			}
			documents(t, now.Body)
			if !sameFile(t, file, filepath.Join(fresh, name+".http")) {
				changed = append(changed, name)
			}
		})
	}
	if len(changed) > 0 {
		t.Logf("%d recordings are not the committed bytes, which make record would rewrite: %s",
			len(changed), strings.Join(changed, ", "))
	}
}

// countsNothing reports whether the server counts nothing, as a dev build
// does (platen's README, "Operator keys"): its answer to a validation with
// no key, fresh from record.sh, has no RateLimit header. Its answers are
// then compared without their RateLimit headers. pdf.littleguy.dev must
// count: when it does not, a caller is never told what is left, and the
// recordings that say so fail as they should.
func countsNothing(t *testing.T, fresh string) bool {
	t.Helper()
	if apitest.LoadFrom(t, fresh, "validate_clean").Header.Get("RateLimit") != "" {
		return false
	}
	base, err := api.ResolveBaseURL(os.Getenv(api.EnvBaseURL))
	if err != nil {
		t.Fatal(err)
	}
	if base == api.DefaultBaseURL {
		t.Errorf("%s answered a validation with no key with no RateLimit header", base)
		return false
	}
	t.Logf("%s counts nothing, as a dev build does: its RateLimit headers, unauthorized and rate_limited are not compared", base)
	return true
}

func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	x, err := os.ReadFile(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := os.ReadFile(b)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Equal(x, y)
}

// sameDetail compares the words of a verdict's error, where the client
// reads them: the hint for a filter called wrongly stopped with no test
// red when the server worded its refusal another way (t158).
func sameDetail(t *testing.T, was, now []byte) {
	t.Helper()
	detail := func(body []byte) string {
		var v struct {
			Error struct {
				Detail string `json:"detail"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &v); err != nil {
			t.Fatal(err)
		}
		return v.Error.Detail
	}
	if a, b := detail(was), detail(now); a != b {
		t.Errorf("the detail is worded another way, and filterHint (internal/cli/nearest.go) reads it:\n now %s\n was %s", b, a)
	}
}

// sameShape compares two JSON bodies by their shape, and a problem's code.
func sameShape(t *testing.T, was, now []byte) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(was, &a); err != nil {
		t.Fatalf("the recording is not JSON: %v", err)
	}
	if err := json.Unmarshal(now, &b); err != nil {
		t.Fatalf("the answer is not JSON: %v: %.200s", err, now)
	}
	sa, sb := map[string]string{}, map[string]string{}
	shape(a, "", sa)
	shape(b, "", sb)
	// A field gone, or of another kind, may be one the client reads: a
	// failure. A new one is not: the client ignores a field it does not
	// know, as RFC 9457 asks of a problem document's, so it is logged for
	// make record to pick up.
	var diffs, added []string
	for path, kind := range sa {
		switch other, ok := sb[path]; {
		case !ok:
			diffs = append(diffs, path+": gone (was "+kind+")")
		case other != kind:
			diffs = append(diffs, path+": "+other+", was "+kind)
		}
	}
	for path, kind := range sb {
		if _, ok := sa[path]; !ok {
			added = append(added, path+": new ("+kind+")")
		}
	}
	sort.Strings(diffs)
	sort.Strings(added)
	for _, d := range diffs {
		t.Error(d)
	}
	for _, a := range added {
		t.Log(a)
	}
	oa, _ := a.(map[string]any)
	ob, _ := b.(map[string]any)
	if code, ok := oa["code"]; ok && ob["code"] != code {
		t.Errorf("code %v, was %v", ob["code"], code)
	}
}

// shape records the kind of every value under path: "object", "array",
// "string", "number", "bool" or "null". An array's elements are all at
// path[], so a list of two warnings has the shape of a list of one.
func shape(v any, path string, out map[string]string) {
	switch v := v.(type) {
	case map[string]any:
		out[path] = "object"
		for k, x := range v {
			shape(x, path+"."+k, out)
		}
	case []any:
		out[path] = "array"
		for _, x := range v {
			shape(x, path+"[]", out)
		}
	case string:
		out[path] = "string"
	case float64:
		out[path] = "number"
	case bool:
		out[path] = "bool"
	case nil:
		out[path] = "null"
	}
}

// documents checks each document an answer carries: a render's pdf or
// png, whose bytes must hash to the answer's sha256 and be of their
// format, and a draft's png.
func documents(t *testing.T, body []byte) {
	t.Helper()
	var a struct {
		PDF    *string `json:"pdf"`
		PNG    *string `json:"png"`
		SHA256 *string `json:"sha256"`
		Draft  *struct {
			PNG string `json:"png"`
		} `json:"draft"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return // sameShape has said so
	}
	check := func(field, encoded, magic string, hash *string) {
		data, err := base64.StdEncoding.DecodeString(encoded)
		switch {
		case err != nil:
			t.Errorf("%s is not base64: %v", field, err)
			return
		case !bytes.HasPrefix(data, []byte(magic)):
			t.Errorf("%s does not start %q: %.16q", field, magic, data)
		}
		if hash != nil {
			sum := sha256.Sum256(data)
			if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, *hash) {
				t.Errorf("%s hashes to %s, and the answer says %s", field, got, *hash)
			}
		}
	}
	if a.PDF != nil {
		check("pdf", *a.PDF, "%PDF-", a.SHA256)
	}
	if a.PNG != nil {
		check("png", *a.PNG, "\x89PNG\r\n\x1a\n", a.SHA256)
	}
	if a.Draft != nil {
		check("draft.png", a.Draft.PNG, "\x89PNG\r\n\x1a\n", nil)
	}
}

// The list of examples built into the binary is the server's, as it
// answers it now: what `platen examples` shows when the server cannot be
// asked. One that is not is out of date: make examples writes it again.
func TestTheBuiltInExamplesAreTheServers(t *testing.T) {
	raw, _, err := client(t).Get(t.Context(), "/v1/examples")
	if err != nil {
		t.Fatal(err)
	}
	now, err := examples.Parse(raw)
	if err != nil {
		t.Fatalf("the server's list: %v", err)
	}
	built := examples.Builtin()
	if slugs(now) != slugs(built) {
		t.Errorf("the server lists %s; the binary has %s: run make examples and review its diff",
			slugs(now), slugs(built))
		return
	}
	for i := range now {
		if d := fieldsDiffering(built[i], now[i]); d != "" {
			t.Errorf("%s: the server's %s is not the binary's: run make examples and review its diff", now[i].Slug, d)
		}
	}
}

func slugs(x examples.Index) string {
	var s []string
	for _, e := range x {
		s = append(s, e.Slug)
	}
	return strings.Join(s, " ")
}

// fieldsDiffering names the fields of an entry the server changed, "" for
// none.
func fieldsDiffering(was, now examples.Example) string {
	var d []string
	for _, f := range []struct {
		name string
		same bool
	}{
		{"group", was.Group == now.Group}, {"name", was.Name == now.Name}, {"about", was.About == now.About},
		{"pages", was.Pages == now.Pages}, {"request", was.Request == now.Request}, {"pdf", was.PDF == now.PDF},
	} {
		if !f.same {
			d = append(d, f.name)
		}
	}
	return strings.Join(d, ", ")
}

// Every example built into the binary still validates with nothing to
// warn about: what `platen examples` promises. A validation spends none
// of the day's documents, and these are paced under the minute's rate by
// what its RateLimit header says is left.
func TestEveryBuiltInExampleValidatesWithNothingToWarnAbout(t *testing.T) {
	c := client(t)
	for _, e := range examples.Builtin() {
		body, ok := examples.Request(e.Slug)
		if !ok {
			t.Errorf("%s: listed, and no request built in", e.Slug)
			continue
		}
		v, err := validate(t, c, body)
		switch {
		case err != nil:
			t.Errorf("%s: %v", e.Slug, err)
		case !v.Valid:
			t.Errorf("%s: not valid: %+v", e.Slug, v.Refused)
		case len(v.Warnings) > 0 || v.WarningsDropped > 0:
			t.Errorf("%s: %d warnings: %+v", e.Slug, len(v.Warnings)+v.WarningsDropped, v.Warnings)
		case v.Pages != e.Pages:
			t.Errorf("%s: %d pages, and the list says %d", e.Slug, v.Pages, e.Pages)
		}
	}
}

// validate asks for a verdict, waiting out the minute's rate: before a
// request when the last answer left none of the minute, and after a
// refusal for it, since record.sh spends the minute on purpose just
// before make live gets here.
func validate(t *testing.T, c *api.Client, body []byte) (*api.Verdict, error) {
	t.Helper()
	for try := 0; ; try++ {
		v, err := c.Validate(t.Context(), body)
		var p *api.Problem
		if errors.As(err, &p) && p.Code == "rate_limited" && try < 3 {
			wait := time.Duration(max(p.RetryAfter, 1)+1) * time.Second
			t.Logf("the minute is spent; waiting %s", wait)
			time.Sleep(wait)
			continue
		}
		if err == nil {
			paceAfter(t, v.Limits)
		}
		return v, err
	}
}

// paceAfter waits until the minute lets one more request through, when
// the answer said it would not.
func paceAfter(t *testing.T, limits []api.RateLimit) {
	t.Helper()
	for _, l := range limits {
		if l.Policy == "minute" && l.Left < 1 {
			t.Logf("none of the minute left; waiting %s", l.Reset+time.Second)
			time.Sleep(l.Reset + time.Second)
		}
	}
}
