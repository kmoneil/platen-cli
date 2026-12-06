package request

import (
	"errors"
	"io"
	"io/fs"
	"os"
)

// errIsDirectory is reading a directory, said as Unix says it: Windows
// opens one and then calls the read an "Incorrect function".
var errIsDirectory = errors.New("is a directory")

// readFile reads a file whole, or its first limit+1 bytes when it is
// longer, which is how a caller knows it was.
func readFile(name string, limit int64) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.IsDir() {
		return nil, errIsDirectory
	}
	return io.ReadAll(io.LimitReader(f, limit+1))
}

// PathReason is why a file could not be opened, read or written, without
// the path and the operation the error repeats. A missing file, a refusal
// and a directory where a file was wanted are said in Unix's words on
// every system ("no such file or directory", "permission denied", "is a
// directory"), so a script or an agent that reads them reads one text;
// the rest are the system's own.
func PathReason(err error) string {
	switch {
	case errors.Is(err, errIsDirectory):
		return errIsDirectory.Error()
	case errors.Is(err, fs.ErrNotExist):
		return "no such file or directory"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	}
	var pe *os.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		return pe.Err.Error()
	case errors.As(err, &le):
		return le.Err.Error()
	}
	return err.Error()
}
