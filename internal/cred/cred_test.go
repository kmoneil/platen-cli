package cred

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const secret = "cs_live_9f8e7d6c5b4a3f2e1d0cZq7X"

func TestAKeyIsNeverPrinted(t *testing.T) {
	k := NewKey("  " + secret + "\n")
	c := Credential{Key: k, From: EnvKey}
	var shown []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%T %v", "%10.3s"} {
		shown = append(shown, fmt.Sprintf(verb, k), fmt.Sprintf(verb, c), fmt.Sprintf(verb, &c))
	}
	for _, v := range []any{k, c, &c, []Key{k}, map[string]Key{"k": k}} {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		shown = append(shown, string(data))
	}
	shown = append(shown, k.String(), fmt.Sprint(k), fmt.Sprintln(c))
	for _, s := range shown {
		// Nor any eight characters of it, hex or not.
		for i := 0; i+8 <= len(secret); i++ {
			if strings.Contains(s, secret[i:i+8]) || strings.Contains(s, fmt.Sprintf("%x", secret[i:i+8])) {
				t.Errorf("printed: %s", s)
				break
			}
		}
	}
	if got := k.String(); got != "platen_key_...Zq7X" {
		t.Errorf("String %q", got)
	}
	if got := NewKey("short").String(); got != "platen_key_..." {
		t.Errorf("a short key shows its end: %q", got)
	}
	if k.Header() != "Bearer "+secret || !NewKey(" ").IsZero() {
		t.Errorf("header %q", k.Header())
	}
}

func TestTheEnvironmentComesBeforeTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platen", "credentials.json")
	if err := (File{Path: path}).Save("https://pdf.littleguy.dev", NewKey("from-the-file-0000")); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	p := Chain{Env(func(k string) string { return env[k] }), File{Path: path}}

	got, err := p.For("https://pdf.littleguy.dev")
	if err != nil || got == nil || got.From != path || got.Key.Header() != "Bearer from-the-file-0000" {
		t.Fatalf("file: %+v, %v", got, err)
	}
	env[EnvKey] = " from-the-environment "
	got, err = p.For("https://pdf.littleguy.dev")
	if err != nil || got == nil || got.From != EnvKey || got.Key.Header() != "Bearer from-the-environment" {
		t.Fatalf("environment: %+v, %v", got, err)
	}
	// The file's key is for its server alone; the environment's is for
	// whichever is asked.
	env[EnvKey] = ""
	if got, err := p.For("http://127.0.0.1:4000"); got != nil || err != nil {
		t.Errorf("another server got the file's key: %+v, %v", got, err)
	}
	if got, err := (Chain{}).For("https://pdf.littleguy.dev"); got != nil || err != nil {
		t.Errorf("no providers: %+v, %v", got, err)
	}
}

func TestTheFileKeepsAKeyForEachServer(t *testing.T) {
	dir := t.TempDir()
	f := File{Path: filepath.Join(dir, "platen", "credentials.json")}
	if got, err := f.For("https://pdf.littleguy.dev"); got != nil || err != nil {
		t.Fatalf("no file: %+v, %v", got, err)
	}
	if err := f.Save("https://pdf.littleguy.dev", NewKey("public-key-1111")); err != nil {
		t.Fatal(err)
	}
	if err := f.Save("http://127.0.0.1:4000", NewKey("dev-key-2222")); err != nil {
		t.Fatal(err)
	}
	// Saving again replaces that server's alone.
	if err := f.Save("https://PDF.littleguy.dev:443/", NewKey("public-key-3333")); err != nil {
		t.Fatal(err)
	}
	for base, want := range map[string]string{
		"https://pdf.littleguy.dev":      "Bearer public-key-3333",
		"https://pdf.littleguy.dev:443":  "Bearer public-key-3333",
		"http://127.0.0.1:4000":          "Bearer dev-key-2222",
		"http://localhost:4000":          "",
		"https://pdf.littleguy.dev:8443": "",
	} {
		got, err := f.For(base)
		switch {
		case err != nil:
			t.Errorf("%s: %v", base, err)
		case want == "" && got != nil:
			t.Errorf("%s got a key from %s", base, got.From)
		case want != "" && (got == nil || got.Key.Header() != want):
			t.Errorf("%s: %+v", base, got)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(f.Path))
	if err != nil || len(entries) != 1 {
		t.Errorf("left behind: %v, %v", entries, err)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{f.Path: 0o600, filepath.Dir(f.Path): 0o700} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s: %v, %v; want %04o", path, info.Mode().Perm(), err, want)
			}
		}
	}
}

func TestAFileOthersCanOpenIsRefusedAndNotWrittenOver(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes; the ACL is private_windows_test.go's")
	}
	f := File{Path: filepath.Join(t.TempDir(), "credentials.json")}
	if err := f.Save("https://pdf.littleguy.dev", NewKey("public-key-1111")); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []os.FileMode{0o644, 0o640, 0o602, 0o620} {
		if err := os.Chmod(f.Path, mode); err != nil {
			t.Fatal(err)
		}
		got, err := f.For("https://pdf.littleguy.dev")
		var e *Error
		if got != nil || !errors.As(err, &e) || e.Code != CodeUnsafe || e.Hint != "run: chmod 600 "+f.Path {
			t.Errorf("%04o: %+v, %v", mode, got, err)
		}
		if err := f.Save("https://pdf.littleguy.dev", NewKey("new-key-4444")); !errors.As(err, &e) {
			t.Errorf("%04o: written over: %v", mode, err)
		}
	}
}

func TestAFileThatIsNotPlatensIsReported(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"empty":   "",
		"garbled": "{servers: [",
		"list":    `[{"key": "x"}]`,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := File{Path: path}.For("https://pdf.littleguy.dev")
		var e *Error
		if !errors.As(err, &e) || e.Code != CodeUnreadable || !strings.HasPrefix(e.Detail, path+": ") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A directory where the file should be.
	_, err := File{Path: dir}.For("https://pdf.littleguy.dev")
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeUnreadable {
		t.Errorf("a directory: %v", err)
	}
}

func TestAKeyGoesOverPlainHTTPToThisMachineOnly(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://pdf.littleguy.dev/v1/render":    true,
		"https://203.0.113.9/v1/render":          true,
		"http://127.0.0.1:4000/v1/render":        true,
		"http://127.8.9.10/v1/render":            true,
		"http://[::1]:4000/v1/render":            true,
		"http://localhost:4000/v1/render":        true,
		"http://LOCALHOST/v1/render":             true,
		"http://pdf.littleguy.dev/v1/render":     false,
		"http://192.168.1.20:4000/v1/render":     false,
		"http://localhost.example.com/v1/render": false,
		"ftp://127.0.0.1/v1/render":              false,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		err = CheckTransport(u, EnvKey)
		var e *Error
		switch {
		case ok && err != nil:
			t.Errorf("%s refused: %v", raw, err)
		case !ok && (!errors.As(err, &e) || e.Code != CodeInsecure || !strings.Contains(e.Detail, "the key from "+EnvKey)):
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestHostOf(t *testing.T) {
	for base, want := range map[string]string{
		"https://pdf.littleguy.dev":     "pdf.littleguy.dev",
		"https://PDF.LittleGuy.dev/":    "pdf.littleguy.dev",
		"https://pdf.littleguy.dev:443": "pdf.littleguy.dev",
		"http://pdf.littleguy.dev:80":   "pdf.littleguy.dev",
		"http://pdf.littleguy.dev:443":  "pdf.littleguy.dev:443",
		"http://127.0.0.1:4000":         "127.0.0.1:4000",
		"http://[::1]:4000":             "[::1]:4000",
		"https://[::1]":                 "[::1]",
	} {
		if got, err := HostOf(base); err != nil || got != want {
			t.Errorf("HostOf(%q) = %q, %v; want %q", base, got, err, want)
		}
	}
	if _, err := HostOf("/no/host"); err == nil {
		t.Error("a URL with no host has a name")
	}
}
