package cli

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestEnvClockIsTheOneGiven(t *testing.T) {
	at := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	var slept []time.Duration
	env := Env{
		Now: func() time.Time { return at },
		Sleep: func(_ context.Context, d time.Duration) error {
			slept = append(slept, d)
			return nil
		},
	}
	if got := env.now(); !got.Equal(at) {
		t.Errorf("now() = %s, want the clock given, %s", got, at)
	}
	// An hour, by a clock that does not wait.
	if err := env.sleep(context.Background(), time.Hour); err != nil {
		t.Errorf("sleep: %v", err)
	}
	if len(slept) != 1 || slept[0] != time.Hour {
		t.Errorf("slept %v, want one hour asked of the clock given", slept)
	}
}

func TestEnvRealClock(t *testing.T) {
	var env Env
	before := time.Now()
	if got := env.now(); got.Before(before) {
		t.Errorf("now() = %s, before the test began at %s", got, before)
	}
	if err := env.sleep(context.Background(), time.Millisecond); err != nil {
		t.Errorf("a sleep that ran out: %v", err)
	}
	// A context that has ended ends the wait, long before the hour.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := env.sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("a sleep whose context ended: %v, want context.Canceled", err)
	}
}

func TestEnvPathStartsAtDir(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "invoice.html")
	dir := filepath.Join("some", "where")
	cases := []struct {
		dir, name, want string
	}{
		{"", "invoice.html", "invoice.html"},
		{dir, "invoice.html", filepath.Join(dir, "invoice.html")},
		{dir, filepath.Join("a", "b.css"), filepath.Join(dir, "a", "b.css")},
		{dir, abs, abs},
		{"", abs, abs},
	}
	for _, c := range cases {
		if got := (Env{Dir: c.dir}).path(c.name); got != c.want {
			t.Errorf("Dir %q, path(%q) = %q, want %q", c.dir, c.name, got, c.want)
		}
	}
}
