//go:build !windows

package cred

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A FIFO where the credentials file should be is refused at once, and
// does not hold the request up waiting for something to write to it (t98).
func TestAFIFOAtThePathIsRefusedWithoutWaiting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.json")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("no FIFO here: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := File{Path: path}.For("https://pdf.littleguy.dev")
		done <- err
	}()
	select {
	case err := <-done:
		var e *Error
		if !errors.As(err, &e) || e.Code != CodeUnreadable || e.Detail != path+": it is not a regular file" {
			t.Errorf("%v", err)
		}
	case <-time.After(5 * time.Second):
		// The goroutine is left blocked in open; the test binary ends.
		t.Fatal("still opening the FIFO after 5 s")
	}
}
