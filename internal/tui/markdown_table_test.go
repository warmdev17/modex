package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestMarkdownTableBoxRenderingBrAndWidthBudget(t *testing.T) {
	md := strings.Join([]string{
		"Intro line",
		"",
		"| Máy | Điểm mạnh | Nên gánh gì? |",
		"| :--- | :---: | ---: |",
		"| **VPS VN** (`162.4.177.211`)<br>2 vCPU · 1.4G RAM | Rộng đĩa, rẻ | `modex-cloud` (**pop-vn-1**)<br>Vaultwarden |",
		"| GCP SG (`136.85.121.52`)<br>2 vCPU · 1.9G RAM | IP Singapore | `pop-sg-1`<br>Canh gác chéo |",
		"",
		"Outro line",
	}, "\n")

	width := 76
	rendered := renderMarkdownWithPalette(md, width, colorBlue, defaultTUIPalette())
	plain := ansi.Strip(rendered)

	for _, glyph := range []string{"╭", "┬", "╮", "│", "├", "┼", "┤", "╰", "┴", "╯"} {
		if !strings.Contains(plain, glyph) {
			t.Fatalf("expected box-drawing glyph %q in rendered table:\n%s", glyph, plain)
		}
	}
	if strings.Contains(strings.ToLower(plain), "<br") {
		t.Fatalf("expected HTML <br> tags to split lines instead of appearing literally:\n%s", plain)
	}
	if strings.Contains(plain, "| :--- |") || strings.Contains(plain, "| ---") {
		t.Fatalf("expected GFM delimiter row to be consumed:\n%s", plain)
	}
	if !strings.Contains(plain, "Intro line") || !strings.Contains(plain, "Outro line") {
		t.Fatalf("expected surrounding prose preserved:\n%s", plain)
	}
	for i, line := range strings.Split(rendered, "\n") {
		if w := ansi.StringWidth(line); w > width {
			t.Fatalf("line %d exceeded width %d (%d): %q", i, width, w, ansi.Strip(line))
		}
	}
}

func TestMarkdownTableEscapedAndCodePipes(t *testing.T) {
	row := `| col \| one | ` + "`a | b`" + ` | ` + "`<br>`" + ` |`
	cells := splitTableRow(row)
	if len(cells) != 3 {
		t.Fatalf("expected 3 cells, got %d: %#v", len(cells), cells)
	}
	if cells[0] != "col | one" {
		t.Fatalf("expected escaped pipe unescaped, got %q", cells[0])
	}
	if cells[1] != "`a | b`" {
		t.Fatalf("expected code-span pipe preserved, got %q", cells[1])
	}
	if got := splitCellBreaks(cells[2]); len(got) != 1 || got[0] != "`<br>`" {
		t.Fatalf("expected <br> inside code span preserved, got %#v", got)
	}
	if got := splitCellBreaks("line1<br/>line2<BR />line3"); len(got) != 3 || got[0] != "line1" || got[1] != "line2" || got[2] != "line3" {
		t.Fatalf("expected case-insensitive <br> variants split cleanly, got %#v", got)
	}
}

func TestMarkdownTableTransparentPaletteZeroBackgrounds(t *testing.T) {
	md := "| Key | Value |\n| --- | --- |\n| `mode` | **glass** |"
	pal := defaultTUIPalette()
	pal.Transparent = true

	rendered := renderMarkdownWithPalette(md, 48, colorBlue, pal)
	bgSeqRe := regexp.MustCompile(`\x1b\[(?:[0-9;]*;)?(?:48|4[0-7]|10[0-7])(?:;[0-9;]*)*m`)
	if match := bgSeqRe.FindString(rendered); match != "" {
		t.Fatalf("expected zero ANSI background codes on transparent table, found %q in %q", match, rendered)
	}
	for i, line := range strings.Split(rendered, "\n") {
		if w := ansi.StringWidth(line); w > 48 {
			t.Fatalf("transparent table line %d exceeded width 48 (%d): %q", i, w, ansi.Strip(line))
		}
	}
}

func TestMarkdownTableNarrowStackedFallback(t *testing.T) {
	md := "| Máy | RAM | Vai trò |\n| --- | --- | --- |\n| VPS VN | 1.4G | Relay + Vaultwarden |\n| GCP SG | 1.9G | Edge pop-sg-1 |"
	width := 20
	rendered := renderMarkdownWithPalette(md, width, colorBlue, defaultTUIPalette())
	plain := ansi.Strip(rendered)

	if strings.Contains(plain, "╭") || strings.Contains(plain, "┬") {
		t.Fatalf("expected narrow width %d to switch to stacked cards instead of crushed box:\n%s", width, plain)
	}
	for _, want := range []string{"Máy:", "VPS VN", "RAM:", "1.4G", "Vai trò:", "GCP SG"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in stacked narrow table:\n%s", want, plain)
		}
	}
	for i, line := range strings.Split(rendered, "\n") {
		if w := ansi.StringWidth(line); w > width {
			t.Fatalf("narrow stacked line %d exceeded width %d (%d): %q", i, width, w, ansi.Strip(line))
		}
	}
}

func TestMarkdownTableStreamingSplitAndCachedRender(t *testing.T) {
	md := "Header prose\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n| 3 | 4 |\n\nTrailing live text"
	sp, tail := splitTerminalMarkdown(md)
	if sp == "" || tail == "" {
		t.Fatalf("expected streaming markdown split into stable prefix + tail, got sp=%q tail=%q", sp, tail)
	}
	if strings.Contains(sp, "| A |") && !strings.Contains(sp, "| 3 | 4 |") {
		t.Fatalf("expected streaming split to keep GFM table intact, got sp=%q tail=%q", sp, tail)
	}
	cm := ChatMessage{Role: "assistant", Text: md, Streaming: true}
	lines, rendered, _, _ := renderAssistantMarkdownCachedWithPalette(cm, nil, true, 48, colorBlue, defaultTUIPalette())
	if !rendered || len(lines) == 0 {
		t.Fatalf("expected cached assistant markdown render to succeed")
	}
	joined := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(joined, "╭") || !strings.Contains(joined, "╰") {
		t.Fatalf("expected box table rendered during streaming:\n%s", joined)
	}
}
