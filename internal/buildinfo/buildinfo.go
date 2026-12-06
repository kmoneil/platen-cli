// Package buildinfo says which platen this is.
package buildinfo

import (
	"runtime/debug"
	"strings"
)

// Set at link time by the Makefile and the release build:
//
//	-X github.com/kmoneil/platen-cli/internal/buildinfo.version=0.1.0
//	-X github.com/kmoneil/platen-cli/internal/buildinfo.commit=abc1234
//
// A build made another way (go install, go build) leaves them empty, and
// Line reads what the Go toolchain recorded instead.
var (
	version string
	commit  string
)

// Line is what `platen version` prints: "platen 0.1.0 (abc1234)".
func Line() string {
	info, _ := debug.ReadBuildInfo()
	return line(version, commit, info)
}

// Info is the same in parts: the version ("0.1.0", or "dev" for a build that
// has none), the commit ("" when the build does not know it), and whether
// the tree it was built from had changes not yet committed.
func Info() (v, c string, modified bool) {
	info, _ := debug.ReadBuildInfo()
	return resolve(version, commit, info)
}

// Version is the version alone.
func Version() string {
	v, _, _ := Info()
	return v
}

func line(version, commit string, info *debug.BuildInfo) string {
	v, c, modified := resolve(version, commit, info)
	switch {
	case c == "":
		return "platen " + v
	// A version that says dirty has said it; the line does not say it twice.
	case modified && !strings.Contains(v, "dirty"):
		return "platen " + v + " (" + c + ", modified)"
	default:
		return "platen " + v + " (" + c + ")"
	}
}

// resolve fills what the linker did not set from the toolchain's record.
// modified is whether the tree had changes not yet committed, by that
// record or by the version saying so itself.
func resolve(version, commit string, info *debug.BuildInfo) (v, c string, modified bool) {
	v, c = strings.TrimPrefix(version, "v"), commit
	if info != nil {
		if v == "" && tagged(info.Main.Version) {
			v = strings.TrimPrefix(info.Main.Version, "v")
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				if c == "" {
					c = s.Value
				}
			case "vcs.modified":
				modified = s.Value == "true"
			}
		}
	}
	if len(c) > 7 {
		c = c[:7]
	}
	if strings.Contains(v, "dirty") {
		modified = true
	}
	if v == "" {
		v = "dev"
	}
	return v, c, modified
}

// tagged reports whether the toolchain's version for the main module names
// a release. With no tag to go by it writes "(devel)", or v0.0.0 and a
// date and commit, and neither is a version of platen.
func tagged(v string) bool {
	return v != "" && v != "(devel)" && !strings.HasPrefix(v, "v0.0.0-")
}
