// Package mcp is a Model Context Protocol server on stdio: JSON-RPC 2.0,
// one message a line, for a client that starts platen as a process.
//
// It speaks two eras of the protocol, chosen per request as the
// specification's dual-era servers do:
//
//   - 2026-07-28: no handshake and no session. Each request carries its
//     version and the client's capabilities in params._meta;
//     server/discover describes the server; every result says
//     resultType.
//   - 2025-11-25 and before: initialize settles the version, then
//     notifications/initialized, ping, tools/list and tools/call.
//
// A tool's refusal is a tool result with isError, which an agent reads;
// a JSON-RPC error is for a message that is malformed or asks for what
// is not here.
//
// The package is chartshot-cli's (its internal/mcp), whose framing and
// recovery from a panicking tool are jr's, where each was learnt.
//
// The protocol is written here rather than taken from an SDK: three
// methods and two eras, small and exactly specified, and the wire is
// held to by tests.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
)

// Modern is the revision with no handshake. Legacy is what initialize may
// settle on, newest first.
const Modern = "2026-07-28"

// Legacy is the revisions with initialize this server speaks, newest
// first.
var Legacy = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

// The keys of params._meta in a 2026-07-28 request.
const (
	metaVersion = "io.modelcontextprotocol/protocolVersion"
	metaCaps    = "io.modelcontextprotocol/clientCapabilities"
	metaServer  = "io.modelcontextprotocol/serverInfo"
)

// ttlMs is how long a client may keep tools/list and server/discover: the
// tools are this build's, and change only with it.
const ttlMs = 3_600_000

// MaxFrameBytes is the largest message read, not counting the line end
// after it (\n, or \r\n). A tool call carries a document and the files it
// loads, in base64, a body no plan takes past 8 MB: twice that, since a
// client may write the same text with more escapes. Past this the message
// is refused, with this number, and the session goes on.
const MaxFrameBytes = 16 << 20

// JSON-RPC and MCP error codes.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternal       = -32603
	codeUnsupported    = -32022
)

// Tool is one tool the server offers.
type Tool struct {
	Name        string
	Title       string
	Description string
	// InputSchema is the JSON Schema of its arguments.
	InputSchema json.RawMessage
	// Annotations are its hints to the client: readOnlyHint and the rest.
	Annotations map[string]bool
	// Call runs it with the arguments as they came ({} when none came).
	Call func(ctx context.Context, args json.RawMessage) Result
}

// Result is what a tool call returns.
type Result struct {
	Content []Content
	// IsError is whether the tool refused or failed: the content says why.
	IsError bool
}

// Content is one block of a result.
type Content struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	// Data is an image's bytes, in base64, and MimeType its type.
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

// Text is a block of text.
func Text(s string) Content { return Content{Type: "text", Text: s} }

// Image is an image block.
func Image(data []byte, mimeType string) Content {
	return Content{Type: "image", Data: base64.StdEncoding.EncodeToString(data), MimeType: mimeType}
}

// Failed is a result that refuses, saying why.
func Failed(text string) Result { return Result{Content: []Content{Text(text)}, IsError: true} }

// Server answers MCP requests on a stream.
type Server struct {
	Name, Version string
	// Instructions is what the client is told the server is for, and how
	// to start.
	Instructions string
	Tools        []Tool
	// Log takes what goes wrong in the server itself. It is never the
	// stream's output: a stray byte there is a broken message.
	Log io.Writer

	// enc writes every reply, each on Serve's goroutine: a tool call is
	// answered before the next message is read.
	enc *json.Encoder
	// version is the revision initialize settled on, "" before it.
	version string
}

// request is a message in. ID is absent for a notification, which is why
// it is raw: no id and an id of 0 differ in whether a reply is owed.
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// errFrameTooLong is a message past MaxFrameBytes.
var errFrameTooLong = errors.New("frame exceeds the size limit")

// frame is one message read, or why reading stopped.
type frame struct {
	line []byte
	err  error
}

// Serve answers each message on in, a line each, on out, until in ends
// or ctx does. It returns an error only when in cannot be read.
//
// The messages are read on a goroutine of their own, so that a cancel
// ends the session while it waits for the next one: a read does not end
// on a cancel, and the signals that cancel ctx (SIGINT, SIGTERM) no
// longer stop the process themselves. A client that signals before it
// closes stdin would otherwise have to kill it. When ctx ends first, that
// reader is left in its read and goes when in ends, or with the process;
// it reads no more than the one message it is in.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	s.enc = json.NewEncoder(out)
	s.enc.SetEscapeHTML(false)
	frames := make(chan frame)
	stop := make(chan struct{})
	defer close(stop)
	go readFrames(bufio.NewReaderSize(in, 64<<10), frames, stop)
	for {
		// Checked first, so a cancel during a call ends the session
		// before the next message, whichever is ready.
		if ctx.Err() != nil {
			return nil
		}
		var f frame
		select {
		case <-ctx.Done():
			return nil
		case f = <-frames:
		}
		line, err := f.line, f.err
		switch {
		case errors.Is(err, errFrameTooLong):
			// Never parsed, so there is no id to answer with; the client
			// still learns it was refused, and the session goes on.
			s.fail(nil, codeInvalidRequest, fmt.Sprintf("a message may not exceed %d bytes", MaxFrameBytes), nil)
			continue
		case errors.Is(err, io.EOF):
			// A last message with no newline was still asked.
			if line = bytes.TrimSpace(line); len(line) > 0 {
				s.handle(ctx, line)
			}
			return nil
		case err != nil:
			return err
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			s.handle(ctx, line)
		}
	}
}

// readFrames sends each line of r on frames, until a read fails or ends,
// or stop is closed: Serve has returned and takes no more.
func readFrames(r *bufio.Reader, frames chan<- frame, stop <-chan struct{}) {
	for {
		line, err := readFrame(r)
		select {
		case frames <- frame{line, err}:
		case <-stop:
			return
		}
		if err != nil && !errors.Is(err, errFrameTooLong) {
			return
		}
	}
}

// readFrame reads one line, at most MaxFrameBytes and its line end held
// at once: ReadSlice returns a buffer's worth at a time, so a line past
// the limit is refused before it is held, and drained to its end so the
// next line is read whole. One past it at the end of the stream, with no
// newline, is refused as well: drained into io.EOF, it was taken for a
// clean end, and the client waiting on it heard nothing (t97).
func readFrame(r *bufio.Reader) ([]byte, error) {
	var b []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(b)+len(chunk) > MaxFrameBytes+len("\r\n") {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = r.ReadSlice('\n')
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			return nil, errFrameTooLong
		}
		b = append(b, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if len(withoutLineEnd(b)) > MaxFrameBytes {
			return nil, errFrameTooLong
		}
		return b, err
	}
}

// withoutLineEnd is a line without the \n, or \r\n, that ends it: the
// limit is the message's, as at the end of the stream, where it has none.
func withoutLineEnd(line []byte) []byte {
	line, _ = bytes.CutSuffix(line, []byte("\n"))
	line, _ = bytes.CutSuffix(line, []byte("\r"))
	return line
}

func (s *Server) handle(ctx context.Context, line []byte) {
	if bytes.HasPrefix(line, []byte("[")) && json.Valid(line) {
		s.batch(ctx, line)
		return
	}
	if r := s.answer(ctx, line); r != nil {
		s.send(*r)
	}
}

// answer is the reply one message is owed, or nil for a notification.
func (s *Server) answer(ctx context.Context, line []byte) *response {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return notARequest(line)
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return failed(req.ID, codeInvalidRequest, notRequest, nil)
	}
	if len(req.ID) == 0 {
		// A notification (notifications/initialized, notifications/cancelled
		// and the rest) is owed no reply, and some clients take one as a
		// fault in the stream. Nor is it run: a tools/call sent without an
		// id would make a document, one of the day's, for no one to read.
		return nil
	}
	result, rpcErr := s.dispatch(ctx, req)
	if rpcErr != nil {
		return failed(req.ID, rpcErr.Code, rpcErr.Message, rpcErr.Data)
	}
	return &response{JSONRPC: "2.0", ID: req.ID, Result: result}
}

// batchVersion is the one revision with batches: a JSON array of
// messages, answered with an array of their replies. The revisions
// after it took them out.
const batchVersion = "2025-03-26"

// batch answers a list of messages, as a session that settled on
// batchVersion may send: each in turn, their replies in one list, and
// nothing when none is owed one (all notifications). In any other
// session a list is refused, and so is an empty one, and an initialize
// in one, which that revision forbids.
func (s *Server) batch(ctx context.Context, line []byte) {
	var messages []json.RawMessage
	_ = json.Unmarshal(line, &messages)
	switch {
	case s.version != batchVersion:
		s.fail(nil, codeInvalidRequest, "a batch (a list of requests) is taken only in a session of "+batchVersion+": send each on a line of its own", nil)
		return
	case len(messages) == 0:
		s.fail(nil, codeInvalidRequest, "a batch with nothing in it", nil)
		return
	}
	var replies []response
	for _, m := range messages {
		var req request
		if json.Unmarshal(m, &req) == nil && req.Method == "initialize" {
			replies = append(replies, *failed(req.ID, codeInvalidRequest, "initialize is not sent in a batch", nil))
			continue
		}
		if r := s.answer(ctx, m); r != nil {
			replies = append(replies, *r)
		}
		if ctx.Err() != nil {
			break
		}
	}
	if len(replies) == 0 {
		return
	}
	if err := s.enc.Encode(replies); err != nil && s.Log != nil {
		fmt.Fprintf(s.Log, "platen mcp: a reply could not be written: %v\n", err)
	}
}

// dispatch answers one request, and survives a tool that panics: the
// session outlives one failed call, and the client is told it failed,
// not what was in scope when it did; that goes to the log.
func (s *Server) dispatch(ctx context.Context, req request) (result any, rpcErr *rpcError) {
	defer func() {
		if p := recover(); p != nil {
			if s.Log != nil {
				fmt.Fprintf(s.Log, "platen mcp: %s panicked: %v\n%s\n", req.Method, p, debug.Stack())
			}
			result, rpcErr = nil, &rpcError{Code: codeInternal, Message: req.Method + " failed inside the server"}
		}
	}()
	modern, fault := s.era(req)
	if fault != nil {
		return nil, fault
	}
	switch {
	case req.Method == "tools/call":
		return s.call(ctx, req.Params, modern)
	case req.Method == "tools/list":
		tools := s.toolList()
		if modern {
			return map[string]any{"resultType": "complete", "tools": tools, "ttlMs": ttlMs, "cacheScope": "public"}, nil
		}
		return map[string]any{"tools": tools}, nil
	case req.Method == "server/discover" && modern:
		return map[string]any{
			"resultType":        "complete",
			"supportedVersions": []string{Modern, Legacy[0]},
			"capabilities":      map[string]any{"tools": map[string]any{}},
			"_meta":             map[string]any{metaServer: s.info()},
			"instructions":      s.Instructions,
			"ttlMs":             ttlMs,
			"cacheScope":        "public",
		}, nil
	case req.Method == "initialize" && !modern:
		return s.initialize(req.Params), nil
	case req.Method == "ping" && !modern:
		return map[string]any{}, nil
	}
	return nil, &rpcError{Code: codeMethodNotFound, Message: fmt.Sprintf("no method %q here", req.Method)}
}

// era is whether a request is of the 2026-07-28 revision, and the error
// for one that names a version or lacks what that revision asks for.
// initialize, and a request with no _meta version, are of the 2025 ones.
func (s *Server) era(req request) (modern bool, fault *rpcError) {
	if req.Method == "initialize" {
		return false, nil
	}
	var p struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if json.Unmarshal(req.Params, &p) != nil || p.Meta[metaVersion] == nil {
		return false, nil
	}
	var version string
	_ = json.Unmarshal(p.Meta[metaVersion], &version)
	if version != Modern {
		return false, &rpcError{Code: codeUnsupported, Message: "Unsupported protocol version", Data: map[string]any{
			"supported": []string{Modern, Legacy[0]}, "requested": version,
		}}
	}
	if p.Meta[metaCaps] == nil {
		return false, &rpcError{Code: codeInvalidParams, Message: "_meta needs " + metaCaps}
	}
	return true, nil
}

func (s *Server) initialize(params json.RawMessage) any {
	// The client's revision when it is one spoken here, else the newest;
	// agreeing to one not spoken is how a session half works.
	var asked struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &asked)
	version := Legacy[0]
	for _, v := range Legacy {
		if asked.ProtocolVersion == v {
			version = v
		}
	}
	s.version = version
	return map[string]any{
		"protocolVersion": version,
		// The tools are this build's, so their list never changes.
		"capabilities": map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":   s.info(),
		"instructions": s.Instructions,
	}
}

func (s *Server) info() map[string]string {
	return map[string]string{"name": s.Name, "version": s.Version}
}

// toolList is each tool as tools/list gives it.
func (s *Server) toolList() []map[string]any {
	list := make([]map[string]any, len(s.Tools))
	for i, t := range s.Tools {
		d := map[string]any{"name": t.Name, "description": t.Description, "inputSchema": t.InputSchema}
		if t.Title != "" {
			d["title"] = t.Title
		}
		if len(t.Annotations) > 0 {
			d["annotations"] = t.Annotations
		}
		list[i] = d
	}
	return list
}

func (s *Server) call(ctx context.Context, params json.RawMessage, modern bool) (any, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "tools/call's params are not {name, arguments}"}
	}
	for _, t := range s.Tools {
		if t.Name != p.Name {
			continue
		}
		args := p.Arguments
		if len(bytes.TrimSpace(args)) == 0 || string(bytes.TrimSpace(args)) == "null" {
			args = json.RawMessage("{}")
		}
		r := t.Call(ctx, args)
		content := r.Content
		if content == nil {
			content = []Content{}
		}
		out := map[string]any{"content": content, "isError": r.IsError}
		if modern {
			out["resultType"] = "complete"
		}
		return out, nil
	}
	return nil, &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf("no tool %q: tools/list has them", p.Name)}
}

// notRequest is what a message that is not a request is told.
const notRequest = `a request has "jsonrpc": "2.0" and a method`

// notARequest is the reply to a message that is not a request's shape.
// JSON-RPC keeps -32700 for one that is not JSON; one that is JSON and
// not a request ("method": 5) is -32600, with its id where one can be
// read, so that the client waiting on it is answered: with id null, it
// was not (t97).
func notARequest(line []byte) *response {
	if !json.Valid(line) {
		return failed(nil, codeParse, "the message is not JSON", nil)
	}
	var withID struct {
		ID json.RawMessage `json:"id"`
	}
	_ = json.Unmarshal(line, &withID)
	return failed(withID.ID, codeInvalidRequest, notRequest, nil)
}

// failed is the reply that refuses the request id, or one with no id
// that could be read.
func failed(id json.RawMessage, code int, message string, data any) *response {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message, Data: data}}
}

func (s *Server) send(r response) {
	if err := s.enc.Encode(r); err != nil && s.Log != nil {
		fmt.Fprintf(s.Log, "platen mcp: a reply could not be written: %v\n", err)
	}
}

func (s *Server) fail(id json.RawMessage, code int, message string, data any) {
	s.send(*failed(id, code, message, data))
}
