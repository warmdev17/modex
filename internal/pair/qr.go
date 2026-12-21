package pair

import (
	"fmt"
	"strconv"
	"strings"

	"rsc.io/qr"
)

// RenderOptions configures terminal QR rendering.
type RenderOptions struct {
	ASCII     bool
	NoColor   bool
	QuietZone int
}

// RenderTerminal encodes text into a scannable QR code using UTF-8 half-block
// characters (default, optional ANSI black-on-white framing) or ASCII "##" blocks.
func RenderTerminal(text string, opts RenderOptions) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("QR payload cannot be empty")
	}
	code, err := qr.Encode(text, qr.L)
	if err != nil {
		return "", fmt.Errorf("encode QR code: %w", err)
	}
	qz := opts.QuietZone
	if qz <= 0 {
		qz = 2
	}
	if qz > 8 {
		qz = 8
	}

	if opts.ASCII {
		return renderASCII(code, qz), nil
	}
	return renderHalfBlock(code, qz, !opts.NoColor), nil
}

// RenderSVG encodes text into a crisp, self-contained SVG QR code with a white
// quiet zone and a single dark path. No user text is interpolated into markup.
func RenderSVG(text string, quietZone int) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("QR payload cannot be empty")
	}
	code, err := qr.Encode(text, qr.L)
	if err != nil {
		return "", fmt.Errorf("encode QR code: %w", err)
	}
	qz := quietZone
	if qz <= 0 {
		qz = 2
	}
	if qz > 8 {
		qz = 8
	}
	total := code.Size + qz*2
	var path strings.Builder
	for y := 0; y < code.Size; y++ {
		for x := 0; x < code.Size; x++ {
			if code.Black(x, y) {
				path.WriteByte('M')
				path.WriteString(strconv.Itoa(x + qz))
				path.WriteByte(' ')
				path.WriteString(strconv.Itoa(y + qz))
				path.WriteString("h1v1h-1z")
			}
		}
	}
	totalStr := strconv.Itoa(total)
	var svg strings.Builder
	svg.Grow(path.Len() + 180)
	svg.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 `)
	svg.WriteString(totalStr)
	svg.WriteByte(' ')
	svg.WriteString(totalStr)
	svg.WriteString(`" shape-rendering="crispEdges"><rect width="100%" height="100%" fill="#ffffff"/><path fill="#000000" d="`)
	svg.WriteString(path.String())
	svg.WriteString(`"/></svg>`)
	return svg.String(), nil
}

func renderASCII(code *qr.Code, qz int) string {
	var b strings.Builder
	total := code.Size + qz*2
	for y := -qz; y < code.Size+qz; y++ {
		for x := -qz; x < code.Size+qz; x++ {
			if code.Black(x, y) {
				b.WriteString("##")
			} else {
				b.WriteString("  ")
			}
		}
		if y < total-qz-1 {
			b.WriteByte('\n')
		}
	}
	b.WriteByte('\n')
	return b.String()
}

func renderHalfBlock(code *qr.Code, qz int, ansiColor bool) string {
	const (
		fullBlock  = '█'
		upperBlock = '▀'
		lowerBlock = '▄'
		emptyBlock = ' '
	)
	var b strings.Builder
	maxCoord := code.Size + qz
	for y := -qz; y < maxCoord; y += 2 {
		if ansiColor {
			// Force black foreground on white background so dark and light terminals scan reliably.
			b.WriteString("\x1b[30;47m")
		}
		for x := -qz; x < maxCoord; x++ {
			topDark := code.Black(x, y)
			botDark := y+1 < maxCoord && code.Black(x, y+1)
			if !ansiColor {
				// Without background color, most terminals are dark: draw light quiet zones around dark modules.
				topDark = !topDark
				botDark = !botDark
			}
			switch {
			case topDark && botDark:
				b.WriteRune(fullBlock)
			case topDark && !botDark:
				b.WriteRune(upperBlock)
			case !topDark && botDark:
				b.WriteRune(lowerBlock)
			default:
				b.WriteRune(emptyBlock)
			}
		}
		if ansiColor {
			b.WriteString("\x1b[0m")
		}
		b.WriteByte('\n')
	}
	return b.String()
}
