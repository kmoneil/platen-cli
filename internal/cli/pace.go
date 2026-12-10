package cli

import (
	"context"
	"sync"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
)

// pacer keeps a run of several within the server's limits, so that none
// of its requests is refused for coming too fast. It guesses nothing:
// every answer says how many more requests go through at once now, and
// how long until one more does (the RateLimit header), and the next
// request waits for that. Until an answer has said, nothing is held.
//
// The limits that count documents over a day or a month are kept apart:
// no wait within a run brings one of those back, so they say how many of
// the inputs can be made at all (documentsLeft).
type pacer struct {
	env Env
	// waiting, when set, is told of the first wait: without a word a
	// paced run looks like one that hangs.
	waiting func(time.Duration)

	mu sync.Mutex
	// known is whether an answer has said what the limit leaves. left is
	// how many more may go now, and until when one more may once those
	// have: granted is whether that one has gone.
	known   bool
	left    int
	until   time.Time
	granted bool
	// inflight is the requests sent and not yet answered.
	inflight int
	// news is closed when an answer comes or a request ends, for those
	// who wait on what the next answer says.
	news chan struct{}
	// last is the latest word of each limit, in the order first heard.
	last []api.RateLimit
	said bool
	// held is when a hold ends: until then no request goes, whatever an
	// answer's RateLimit says, as the wait a refusal named is one that
	// header does not count (hold). holds is how many have begun.
	held  time.Time
	holds int
}

// longestPace is the longest the pace waits for one request. A limit that
// asks for more is not one a run sits through: the request goes, the
// server refuses it, and the run stops on what the server says.
const longestPace = 2 * time.Minute

func newPacer(env Env) *pacer {
	return &pacer{env: env, news: make(chan struct{})}
}

// counts is whether a limit counts documents over a long span, and not
// requests over a short one.
func counts(policy string) bool { return policy == "day" || policy == "month" }

// wait waits until the next request may go, or until ctx ends. Each wait
// that returns nil is followed by one done. The ticket is how many holds
// had begun when the request was let go, for hold.
func (p *pacer) wait(ctx context.Context) (ticket int, err error) {
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		p.mu.Lock()
		now := p.env.now()
		if now.Before(p.held) {
			d := p.held.Sub(now)
			p.mu.Unlock()
			if err := p.env.sleep(ctx, d); err != nil {
				return 0, err
			}
			continue
		}
		switch {
		case !p.known:
		case p.left > 0:
			p.left--
		case !p.granted && (!now.Before(p.until) || p.until.Sub(now) > longestPace):
			p.granted = true
		case !p.granted:
			d := p.until.Sub(now)
			say := p.waiting
			if p.said {
				say = nil
			}
			p.said = true
			p.mu.Unlock()
			if say != nil {
				say(d)
			}
			if err := p.env.sleep(ctx, d); err != nil {
				return 0, err
			}
			continue
		default:
			// The one request the wait freed has gone: what its answer
			// says decides the next.
			news := p.news
			p.mu.Unlock()
			select {
			case <-news:
			case <-ctx.Done():
				return 0, ctx.Err()
			}
			continue
		}
		p.inflight++
		ticket = p.holds
		p.mu.Unlock()
		return ticket, nil
	}
}

// done is the end of a request wait let through, answered or not.
func (p *pacer) done() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.inflight--
	if p.inflight == 0 && p.known && p.left == 0 && p.granted {
		// It ended with no word of the limit (the server was not
		// reached), and no request is out to bring one: nothing is known.
		p.known = false
	}
	p.tell()
}

// tell wakes those who wait on news.
func (p *pacer) tell() {
	close(p.news)
	p.news = make(chan struct{})
}

// heard is what an answer said of the server's limits. Of those that
// count requests, the one that leaves the fewest sets the pace. The
// requests still out are taken from what it leaves: the answer came
// before the server had counted them, or may have.
func (p *pacer) heard(limits []api.RateLimit) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.env.now()
	var pace *api.RateLimit
	for i, l := range limits {
		p.keep(l)
		if counts(l.Policy) {
			continue
		}
		if pace == nil || l.Left < pace.Left || (l.Left == pace.Left && l.Reset > pace.Reset) {
			pace = &limits[i]
		}
	}
	if pace == nil {
		return
	}
	others := max(p.inflight-1, 0)
	p.known, p.left, p.until, p.granted = true, max(pace.Left-others, 0), now.Add(pace.Reset), false
	p.tell()
}

// hold keeps every request back for d, from now: the request wait let
// go with ticket was refused and told to wait that long, for a limit no
// RateLimit field counts (the time a run's documents keep the renderers
// busy, platen t115). A wait past longestPace is not one a run sits
// through, and is not held: ok is false.
//
// A hold that began after the request was let go is one the refusal is
// of too (two workers refused at once): it is not held again, and fresh
// is false, so the wait is said once. Its answer may come after that
// hold is over, and holding again from then would wait twice.
func (p *pacer) hold(d time.Duration, ticket int) (ok, fresh bool) {
	if d <= 0 || d > longestPace {
		return false, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ticket < p.holds {
		return true, false
	}
	p.holds++
	if until := p.env.now().Add(d); until.After(p.held) {
		p.held = until
	}
	p.tell()
	return true, true
}

// keep is the latest word of one limit.
func (p *pacer) keep(l api.RateLimit) {
	for i := range p.last {
		if p.last[i].Policy == l.Policy {
			p.last[i] = l
			return
		}
	}
	p.last = append(p.last, l)
}

// limits is the latest word of each limit.
func (p *pacer) limits() []api.RateLimit {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]api.RateLimit(nil), p.last...)
}

// documentsLeft is how many documents the limit that counts them leaves,
// which span it counts over, and how long until it starts again; false
// when no answer has named such a limit.
func (p *pacer) documentsLeft() (span string, left int, reset time.Duration, ok bool) {
	for _, l := range p.limits() {
		if counts(l.Policy) && (!ok || l.Left < left) {
			span, left, reset, ok = l.Policy, l.Left, l.Reset, true
		}
	}
	return span, left, reset, ok
}
