package pair

import (
	"strings"
	"testing"
)

func TestRenderTerminalHalfBlockAndASCII(t *testing.T) {
	uri := "modex://pair/v1?h=100.80.1.2&u=warmdev&k=" + strings.Repeat("A", 43)

	colored, err := RenderTerminal(uri, RenderOptions{})
	if err != nil {
		t.Fatalf("RenderTerminal colored: %v", err)
	}
	if !strings.Contains(colored, "\x1b[30;47m") || !strings.Contains(colored, "\x1b[0m") {
		t.Fatalf("expected ANSI black-on-white framing in default mode")
	}
	if !strings.ContainsAny(colored, "█▀▄") {
		t.Fatalf("expected UTF-8 half-block runes in QR output")
	}

	plain, err := RenderTerminal(uri, RenderOptions{NoColor: true})
	if err != nil {
		t.Fatalf("RenderTerminal no-color: %v", err)
	}
	if strings.Contains(plain, "\x1b[") {
		t.Fatalf("expected zero ANSI escapes in NoColor mode")
	}

	ascii, err := RenderTerminal(uri, RenderOptions{ASCII: true, QuietZone: 1})
	if err != nil {
		t.Fatalf("RenderTerminal ASCII: %v", err)
	}
	if strings.Contains(ascii, "\x1b[") || !strings.Contains(ascii, "##") {
		t.Fatalf("expected plain ## blocks in ASCII mode")
	}

	if _, err := RenderTerminal("   ", RenderOptions{}); err == nil {
		t.Fatal("expected error for empty QR input")
	}
}
