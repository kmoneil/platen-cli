// Command genexamples writes internal/examples/data: the server's starter
// templates and print-CSS examples, each the request as the server serves
// it, and an index of them. Run by `make examples`, by hand, never in CI:
// it asks the live server, or PLATEN_URL's.
//
// Each request is validated on the way, which spends the minute's rate
// and none of the day, and one that is not valid, or has a warning, stops
// the run: an example that warns is no example.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
)

// The server has no list of these as JSON yet, so the names are here.
var (
	starters = []string{"invoice", "receipt", "statement", "certificate", "ticket", "label", "contract", "report"}
	docs     = []string{"invoice", "codes", "page-numbers", "running-header", "first-page", "page-breaks", "table-header", "footnotes", "named-page"}
)

// entry is one line of the index. The fields are examples.Example's.
type entry struct {
	Slug  string `json:"slug"`
	Group string `json:"group"`
	About string `json:"about"`
	Pages int    `json:"pages"`
}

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
	about, err := abouts(ctx, base)
	if err != nil {
		return err
	}
	var index []entry
	for _, set := range []struct {
		group, path string
		names       []string
	}{
		{"starter", "/templates/", starters},
		{"docs", "/docs/examples/", docs},
	} {
		if err := os.MkdirAll(filepath.Join(dir, set.group), 0o755); err != nil {
			return err
		}
		for _, name := range set.names {
			raw, _, err := c.Get(ctx, set.path+name+".json")
			if err != nil {
				return fmt.Errorf("%s%s.json: %w", set.path, name, err)
			}
			pages, err := pagesOf(ctx, c, raw)
			if err != nil {
				return fmt.Errorf("%s%s.json: %w", set.path, name, err)
			}
			slug := name
			if set.group == "docs" {
				slug = "docs/" + name
			}
			index = append(index, entry{Slug: slug, Group: set.group, About: about[slug], Pages: pages})
			body := append(bytes.TrimSpace(raw), '\n')
			if err := os.WriteFile(filepath.Join(dir, set.group, name+".json"), body, 0o644); err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "%s: %d bytes, %d pages\n", slug, len(body), pages)
		}
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(index); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "index.json"), out.Bytes(), 0o644)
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

// aboutLine is a line of /llms.txt about a print-CSS example:
// "- Page numbers: `https://.../docs/examples/page-numbers.json`. A margin box ...".
var aboutLine = regexp.MustCompile("(?m)^- [^`\n]+: `[^`\n]*/docs/examples/([a-z0-9-]+)\\.json`\\. (.+)$")

// abouts is what /llms.txt says each example is, by slug, for those it
// has a line about.
func abouts(ctx context.Context, base string) (map[string]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/llms.txt", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "platen-cli/genexamples")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	text, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("/llms.txt: %s", res.Status)
	}
	out := map[string]string{}
	for _, m := range aboutLine.FindAllSubmatch(text, -1) {
		out["docs/"+string(m[1])] = string(m[2])
	}
	return out, nil
}
