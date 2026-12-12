package cli

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
)

// Requests held for one moment wait for it once: one waits on the clock
// and the rest for what it brings, so a run's waits add up to the time it
// took, whatever the number of jobs. The batch tests' clock moves by the
// waits, and with four jobs it once moved by two waits for one moment
// (t134). In the bubble the clock is synctest's, where waits overlap as
// they do on a real one.
func TestRequestsHeldForOneMomentWaitForItOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var slept time.Duration
		var waits int
		p := newPacer(Env{Sleep: func(ctx context.Context, d time.Duration) error {
			mu.Lock()
			slept, waits = slept+d, waits+1
			mu.Unlock()
			select {
			case <-time.After(d):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}})
		// One more request every six seconds, and none now.
		limit := []api.RateLimit{{Policy: "minute", Left: 0, Reset: 6 * time.Second}}
		p.heard(limit)
		start := time.Now()
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				if _, err := p.wait(t.Context()); err != nil {
					t.Error(err)
					return
				}
				p.heard(limit)
				p.done()
			})
		}
		wg.Wait()
		if took := time.Since(start); took != 24*time.Second || slept != took || waits != 4 {
			t.Errorf("four requests took %s, in %d waits of %s in all", took, waits, slept)
		}
	})
}

// A wait on the clock that ends with its context lets the others go on
// waiting: the next one waits on the clock in its place.
func TestARequestNoLongerWantedLeavesTheWaitToAnother(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(Env{})
		p.heard([]api.RateLimit{{Policy: "minute", Left: 0, Reset: 6 * time.Second}})
		ctx, cancel := context.WithCancel(t.Context())
		gone := make(chan error, 1)
		go func() {
			_, err := p.wait(ctx)
			gone <- err
		}()
		synctest.Wait()
		start := time.Now()
		let := make(chan struct{})
		go func() {
			if _, err := p.wait(t.Context()); err != nil {
				t.Error(err)
			}
			close(let)
		}()
		synctest.Wait()
		cancel()
		if err := <-gone; err != context.Canceled {
			t.Errorf("the request no longer wanted: %v", err)
		}
		<-let
		if took := time.Since(start); took != 6*time.Second {
			t.Errorf("the other went after %s, want 6s", took)
		}
		p.done()
	})
}
