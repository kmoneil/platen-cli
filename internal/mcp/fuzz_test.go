package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Whatever a client sends, the server answers each line with one JSON-RPC
// message, a list of them (a batch's, in a 2025-03-26 session) or none,
// never more replies than lines, and nothing it does panics. The tool here only echoes, so a panic logged is the server's.
func FuzzServe(f *testing.F) {
	for _, s := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}` + "\n" +
			`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n" +
			`{"jsonrpc":"2.0","id":"x","method":"tools/call","params":{"name":"say","arguments":{"a":1}}}` + "\n",
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"say","arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-06-18"}}}`,
		`{"jsonrpc":"2.0","id":null,"method":"server/discover"}`,
		"not json\n{}\n[]\n{\"jsonrpc\":\"1.0\",\"id\":1,\"method\":\"x\"}\n",
		`{"jsonrpc":"2.0","id":{"a":[1]},"method":"tools/call","params":"nope"}`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}` + "\n" +
			`[{"jsonrpc":"2.0","id":2,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"},5,{"jsonrpc":"2.0","id":3,"method":"initialize"}]` + "\n[]\n" +
			`[{"jsonrpc":"2.0","method":"x"}]` + "\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		var log bytes.Buffer
		s := echo(&log)
		s.Tools = s.Tools[:1] // say; not boom, which panics on purpose
		var out bytes.Buffer
		if err := s.Serve(context.Background(), bytes.NewReader(in), &out); err != nil {
			t.Fatalf("Serve: %v", err)
		}
		if log.Len() > 0 {
			t.Fatalf("the server logged a fault:\n%s", log.String())
		}
		replies := 0
		for line := range strings.Lines(out.String()) {
			replies++
			var list []map[string]any
			if strings.HasPrefix(line, "[") {
				if err := json.Unmarshal([]byte(line), &list); err != nil || len(list) == 0 {
					t.Fatalf("not a list of replies: %q", line)
				}
			} else {
				var m map[string]any
				if err := json.Unmarshal([]byte(line), &m); err != nil {
					t.Fatalf("not a JSON-RPC message: %q", line)
				}
				list = append(list, m)
			}
			for _, m := range list {
				_, hasResult := m["result"]
				_, hasError := m["error"]
				if m["jsonrpc"] != "2.0" || hasResult == hasError {
					t.Errorf("a reply is not 2.0, or has a result and an error, or neither: %q", line)
				}
			}
		}
		if lines := bytes.Count(in, []byte("\n")) + 1; replies > lines {
			t.Errorf("%d replies to %d lines", replies, lines)
		}
	})
}
