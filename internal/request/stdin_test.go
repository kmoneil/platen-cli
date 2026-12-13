package request

import (
	"errors"
	"io"
	"strings"
	"testing"
)

// countingReader counts the reads made of it.
type countingReader struct {
	r     io.Reader
	reads int
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.reads++
	return c.r.Read(p)
}

// Stdin kept for a run is read once, when a build first asks for it, and
// every build after it gets the same bytes from the start (t140): a run of
// several builds each request twice.
func TestKeptStdinGivesEachBuildTheSameBytes(t *testing.T) {
	from := &countingReader{r: strings.NewReader("p { color: red }")}
	kept := KeepStdin(from)
	if from.reads != 0 {
		t.Fatalf("read %d times before a build asked", from.reads)
	}
	for i := range 3 {
		body, err := Build(Source{Dir: t.TempDir(), Stdin: kept.Reader()}, "-", Options{As: "html"})
		if err != nil {
			t.Fatalf("build %d: %v", i+1, err)
		}
		if html, _ := body.Field("html"); string(html) != `"p { color: red }"` {
			t.Errorf("build %d sent html %s", i+1, html)
		}
	}
	reads := from.reads
	if _, err := io.ReadAll(kept.Reader()); err != nil || from.reads != reads {
		t.Errorf("stdin was read again: %d reads, then %d, %v", reads, from.reads, err)
	}
}

// What is too large for read is too large kept, and a read that fails
// fails each build.
func TestKeptStdinIsHeldAsReadHoldsIt(t *testing.T) {
	big := KeepStdin(strings.NewReader(strings.Repeat("a", maxFile+10)))
	_, err := Build(Source{Dir: t.TempDir(), Stdin: big.Reader()}, "-", Options{As: "html"})
	var e *Error
	if !errors.As(err, &e) || !strings.Contains(e.Detail, "larger than 64 MB") {
		t.Errorf("too large: %v", err)
	}
	if got, _ := io.ReadAll(big.Reader()); len(got) != maxFile+1 {
		t.Errorf("kept %d bytes, want maxFile and one", len(got))
	}

	broken := KeepStdin(io.MultiReader(strings.NewReader("p"), iotestErr{}))
	for i := range 2 {
		if _, err := Build(Source{Dir: t.TempDir(), Stdin: broken.Reader()}, "-", Options{As: "html"}); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Errorf("build %d of a stdin that fails: %v", i+1, err)
		}
	}
}

// iotestErr is a reader that fails.
type iotestErr struct{}

func (iotestErr) Read([]byte) (int, error) { return 0, errors.New("boom") }
