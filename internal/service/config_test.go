package service

import (
	"strings"
	"testing"
)

func TestRenderEscapesServiceArguments(t *testing.T) {
	c := Config{Binary: "/home/u/a %x/modex-host", Workspace: "/work/quote\" here", Codex: "/bin/codex", State: "/state", Path: "/bin:$HOME", CodexHome: "/home/u/.codex"}
	unit, err := Render("linux", c)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"%%x", `quote\" here`, `--supervise`, `Restart=on-failure`, `PATH=/bin:$HOME`} {
		if !strings.Contains(unit, want) {
			t.Fatalf("missing %q in %s", want, unit)
		}
	}
	plist, err := Render("darwin", c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plist, "<string>/work/quote&#34; here</string>") || strings.Contains(plist, "--background") {
		t.Fatal(plist)
	}
	c.Workspace = "/work\nExecStart=evil"
	if _, err := Render("linux", c); err == nil {
		t.Fatal("accepted newline injection")
	}
}

func TestUnsupportedPlatform(t *testing.T) {
	if _, err := Render("plan9", Config{}); err == nil {
		t.Fatal("unsupported platform service claimed")
	}
}

func TestWindowsTaskXMLRenderAndParseRoundTrip(t *testing.T) {
	c := Config{
		Binary:    `C:\Program Files\Modex\modex-host.exe`,
		Workspace: `D:\Work & Code\app dir\`,
		Codex:     `C:\Users\alice\AppData\Roaming\npm\codex.cmd`,
		State:     `C:\Users\alice\.local\state\modex phone`,
		CodexHome: `C:\Users\alice\.codex`,
	}
	rendered, err := Render("windows", c)
	if err != nil {
		t.Fatalf("render windows: %v", err)
	}
	for _, want := range []string{
		"--service-watch",
		"--workspace",
		"--codex-home",
		"<LogonType>InteractiveToken</LogonType>",
		"<RunLevel>LeastPrivilege</RunLevel>",
		"<RestartOnFailure>",
		"<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("missing %q in Windows task XML:\n%s", want, rendered)
		}
	}
	info, err := ParseRegistration("windows", rendered)
	if err != nil {
		t.Fatalf("parse windows: %v", err)
	}
	if info.Binary != c.Binary || info.State != c.State {
		t.Fatalf("windows round-trip mismatch: got %+v want binary=%q state=%q", info, c.Binary, c.State)
	}

	// Reject UNC paths and control characters.
	unc := c
	unc.State = `\\server\share\modex`
	if _, err := Render("windows", unc); err == nil {
		t.Fatal("accepted UNC path in Windows service Render")
	}
	uncCodex := c
	uncCodex.Codex = `\\server\share\codex.exe`
	if _, err := Render("windows", uncCodex); err == nil {
		t.Fatal("accepted UNC codex path in Windows service Render")
	}
	badXML := strings.ReplaceAll(rendered, c.State, `\\server\share\modex`)
	if _, err := ParseRegistration("windows", badXML); err == nil {
		t.Fatal("accepted UNC path in Windows ParseRegistration")
	}
	nl := c
	nl.Workspace = "C:\\work\n--evil"
	if _, err := Render("windows", nl); err == nil {
		t.Fatal("accepted newline in Windows service Render")
	}
}

func TestParseRegistrationRoundTrip(t *testing.T) {
	c := Config{
		Binary:    `/home/u/a %x/modex-host`,
		Workspace: `/work/quote" here`,
		Codex:     `/bin/codex`,
		State:     `/state/with $var%y"z/and space`,
		Path:      `/bin:$HOME`,
		CodexHome: `/home/u/.codex`,
	}
	for _, platform := range []string{"linux", "darwin"} {
		rendered, err := Render(platform, c)
		if err != nil {
			t.Fatalf("render %s: %v", platform, err)
		}
		info, err := ParseRegistration(platform, rendered)
		if err != nil {
			t.Fatalf("parse %s: %v", platform, err)
		}
		if info.Binary != c.Binary || info.State != c.State {
			t.Fatalf("%s round-trip mismatch: got %+v want binary=%q state=%q", platform, info, c.Binary, c.State)
		}
	}

	// Unquoted single-line systemd ExecStart should also parse cleanly.
	unquoted := "[Unit]\nDescription=Modex\n[Service]\nExecStart=/usr/local/bin/modex-host --supervise --workspace /work --state-dir /home/u/.state\n"
	info, err := ParseRegistration("linux", unquoted)
	if err != nil || info.Binary != "/usr/local/bin/modex-host" || info.State != "/home/u/.state" {
		t.Fatalf("unquoted systemd parse failed: info=%+v err=%v", info, err)
	}

	// Systemd empty ExecStart= reset lines clear earlier declarations and keep the final ExecStart=.
	resetUnit := "[Service]\nExecStart=/old/wrong-binary --state-dir /old\nExecStart=\nExecStart=\"/usr/local/bin/modex-host\" \"--supervise\" \"--state-dir\" \"/state/new\"\n"
	resetInfo, err := ParseRegistration("linux", resetUnit)
	if err != nil || resetInfo.Binary != "/usr/local/bin/modex-host" || resetInfo.State != "/state/new" {
		t.Fatalf("reset systemd parse failed: info=%+v err=%v", resetInfo, err)
	}

	invalidCases := []struct {
		platform string
		content  string
	}{
		{"linux", "[Service]\nType=simple\n"},
		{"linux", "[Service]\nExecStart=/old/bin --state-dir /old\nExecStart=\n"},
		{"linux", "[Service]\nExecStart=\"/usr/bin/modex-host\" \"--supervise\"\n"},
		{"linux", "[Service]\nExecStart=\"modex-host\" \"--state-dir\" \"relative\"\n"},
		{"linux", "[Service]\nExecStart=\"/usr/bin/modex-host\" \"--state-dir\" \"relative\"\n"},
		{"darwin", "<plist></plist>"},
		{"darwin", `<?xml version="1.0"?><plist version="1.0"><dict><key>ProgramArguments</key><array><string>/usr/bin/modex-host</string></array></dict></plist>`},
		{"windows", unquoted},
	}
	for _, tc := range invalidCases {
		if _, err := ParseRegistration(tc.platform, tc.content); err == nil {
			t.Fatalf("expected ParseRegistration(%s, %q) error", tc.platform, tc.content)
		}
	}
}

func TestRenderAgentNeutralWithoutCodex(t *testing.T) {
	c := Config{
		Binary:    "/usr/local/bin/modex-host",
		Workspace: "/work/app",
		State:     "/state/modex",
		Path:      "/usr/bin:/bin",
	}
	unit, err := Render("linux", c)
	if err != nil {
		t.Fatalf("render linux without codex: %v", err)
	}
	if !strings.Contains(unit, "Description=Modex host") {
		t.Fatalf("expected agent-neutral description in unit:\n%s", unit)
	}
	if strings.Contains(unit, "--codex") {
		t.Fatalf("did not expect --codex when empty:\n%s", unit)
	}
	info, err := ParseRegistration("linux", unit)
	if err != nil || info.Binary != c.Binary || info.State != c.State {
		t.Fatalf("linux round-trip without codex failed: info=%+v err=%v", info, err)
	}

	plist, err := Render("darwin", c)
	if err != nil {
		t.Fatalf("render darwin without codex: %v", err)
	}
	if strings.Contains(plist, "--codex") {
		t.Fatalf("did not expect --codex in darwin plist when empty:\n%s", plist)
	}
	dInfo, err := ParseRegistration("darwin", plist)
	if err != nil || dInfo.Binary != c.Binary || dInfo.State != c.State {
		t.Fatalf("darwin round-trip without codex failed: info=%+v err=%v", dInfo, err)
	}

	wc := Config{
		Binary:    `C:\Program Files\Modex\modex-host.exe`,
		Workspace: `D:\Work\app`,
		State:     `C:\Users\alice\.local\state\modex`,
	}
	xmlDoc, err := Render("windows", wc)
	if err != nil {
		t.Fatalf("render windows without codex: %v", err)
	}
	if strings.Contains(xmlDoc, "--codex") {
		t.Fatalf("did not expect --codex in windows XML when empty:\n%s", xmlDoc)
	}
	wInfo, err := ParseRegistration("windows", xmlDoc)
	if err != nil || wInfo.Binary != wc.Binary || wInfo.State != wc.State {
		t.Fatalf("windows round-trip without codex failed: info=%+v err=%v", wInfo, err)
	}
}
