package cred

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// filePerm and dirPerm are the file's mode and its directory's: the
	// user's alone. On Windows the file is given an ACL to the same end.
	filePerm = 0o600
	dirPerm  = 0o700
	// maxFile is the most of a credentials file that is read: a few keys
	// are a few hundred bytes.
	maxFile = 1 << 20
)

// DefaultPath is platen/credentials.json in the user's config
// directory, or "" when there is none.
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "platen", "credentials.json")
}

// File is the credentials file: a key for each server, by HostOf.
//
//	{"servers": {"pdf.littleguy.dev": {"key": "..."}}}
type File struct {
	// Path is the file's. "" is no file.
	Path string
}

// stored is the file's JSON.
type stored struct {
	Servers map[string]storedServer `json:"servers"`
}

type storedServer struct {
	Key string `json:"key"`
}

// For is the file's key for the server at base, or nil when there is no
// file or no key in it for that server.
func (f File) For(base string) (*Credential, error) {
	if f.Path == "" {
		return nil, nil
	}
	s, err := f.load()
	if err != nil || s == nil {
		return nil, err
	}
	host, err := HostOf(base)
	if err != nil {
		// A base with no host has no key in the file, which is keyed by
		// host: there is no key to find, and that is not a failure.
		return nil, nil
	}
	key := NewKey(s.Servers[host].Key)
	if key.IsZero() {
		return nil, nil
	}
	return &Credential{Key: key, From: f.Path}, nil
}

// load reads the file: nil when there is none, and an error when it is
// one that must not be used, or cannot be.
func (f File) load() (*stored, error) {
	// Seen before it is opened: opening a FIFO waits for something to
	// write to it, which would hold up every request (t98).
	info, err := os.Stat(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err := f.regular(info, err); err != nil {
		return nil, err
	}
	file, err := os.Open(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, f.unreadable(err.Error())
	}
	defer file.Close()
	// And seen again as opened, should the path have changed in between.
	info, err = file.Stat()
	if err := f.regular(info, err); err != nil {
		return nil, err
	}
	// Refused before it is read: a key others can read is no longer the
	// user's alone, and one others can write may be theirs.
	if err := checkPrivate(f.Path, info); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxFile+1))
	if err != nil {
		return nil, f.unreadable(err.Error())
	}
	if len(data) > maxFile {
		return nil, f.unreadable(fmt.Sprintf("it is larger than %d KB", maxFile>>10))
	}
	var s stored
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, f.unreadable("it is not the JSON platen writes: " + err.Error())
	}
	return &s, nil
}

// regular refuses what a stat found, or could not find out, when it is
// not a regular file.
func (f File) regular(info fs.FileInfo, err error) error {
	if err != nil {
		return f.unreadable(err.Error())
	}
	if !info.Mode().IsRegular() {
		return f.unreadable("it is not a regular file")
	}
	return nil
}

func (f File) unreadable(why string) error {
	return &Error{
		Code:   CodeUnreadable,
		Title:  "The credentials file cannot be used",
		Detail: f.Path + ": " + why,
		Hint:   "fix it, or remove it to go on without a key",
	}
}

// Save files key for the server at base, keeping every other server's,
// and writes the file whole or not at all: to a file beside it, made the
// user's alone before a byte is written, then renamed over it. A file
// that is there and must not be used is not written over, so a file
// someone else could read is never filled with a new key.
func (f File) Save(base string, key Key) error {
	host, err := HostOf(base)
	if err != nil {
		return err
	}
	s, err := f.load()
	if err != nil {
		return err
	}
	if s == nil {
		s = &stored{}
	}
	if s.Servers == nil {
		s.Servers = map[string]storedServer{}
	}
	s.Servers[host] = storedServer{Key: key.secret}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	var suffix [6]byte
	_, _ = rand.Read(suffix[:])
	tmp := filepath.Join(dir, "."+filepath.Base(f.Path)+"."+hex.EncodeToString(suffix[:])+".tmp")
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, filePerm)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = file.Close()
			_ = os.Remove(tmp)
		}
	}()
	if err := restrictPrivate(file); err != nil {
		return err
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, f.Path); err != nil {
		return err
	}
	done = true
	return nil
}
