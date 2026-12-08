//go:build windows

package cred

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// These are jr's (internal/auth/store_windows_test.go), for the same
// code. They run only on Windows.

const server = "https://pdf.littleguy.dev"

func currentUserSID(t *testing.T) *windows.SID {
	t.Helper()
	token, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("reading this process's user: %v", err)
	}
	return token.User.Sid
}

// saved writes a key through File and returns the file.
func saved(t *testing.T) File {
	t.Helper()
	f := File{Path: filepath.Join(t.TempDir(), "credentials.json")}
	if err := f.Save(server, NewKey(secret)); err != nil {
		t.Fatalf("save: %v", err)
	}
	return f
}

// setDACL replaces a file's DACL with the one an SDDL string describes.
func setDACL(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatalf("parsing %q: %v", sddl, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("the DACL of %q: %v", sddl, err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil); err != nil {
		t.Fatalf("setting %q on %s: %v", sddl, path, err)
	}
}

// The DACL written is read back, rather than asking checkPrivate whether
// it approves: the write and the check arrived together, and a test that
// used one to judge the other would pass with both wrong.
func TestTheFileIsPrivateToItsUserOnWindows(t *testing.T) {
	f := saved(t)
	sd, err := windows.GetNamedSecurityInfo(f.Path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("reading the ACL of %s: %v", f.Path, err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatalf("reading the descriptor's flags: %v", err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Errorf("the DACL inherits from the directory; it should be protected: %s", sd)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("reading the DACL: %v", err)
	}
	if dacl.AceCount != 1 {
		t.Fatalf("the DACL has %d entries, want the user's alone: %s", dacl.AceCount, sd)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		t.Fatalf("reading the entry: %v", err)
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !sid.Equals(currentUserSID(t)) {
		t.Errorf("the one entry is not a grant to this user: %s", sd)
	}
	if got, err := f.For(server); err != nil || got == nil {
		t.Errorf("the file it wrote is refused: %+v, %v", got, err)
	}
}

func TestAFileOthersCanOpenIsRefusedOnWindows(t *testing.T) {
	user := currentUserSID(t).String()
	for _, c := range []struct{ name, sddl, names string }{
		{"everyone may read", "D:P(A;;FA;;;" + user + ")(A;;FR;;;WD)", "S-1-1-0"},
		{"every user may read", "D:P(A;;FA;;;" + user + ")(A;;FR;;;BU)", "S-1-5-32-545"},
		{"a write is a grant too", "D:P(A;;FA;;;" + user + ")(A;;FW;;;AU)", "S-1-5-11"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := saved(t)
			setDACL(t, f.Path, c.sddl)
			_, err := f.For(server)
			var e *Error
			if !errors.As(err, &e) || e.Code != CodeUnsafe {
				t.Fatalf("under %s: %v, want %s", c.sddl, err, CodeUnsafe)
			}
			if !strings.Contains(e.Detail, c.names) || !strings.Contains(e.Hint, "icacls") {
				t.Errorf("detail %q, hint %q", e.Detail, e.Hint)
			}
		})
	}
}

func TestAFileWithANullDACLIsRefusedOnWindows(t *testing.T) {
	f := saved(t)
	if err := windows.SetNamedSecurityInfo(f.Path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, nil, nil); err != nil {
		t.Fatalf("setting a null DACL: %v", err)
	}
	var e *Error
	if _, err := f.For(server); !errors.As(err, &e) || e.Code != CodeUnsafe {
		t.Fatalf("under a null DACL: %v, want %s", err, CodeUnsafe)
	}
}

// What a profile directory gives every file in it, SYSTEM and
// Administrators beside the user, and a denial, which only takes access
// away, leave the file the user's. The denial is to Anonymous Logon, a
// group the user is not in: one to Everyone would deny the user as well,
// and the file could not be read at all.
func TestWhatWindowsHandsDownDoesNotMakeTheFilePublic(t *testing.T) {
	user := currentUserSID(t).String()
	for _, sddl := range []string{
		"D:P(A;;FA;;;" + user + ")(A;;FA;;;SY)(A;;FA;;;BA)",
		"D:P(D;;FA;;;AN)(A;;FA;;;" + user + ")",
	} {
		f := saved(t)
		setDACL(t, f.Path, sddl)
		if got, err := f.For(server); err != nil || got == nil {
			t.Errorf("under %s: %+v, %v", sddl, got, err)
		}
	}
}
