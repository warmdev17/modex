package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func TestHighlightBashCommandAndTokens(t *testing.T) {
	lines := highlightCodeLines([]string{
		`nmcli con up "SAIGON HOUSE" --wait 10 | grep $IFACE # reconnect`,
	}, "bash")
	if len(lines) != 1 {
		t.Fatalf("expected 1 line, got %d", len(lines))
	}
	find := func(text string) (syntaxTokenKind, bool) {
		for _, sp := range lines[0] {
			if sp.Text == text {
				return sp.Kind, true
			}
		}
		return tokPlain, false
	}
	checks := []struct {
		text string
		want syntaxTokenKind
	}{
		{"nmcli", tokFunc},
		{`"SAIGON HOUSE"`, tokString},
		{"--wait", tokAttr},
		{"10", tokNumber},
		{"|", tokOp},
		{"grep", tokFunc},
		{"$IFACE", tokType},
		{"# reconnect", tokComment},
	}
	for _, tc := range checks {
		got, ok := find(tc.text)
		if !ok || got != tc.want {
			t.Errorf("token %q: got=(%v,%v), want=(%v,true); all=%+v", tc.text, got, ok, tc.want, lines[0])
		}
	}
}

func TestHighlightMultiLineStates(t *testing.T) {
	goLines := highlightCodeLines([]string{
		"/* start",
		"still comment */ func main() {",
		"raw := `line1",
		"line2`",
		"}",
	}, "go")
	if goLines[1][0].Kind != tokComment {
		t.Fatalf("expected block comment continuation on line 1, got %+v", goLines[1])
	}
	if goLines[3][0].Kind != tokString {
		t.Fatalf("expected Go raw string continuation on line 3, got %+v", goLines[3])
	}

	pyLines := highlightCodeLines([]string{
		`doc = """hello`,
		`world"""`,
		`@decorator`,
	}, "python")
	if pyLines[1][0].Kind != tokString {
		t.Fatalf("expected Python triple-quote continuation, got %+v", pyLines[1])
	}
	if pyLines[2][0].Kind != tokAttr {
		t.Fatalf("expected Python decorator as tokAttr, got %+v", pyLines[2])
	}

	jsonLines := highlightCodeLines([]string{`{"name": "modex", "ok": true, "n": 42}`}, "json")
	hasKind := func(spans []syntaxSpan, want syntaxTokenKind, sub string) bool {
		for _, s := range spans {
			if s.Kind == want && strings.Contains(s.Text, sub) {
				return true
			}
		}
		return false
	}
	if !hasKind(jsonLines[0], tokFunc, `"name"`) || !hasKind(jsonLines[0], tokString, `"modex"`) ||
		!hasKind(jsonLines[0], tokKeyword, "true") || !hasKind(jsonLines[0], tokNumber, "42") {
		t.Fatalf("unexpected JSON tokens: %+v", jsonLines[0])
	}

	diffLines := highlightCodeLines([]string{"diff --git a/x b/x", "@@ -1,2 +1,2 @@", "-old", "+new"}, "diff")
	if diffLines[0][0].Kind != tokComment || diffLines[1][0].Kind != tokDiffHunk ||
		diffLines[2][0].Kind != tokDiffDel || diffLines[3][0].Kind != tokDiffAdd {
		t.Fatalf("unexpected diff tokens: %+v", diffLines)
	}
}

func TestRenderMarkdownCodeBlockColorAndWidth(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prev)

	md := "```bash\nnmcli con up \"SAIGON HOUSE\" --wait 10\n```"
	for _, transparent := range []bool{false, true} {
		pal := defaultTUIPalette()
		pal.Transparent = transparent
		width := 28
		out := renderMarkdownWithPalette(md, width, pal.Accent, pal)
		if !strings.Contains(out, "\x1b[") {
			t.Fatalf("transparent=%v: expected ANSI syntax color escapes in output: %q", transparent, out)
		}
		lines := strings.Split(out, "\n")
		for idx, line := range lines {
			if w := ansi.StringWidth(line); w > width {
				t.Errorf("transparent=%v line %d width %d > %d: %q", transparent, idx, w, width, ansi.Strip(line))
			}
			if transparent && (strings.Contains(line, "\x1b[48;") || strings.Contains(line, "\x1b[40m")) {
				t.Errorf("transparent=%v line %d unexpectedly contains background escape: %q", transparent, idx, line)
			}
		}
	}
}

func TestPlainFenceAndTabWidth(t *testing.T) {
	for _, lang := range []string{"", "text", "txt", "plain", "plaintext"} {
		spans := highlightCodeLines([]string{"don't treat if true as JS"}, lang)
		if len(spans) != 1 || len(spans[0]) != 1 || spans[0][0].Kind != tokPlain {
			t.Fatalf("lang=%q: expected single tokPlain span, got %+v", lang, spans)
		}
	}
	yamlSpans := highlightCodeLines([]string{"url: https://example.com/#anchor # real comment"}, "yaml")
	foundAnchor := false
	foundComment := false
	for _, s := range yamlSpans[0] {
		if strings.Contains(s.Text, "anchor") && s.Kind != tokComment {
			foundAnchor = true
		}
		if s.Kind == tokComment && strings.Contains(s.Text, "# real comment") {
			foundComment = true
		}
		if s.Kind == tokComment && strings.Contains(s.Text, "anchor") {
			t.Fatalf("#anchor was misclassified as comment: %+v", yamlSpans[0])
		}
	}
	if !foundAnchor || !foundComment {
		t.Fatalf("expected #anchor preserved and trailing comment colored, got %+v", yamlSpans[0])
	}
	pal := defaultTUIPalette()
	rendered := renderHighlightedCodeLine([]syntaxSpan{{Text: "\thello", Kind: tokPlain}}, pal, 16, 18, lipgloss.NewStyle())
	if !strings.Contains(ansi.Strip(rendered[0]), "    hello") || ansi.StringWidth(rendered[0]) != 18 {
		t.Fatalf("expected tab expanded to 4 spaces with width 18, got w=%d %q", ansi.StringWidth(rendered[0]), ansi.Strip(rendered[0]))
	}
}
