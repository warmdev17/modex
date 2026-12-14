package hoststate

import "testing"

func TestIsSafeWindowsAbs(t *testing.T) {
	valid := []string{
		`C:\`,
		`C:/`,
		`C:\Users\alice\.local\state\modex-phone`,
		`d:/work/project`,
	}
	for _, p := range valid {
		if !IsSafeWindowsAbs(p) {
			t.Fatalf("expected %q to be valid local Windows path", p)
		}
	}

	invalid := []string{
		"",
		"C:",
		"C:relative",
		`\relative\from\root`,
		`/home/alice`,
		`1:\bad-drive`,
		`\\server\share\modex`,
		`\\?\C:\Users\alice`,
		"//server/share",
		"C:\\bad\nnewline",
		"C:\\bad\x00nul",
	}
	for _, p := range invalid {
		if IsSafeWindowsAbs(p) {
			t.Fatalf("expected %q to be rejected as unsafe/non-local Windows path", p)
		}
	}
}
