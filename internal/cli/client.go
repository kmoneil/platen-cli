package cli

import (
	"errors"
	"flag"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/buildinfo"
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
// No key is sent: the server has no accounts yet, and what sends one is
// the credentials' card.
func (o *netOptions) client(inv *Invocation) (*api.Client, *report.Report) {
	base, err := api.ResolveBaseURL(inv.Getenv(api.EnvBaseURL))
	if err != nil {
		rep := report.Usage(err.Error(), "unset "+api.EnvBaseURL+" to use "+api.DefaultBaseURL)
		return nil, &rep
	}
	c := api.New(base, api.UserAgent(buildinfo.Version()))
	c.Timeout = time.Duration(o.timeout)
	c.Sleep = inv.sleep
	if o.noRetry {
		c.Retries = 0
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
	var p *api.Problem
	if errors.As(err, &p) {
		e := &report.Error{
			Code:       p.Code,
			Title:      p.Title,
			Detail:     p.Detail,
			Status:     p.Status,
			RetryAfter: p.RetryAfter,
			RequestID:  p.RequestID,
			Line:       p.Line,
			Column:     p.Column,
		}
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
			if p.KeyFrom != "" {
				// Where the key came from says which one to fix; the key
				// itself is never in a report.
				e.Hint = "the key from " + p.KeyFrom + " was refused"
			} else {
				e.Hint = "no key was sent"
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
		out[i] = report.Warning{Code: w.Code, Message: w.Message, Subject: w.Subject, Line: w.Line, Column: w.Column}
	}
	return out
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
