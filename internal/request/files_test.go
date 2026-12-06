package request

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// The three failures a path meets most are worded the same on every
// system. The first two are made here by the system the tests run on, so
// on Windows this reads what Windows says.
func TestPathReasonIsOneTextOnEverySystem(t *testing.T) {
	dir := t.TempDir()
	_, missing := readFile(filepath.Join(dir, "nothing.html"), 10)
	_, isDir := readFile(dir, 10)
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"a missing file, from this system", missing, "no such file or directory"},
		{"a directory, from this system", isDir, "is a directory"},
		{"a missing file, wrapped", fmt.Errorf("reading: %w", missing), "no such file or directory"},
		{"ErrNotExist in a PathError", &os.PathError{Op: "open", Path: "a", Err: fs.ErrNotExist}, "no such file or directory"},
		{"ErrPermission in a PathError", &os.PathError{Op: "open", Path: "a", Err: fs.ErrPermission}, "permission denied"},
		{"ErrPermission in a LinkError", &os.LinkError{Op: "rename", Old: "a", New: "b", Err: fs.ErrPermission}, "permission denied"},
		{"another PathError loses its path", &os.PathError{Op: "write", Path: "/secret/place", Err: errors.New("disk full")}, "disk full"},
		{"another LinkError loses its paths", &os.LinkError{Op: "rename", Old: "/a", New: "/b", Err: errors.New("cross-device link")}, "cross-device link"},
		{"anything else is itself", errors.New("odd"), "odd"},
	}
	for _, c := range cases {
		if got := PathReason(c.err); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestReadFileStopsOneByteOverTheLimit(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a.html")
	if err := os.WriteFile(name, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		limit int64
		want  int
	}{{4, 5}, {10, 10}, {99, 10}} {
		got, err := readFile(name, c.limit)
		if err != nil || len(got) != c.want {
			t.Errorf("limit %d: read %d bytes, %v; want %d", c.limit, len(got), err, c.want)
		}
	}
}
