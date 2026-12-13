package cli

import (
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/buildinfo"
	"github.com/kmoneil/platen-cli/internal/cred"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// netOptions are the options of every command that asks the server
// something.
type netOptions struct {
	timeout seconds
	noRetry bool
}

// bindNet declares them on a command's options.
func bindNet(fs *flag.FlagSet) *netOptions {
	o := &netOptions{timeout: seconds(api.DefaultTimeout)}
	fs.Var(&o.timeout, "timeout", "give up on a request after this `time`: seconds, or 30s, 2m")
	fs.BoolVar(&o.noRetry, "no-retry", false, "do not wait and ask again when the server says to wait a few seconds")
	return o
}

// seconds is a length of time as an option takes it: a number of seconds
// (45, 2.5), which is what is typed first, or a number with its unit
// (45s, 2m), as Go writes one.
type seconds time.Duration

func (s *seconds) String() string { return time.Duration(*s).String() }

func (s *seconds) Set(v string) error {
	d, err := time.ParseDuration(v)
	if err != nil {
		n, nerr := strconv.ParseFloat(v, 64)
		if nerr != nil {
			return errors.New("want seconds (45) or a time with its unit (45s, 2m)")
		}
		d = time.Duration(n * float64(time.Second))
	}
	if d <= 0 {
		return errors.New("want a time longer than nothing")
	}
	*s = seconds(d)
	return nil
}

// client is the client for this run: the server PLATEN_URL names, or the
// public one, called as these options say. The report is set, and the
// client nil, when the environment names a server that is not one.
//
// A key, when there is one for the server, is sent with every request.
func (o *netOptions) client(inv *Invocation) (*api.Client, *report.Report) {
	base, err := api.ResolveBaseURL(inv.Getenv(api.EnvBaseURL))
	if err != nil {
		rep := report.Usage(err.Error(), "unset "+api.EnvBaseURL+" to use "+api.DefaultBaseURL)
		return nil, &rep
	}
	c := api.New(base, api.UserAgent(buildinfo.Version()))
	inv.client = c
	c.Timeout = time.Duration(o.timeout)
	c.Sleep = inv.sleep
	if o.noRetry {
		c.Retries = 0
	}
	// Asked on every request, so a key is read where and when it is
	// sent, and never kept in a report.
	creds := inv.credentials()
	c.Authorize = func(req *http.Request) (string, error) {
		inv.keyFrom = ""
		found, err := creds.For(base)
		if err != nil || found == nil {
			return "", err
		}
		if err := cred.CheckTransport(req.URL, found.From); err != nil {
			return "", err
		}
		req.Header.Set("Authorization", found.Key.Header())
		inv.keyFrom = found.From
		return found.From, nil
	}
	if !inv.JSON {
		// The one thing said before the end: a wait would otherwise look
		// like a hang. Under --json the object is all there is, and the
		// time the run took is the only sign.
		c.OnWait = func(w api.Wait) {
			fmt.Fprintf(inv.Stderr, "platen %s: the server asked for a wait of %s; asking again after it (%d of %d)\n",
				inv.Command.Name, w.After, w.Try, w.Of)
		}
	}
	return c, nil
}

// failure is the report of a request that did not succeed: the server's
// refusal in its own words, or what stood in the way of an answer. base
// is the server that was asked.
//
// A refusal's line and column, and its warnings' (strict_failed), come
// with no file: the caller, which knows what was sent, names it.
func failure(err error, base string) report.Report {
	var ce *cred.Error
	if errors.As(err, &ce) {
		return report.Report{Exit: exitcode.Auth, Error: &report.Error{
			Code: ce.Code, Title: ce.Title, Detail: ce.Detail, Hint: ce.Hint,
		}}
	}
	var p *api.Problem
	if errors.As(err, &p) {
		e := &report.Error{
			Code:       p.Code,
			Title:      p.Title,
			Detail:     p.Detail,
			Status:     p.Status,
			RetryAfter: p.RetryAfter,
			RequestID:  p.RequestID,
		}
		e.File, e.Line, e.Column, e.IncludedAt = inPartial(p.Line, p.Column, p.File, p.FileLine, p.FileColumn)
		if e.Code == "" {
			// A problem from the server's framework and not from platen
			// (a path that is not there) has no code; its status is the
			// one stable thing about it.
			e.Code = "http_" + strconv.Itoa(p.Status)
		}
		if strings.HasPrefix(p.Type, "https://") || strings.HasPrefix(p.Type, "http://") {
			e.Docs = p.Type
		}
		e.Hint = hints[p.Code]
		if p.Status == http.StatusUnauthorized || p.Status == http.StatusForbidden {
			// Where the key came from says which one to fix; the key
			// itself is never in a report. Asking again changes nothing.
			switch p.KeyFrom {
			case "":
				e.Hint = "no key was sent; give one in " + cred.EnvKey
			case cred.EnvKey:
				e.Hint = "the key from " + p.KeyFrom + " was refused: correct it, or unset it to ask without one"
			default:
				e.Hint = "the key from " + p.KeyFrom + " was refused: correct it, or take it out of that file"
			}
		}
		return report.Report{
			Exit:            exitcode.ForProblem(p.Code, p.Status),
			Warnings:        warnings(p.Warnings),
			WarningsDropped: p.WarningsDropped,
			Limits:          limits(p.Limits),
			Error:           e,
		}
	}

	e := &report.Error{Code: report.CodeNetwork, Title: "The server could not be reached", Detail: err.Error()}
	var te *api.TransportError
	if errors.As(err, &te) && te.Status != 0 {
		e.Code, e.Title, e.Status = report.CodeBadAnswer, "The answer was not the server's", te.Status
	}
	if base != api.DefaultBaseURL {
		e.Hint = api.EnvBaseURL + " is set, and points platen at " + base
	}
	return report.Report{Exit: exitcode.Unavailable, Error: e}
}

// hints is what to do next for the refusals whose detail says what was
// wrong and not what to change. The server's words are kept as they are;
// a hint is a line under them.
var hints = map[string]string{
	"quota_exhausted": "`platen validate` spends none of the day: it still says what a render would be",
	"strict_failed":   "nothing was made and nothing counted; fix each warning, or draw it without --strict",
	"page_not_found":  "--page counts from 1; `platen validate` says how many pages the document has",
	"png_too_large":   "draw it at a lower --scale",
}

// warnings is the server's warnings as the report carries them, each
// with no file yet.
func warnings(from []api.Warning) []report.Warning {
	if len(from) == 0 {
		return nil
	}
	out := make([]report.Warning, len(from))
	for i, w := range from {
		out[i] = report.Warning{Code: w.Code, Message: w.Message, Subject: w.Subject}
		out[i].File, out[i].Line, out[i].Column, out[i].IncludedAt = inPartial(w.Line, w.Column, w.File, w.FileLine, w.FileColumn)
	}
	return out
}

// inPartial is a place as the server gave it (platen t188): for one in a
// partial, the partial's name among the request's files and its place
// there, and where html includes it, which placeIn puts in their files on
// disk; for one in html, line and column as they came.
func inPartial(line, column *int, file string, fileLine, fileColumn *int) (string, *int, *int, *report.Place) {
	if file == "" {
		return "", line, column, nil
	}
	var at *report.Place
	if line != nil {
		at = &report.Place{Line: line, Column: column}
	}
	return file, fileLine, fileColumn, at
}

// limits is what an answer said of the caller's limits, by each one's
// name; nil when it said nothing.
func limits(from []api.RateLimit) map[string]report.Limit {
	if len(from) == 0 {
		return nil
	}
	out := make(map[string]report.Limit, len(from))
	for _, l := range from {
		out[l.Policy] = report.Limit{Left: int64(l.Left), ResetsIn: int64(l.Reset / time.Second)}
	}
	return out
}

// sheet is the paper the server said a document is on, nil when it said
// none.
func sheet(from *api.Sheet) *report.Sheet {
	if from == nil {
		return nil
	}
	return &report.Sheet{Name: from.Name, Landscape: from.Landscape, WidthMM: from.WidthMM, HeightMM: from.HeightMM, Default: from.Default}
}

// standIns is each font family the document names that another draws.
func standIns(from []api.StandIn) []report.StandIn {
	if len(from) == 0 {
		return nil
	}
	out := make([]report.StandIn, len(from))
	for i, s := range from {
		out[i] = report.StandIn{Named: s.Named, Family: s.Family}
	}
	return out
}

// standInNote is the note for a document whose fonts are drawn by
// others. The server does not warn of it, since the document draws, and
// it is what a reader who named the font would not see in a verdict of
// "valid". Names that one family draws are said together, and the whole
// is one short line: it is said on every validation of such a document.
// "" when there are none.
func standInNote(from []report.StandIn) string {
	var families []string
	named := map[string][]string{}
	for _, s := range from {
		if _, ok := named[s.Family]; !ok {
			families = append(families, s.Family)
		}
		named[s.Family] = append(named[s.Family], s.Named)
	}
	parts := make([]string, len(families))
	for i, f := range families {
		n := named[f]
		names := n[0]
		if len(n) > 1 {
			names = strings.Join(n[:len(n)-1], ", ") + " and " + n[len(n)-1]
		}
		parts[i] = names + " in " + f
	}
	if len(parts) == 0 {
		return ""
	}
	return "drawn in the server's fonts: " + strings.Join(parts, "; ")
}

// fallbacks is each font family that drew characters none of the fonts
// the CSS names has.
func fallbacks(from []api.Fallback) []report.Fallback {
	if len(from) == 0 {
		return nil
	}
	out := make([]report.Fallback, len(from))
	for i, f := range from {
		out[i] = report.Fallback{Family: f.Family, Characters: f.Characters}
	}
	return out
}

// pageMap is the server's page map as the report carries it, nil for
// none.
func pageMap(from []api.PageStart) []report.PageStart {
	if len(from) == 0 {
		return nil
	}
	out := make([]report.PageStart, len(from))
	for i, p := range from {
		out[i] = report.PageStart{Page: p.Page, Starts: p.Starts, Continues: p.Continues, FilledPercent: p.FilledPercent, Blank: p.Blank}
	}
	return out
}

// fallbackNote is the note for a document some of whose characters no
// font the CSS names has, as a superscript minus under Liberation Serif
// (platen t192), said as standInNote is and beside it: the server does
// not warn of it either. The characters are quoted, since one may be a
// mark or a space; "" when there are none.
func fallbackNote(from []report.Fallback) string {
	parts := make([]string, 0, len(from))
	for _, f := range from {
		parts = append(parts, strconv.Quote(f.Characters)+" in "+f.Family)
	}
	if len(parts) == 0 {
		return ""
	}
	return "drawn in the server's fonts, as no font the CSS names has them: " + strings.Join(parts, "; ")
}

// credentials is where a key for a server is looked for: PLATEN_KEY in
// the environment, then the credentials file in the user's config
// directory.
func (e Env) credentials() cred.Provider {
	configDir := os.UserConfigDir
	if e.ConfigDir != nil {
		configDir = e.ConfigDir
	}
	path := ""
	if dir, err := configDir(); err == nil && dir != "" {
		path = filepath.Join(dir, "platen", "credentials.json")
	}
	return cred.Chain{cred.Env(e.Getenv), cred.File{Path: path}}
}
