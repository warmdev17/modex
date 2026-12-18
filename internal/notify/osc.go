package notify

import "strings"

// FormatOSC formats an SSH-compatible terminal notification escape sequence
// (OSC 9 for iTerm2 / Windows Terminal, OSC 777 elsewhere), wrapped in tmux DCS
// passthrough when running inside tmux.
func FormatOSC(termEnv, termProgram, wtSession string, inTmux bool, title, body string) string {
	safeTitle := SanitizeText(title, 80, false)
	safeBody := SanitizeText(body, 160, false)
	if safeTitle == "" && safeBody == "" {
		return ""
	}
	if safeTitle == "" {
		safeTitle = "Modex"
	}

	var seq string
	if strings.EqualFold(strings.TrimSpace(termProgram), "iTerm.app") || strings.TrimSpace(wtSession) != "" {
		msg := safeTitle
		if safeBody != "" {
			msg += " - " + safeBody
		}
		seq = "\x1b]9;" + msg + "\x07"
	} else {
		oscTitle := strings.ReplaceAll(safeTitle, ";", ":")
		oscBody := strings.ReplaceAll(safeBody, ";", ":")
		seq = "\x1b]777;notify;" + oscTitle + ";" + oscBody + "\x07"
	}
	if !inTmux {
		return seq
	}
	return "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
}
