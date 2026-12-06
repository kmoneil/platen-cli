package request

import (
	"strings"
	"testing"
)

// platen.json's `test` is read for `platen test`, and is never part of
// the request.
func TestTheTestKeyIsReadAndNeverSent(t *testing.T) {
	held := `{"sha256": "abc", "pages": 2, "renderer": "r1"}`
	root := tree(t, map[string]string{
		"t/template.html": "<p>",
		"t/platen.json":   `{"locale": "en-GB", "test": ` + held + `}`,
	})
	body, e := build(t, root, "", "t", Options{})
	if e != nil {
		t.Fatal(e)
	}
	if string(body.Test) != held {
		t.Errorf("Test is %s", body.Test)
	}
	if got := string(body.JSON()); got != `{"html":"<p>","locale":"en-GB"}` {
		t.Errorf("sent %s", got)
	}
	body, _ = build(t, tree(t, map[string]string{"t/template.html": "<p>"}), "", "t", Options{})
	if body.Test != nil {
		t.Errorf("with no platen.json, Test is %s", body.Test)
	}
}

func TestWithTestSetsTheTestAndLeavesTheRest(t *testing.T) {
	held := []byte(`{"sha256":"abc","pages":1,"renderer":"r1"}`)
	laidOut := "{\n    \"sha256\": \"abc\",\n    \"pages\": 1,\n    \"renderer\": \"r1\"\n  }"
	for _, c := range []struct{ name, config, want string }{
		{"none", "", "{\n  \"test\": " + laidOut + "\n}\n"},
		{"added last", `{"locale":"de-CH","document":{"created_at":"2026-12-03T09:00:00Z"}}`,
			"{\n  \"locale\": \"de-CH\",\n  \"document\": {\n    \"created_at\": \"2026-12-03T09:00:00Z\"\n  },\n  \"test\": " + laidOut + "\n}\n"},
		{"in its place", `{"locale":"de-CH","test":{"sha256":"old"},"strict":true}`,
			"{\n  \"locale\": \"de-CH\",\n  \"test\": " + laidOut + ",\n  \"strict\": true\n}\n"},
		{"a BOM and odd spacing", "\xef\xbb\xbf{ \"strict\" :false ,\"files\":[ \"a.png\" ] }",
			"{\n  \"strict\": false,\n  \"files\": [\n    \"a.png\"\n  ],\n  \"test\": " + laidOut + "\n}\n"},
		{"numbers and escapes as they were", "{\"document\":{\"title\":\"Caf\\u00e9 \\\"A\\\"\"},\"scale\":1.50}",
			"{\n  \"document\": {\n    \"title\": \"Caf\\u00e9 \\\"A\\\"\"\n  },\n  \"scale\": 1.50,\n  \"test\": " + laidOut + "\n}\n"},
	} {
		got, err := WithTest([]byte(c.config), held)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%s\nwant:\n%s", c.name, err, got, c.want)
		}
	}
	for _, bad := range []string{"[]", `"x"`, "{", `{"a":1`, `{"a":1}x`, "not json"} {
		if got, err := WithTest([]byte(bad), held); err == nil {
			t.Errorf("%s: no error, and %s", bad, got)
		} else if !strings.Contains(err.Error(), "platen.json") && !strings.Contains(err.Error(), "invalid") && !strings.Contains(err.Error(), "EOF") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
