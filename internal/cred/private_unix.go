//go:build !windows

package cred

import (
	"fmt"
	"io/fs"
	"os"
)

// checkPrivate refuses a credentials file anyone but its owner can open.
//
// Any bit for group or other, not only read: a file others can write is
// one they can fill with a key of their choosing.
func checkPrivate(path string, info fs.FileInfo) error {
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return &Error{
			Code:   CodeUnsafe,
			Title:  "The credentials file is open to other users",
			Detail: fmt.Sprintf("%s has mode %04o; it must be %04o, the user's alone", path, perm, filePerm),
			Hint:   "run: chmod 600 " + path,
		}
	}
	return nil
}

// restrictPrivate makes a file just created for the credentials the
// user's alone, before anything is written to it.
func restrictPrivate(f *os.File) error {
	return f.Chmod(filePerm)
}
