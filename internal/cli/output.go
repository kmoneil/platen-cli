package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

// unwritable is the report of an output that could not be written, in
// the same words on every system.
func unwritable(path string, err error) report.Report {
	return report.Report{Exit: exitcode.File, Error: &report.Error{
		Code:   report.CodeUnwritableOutput,
		Title:  "The output could not be written",
		Detail: fmt.Sprintf("%s: %s", path, request.PathReason(err)),
	}}
}

// pending is a file being written: a temporary file beside its target,
// renamed onto the target once it is whole. A failure part way, an
// interrupt or a refusal leaves the target as it was.
type pending struct {
	f      *os.File
	target string
	done   bool
}

// create opens the temporary file for target, in its directory, so the
// rename at the end never crosses a file system. It is made as any new
// file is, so the document ends with the permissions the umask gives.
// Its name is short and plain, whatever the target's: one built on the
// target's was past 255 bytes for a 250-byte name, which the disk takes
// (t41).
func create(target string) (*pending, error) {
	dir := filepath.Dir(target)
	for range 10 {
		name := filepath.Join(dir, ".platen-"+strconv.FormatUint(rand.Uint64(), 36)+".tmp")
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return &pending{f: f, target: target}, nil
	}
	return nil, errors.New("no free name for a temporary file beside it")
}

// commit writes the bytes and puts them in place of the target.
func (p *pending) commit(data []byte) error {
	_, err := p.f.Write(data)
	if err == nil {
		// On disk before the rename, so a crash after it cannot leave an
		// empty file where the old document was.
		err = p.f.Sync()
	}
	if cerr := p.f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(p.f.Name(), p.target)
	}
	if err != nil {
		_ = os.Remove(p.f.Name())
		return err
	}
	p.done = true
	return nil
}

// discard removes the temporary file, unless it was put in place.
func (p *pending) discard() {
	if p.done {
		return
	}
	_ = p.f.Close()
	_ = os.Remove(p.f.Name())
}
