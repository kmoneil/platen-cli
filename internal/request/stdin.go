package request

import (
	"bytes"
	"io"
	"sync"
)

// KeptStdin is stdin for a call that builds a request more than once
// from the same options: a run of several builds each document's request
// to plan it and again to ask for it, and stdin can be read once, so the
// second build found it spent and sent the part empty (t140). It is read
// the first time a build asks for it, as read reads it (no more than
// maxFile and one byte, so that tooLarge still says so), and each Reader
// gives those bytes from the start. Nothing is read when no part of the
// request names -.
type KeptStdin struct {
	from io.Reader
	once sync.Once
	data []byte
	err  error
}

// KeepStdin keeps from, which is not nil.
func KeepStdin(from io.Reader) *KeptStdin {
	return &KeptStdin{from: from}
}

// Reader is stdin from its first byte, for one build.
func (k *KeptStdin) Reader() io.Reader {
	return &keptReader{k: k}
}

// keptReader reads its KeptStdin's bytes, reading stdin itself on the
// first Read of any of them.
type keptReader struct {
	k *KeptStdin
	r *bytes.Reader
}

func (kr *keptReader) Read(p []byte) (int, error) {
	if kr.r == nil {
		k := kr.k
		k.once.Do(func() { k.data, k.err = io.ReadAll(io.LimitReader(k.from, maxFile+1)) })
		if k.err != nil {
			return 0, k.err
		}
		kr.r = bytes.NewReader(k.data)
	}
	return kr.r.Read(p)
}
