// Command genexamples writes internal/examples/data from the server: its
// list of examples as GET /v1/examples answers it (data/index.json), and
// each example's request as the server serves it
// (data/requests/SLUG.json). Run by `make examples`, by hand, never in
// CI: it asks the live server, or PLATEN_URL's. Run twice, it writes the
// same bytes.
//
// Each request is validated on the way, which spends the minute's rate
// and none of the day. One that is not valid, has a warning, or draws a
// number of pages other than the list says stops the run: an example
// that warns is no example.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/examples"
)

func main() {
	if err := run(context.Background(), "internal/examples/data"); err != nil {
		fmt.Fprintln(os.Stderr, "genexamples:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dir string) error {
	base, err := api.ResolveBaseURL(os.Getenv(api.EnvBaseURL))
	if err != nil {
		return err
	}
	c := api.New(base, "platen-cli/genexamples")
	list, _, err := c.Get(ctx, "/v1/examples")
	if err != nil {
		return fmt.Errorf("/v1/examples: %w", err)
	}
	index, err := examples.Parse(list)
	if err != nil {
		return fmt.Errorf("/v1/examples: %w", err)
	}
	requests := filepath.Join(dir, "requests")
	if err := os.MkdirAll(requests, 0o755); err != nil {
		return err
	}
	wrote := map[string]bool{}
	for _, e := range index {
		raw, _, err := c.Get(ctx, e.Request)
		if err != nil {
			return fmt.Errorf("%s: %w", e.Request, err)
		}
		pages, err := pagesOf(ctx, c, raw)
		if err != nil {
			return fmt.Errorf("%s: %w", e.Request, err)
		}
		if pages != e.Pages {
			return fmt.Errorf("%s: draws %d pages, and the list says %d", e.Request, pages, e.Pages)
		}
		name := e.Slug + ".json"
		if err := os.WriteFile(filepath.Join(requests, name), append(bytes.TrimSpace(raw), '\n'), 0o644); err != nil {
			return err
		}
		wrote[name] = true
		fmt.Fprintf(os.Stderr, "%s (%s): %d bytes, %d pages\n", e.Slug, e.Group, len(raw), pages)
	}
	// An example the server no longer lists goes from the binary too.
	old, err := os.ReadDir(requests)
	if err != nil {
		return err
	}
	for _, f := range old {
		if !wrote[f.Name()] && strings.HasSuffix(f.Name(), ".json") {
			fmt.Fprintf(os.Stderr, "%s: no longer listed, removed\n", f.Name())
			if err := os.Remove(filepath.Join(requests, f.Name())); err != nil {
				return err
			}
		}
	}
	return os.WriteFile(filepath.Join(dir, "index.json"), append(bytes.TrimSpace(list), '\n'), 0o644)
}

// pagesOf is how many pages a request draws, from the server's verdict.
// A verdict that is not clean is an error. The minute's rate is waited
// for when it is spent.
func pagesOf(ctx context.Context, c *api.Client, body []byte) (int, error) {
	for {
		v, err := c.Validate(ctx, body)
		var p *api.Problem
		if errors.As(err, &p) && p.Code == "rate_limited" && p.RetryAfter > 0 && p.RetryAfter <= 120 {
			fmt.Fprintf(os.Stderr, "the minute is spent: waiting %d s\n", p.RetryAfter)
			time.Sleep(time.Duration(p.RetryAfter+1) * time.Second)
			continue
		}
		switch {
		case err != nil:
			return 0, err
		case !v.Valid:
			return 0, fmt.Errorf("not valid: %s", v.Refused.Detail)
		case len(v.Warnings) > 0 || v.WarningsDropped > 0:
			return 0, fmt.Errorf("it has warnings, the first: %s", v.Warnings[0].Message)
		}
		return v.Pages, nil
	}
}
