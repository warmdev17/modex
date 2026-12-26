// Package notify implements cross-client notification routing, terminal OSC
// escapes (OSC 777 / OSC 9), and OS-native desktop notification dispatchers.
package notify

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	KindTurnCompleted    = "turn_completed"
	KindTurnFailed       = "turn_failed"
	KindDecisionRequired = "decision_required"

	UrgencyNormal   = "normal"
	UrgencyCritical = "critical"

	defaultWaiterLimit = 8
)

// ErrUnsupported indicates no native desktop notification backend is available.
var ErrUnsupported = errors.New("native OS notifications unavailable in this environment")

// Request describes one normalized OS notification dispatch request.
type Request struct {
	Title         string
	Body          string
	Tag           string
	Urgency       string
	Sound         bool
	SoundPath     string
	ActivationURI string
	OnClick       func()
}

// Capabilities reports notification transport support in the current environment.
type Capabilities struct {
	NativeOS bool   `json:"native_os"`
	Backend  string `json:"backend,omitempty"`
	InSSH    bool   `json:"in_ssh"`
}

// Dispatcher sends OS-native notifications with bounded background click-waiter concurrency.
type Dispatcher struct {
	sendOS   func(ctx context.Context, req Request) error
	detectFn func() Capabilities
	sem      chan struct{}
	mu       sync.Mutex
	closed   bool
}

// NewDispatcher returns a production OS notification dispatcher.
func NewDispatcher() *Dispatcher {
	return &Dispatcher{
		sendOS:   sendOSNotification,
		detectFn: DetectCapabilities,
		sem:      make(chan struct{}, defaultWaiterLimit),
	}
}

// NewCustomDispatcher builds a Dispatcher with injected platform hooks for testing.
func NewCustomDispatcher(detectFn func() Capabilities, sendFn func(ctx context.Context, req Request) error) *Dispatcher {
	if detectFn == nil {
		detectFn = DetectCapabilities
	}
	if sendFn == nil {
		sendFn = sendOSNotification
	}
	return &Dispatcher{
		sendOS:   sendFn,
		detectFn: detectFn,
		sem:      make(chan struct{}, defaultWaiterLimit),
	}
}

// Capabilities returns detected native notification and SSH environment flags.
func (d *Dispatcher) Capabilities() Capabilities {
	if d == nil || d.detectFn == nil {
		return DetectCapabilities()
	}
	return d.detectFn()
}

// Send sanitizes req and dispatches it synchronously via the OS backend.
func (d *Dispatcher) Send(ctx context.Context, req Request) error {
	if d == nil {
		return ErrUnsupported
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	clean := normalizeRequest(req)
	if clean.Title == "" && clean.Body == "" {
		return errors.New("notification title and body are empty")
	}
	if d.sendOS == nil {
		return ErrUnsupported
	}
	return d.sendOS(ctx, clean)
}

// SendAsync dispatches req on a bounded worker goroutine so OS `--wait` actions
// never block UI loops or exhaust goroutines under burst traffic.
// Returns false synchronously without blocking if the queue is saturated or closed.
func (d *Dispatcher) SendAsync(ctx context.Context, req Request, onError ...func(error)) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	closed := d.closed
	d.mu.Unlock()
	if closed {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return false
	}
	select {
	case d.sem <- struct{}{}:
	default:
		return false
	}
	go func() {
		defer func() { <-d.sem }()
		err := d.Send(ctx, req)
		if err != nil {
			for _, fn := range onError {
				if fn != nil {
					fn(err)
				}
			}
		}
	}()
	return true
}

// Close stops future async notification dispatches cleanly.
func (d *Dispatcher) Close() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
}

// DetectCapabilities inspects SSH env vars and OS notification tool availability.
func DetectCapabilities() Capabilities {
	inSSH := strings.TrimSpace(os.Getenv("SSH_CONNECTION")) != "" ||
		strings.TrimSpace(os.Getenv("SSH_TTY")) != "" ||
		strings.TrimSpace(os.Getenv("SSH_CLIENT")) != ""
	caps := detectOSBackend()
	caps.InSSH = inSSH
	return caps
}

func normalizeRequest(req Request) Request {
	title := SanitizeText(req.Title, 100, false)
	if title == "" {
		title = "Modex"
	}
	body := SanitizeText(req.Body, 240, true)
	urgency := strings.ToLower(strings.TrimSpace(req.Urgency))
	if urgency != UrgencyCritical {
		urgency = UrgencyNormal
	}
	tag := SanitizeTag(req.Tag)
	if tag == "" {
		tag = "modex"
	}
	return Request{
		Title:         title,
		Body:          body,
		Tag:           tag,
		Urgency:       urgency,
		Sound:         req.Sound,
		SoundPath:     strings.TrimSpace(req.SoundPath),
		ActivationURI: SanitizeActivationURI(req.ActivationURI),
		OnClick:       req.OnClick,
	}
}

// SanitizeActivationURI allows only compact, printable ASCII modex://open?...
// deep-link URIs suitable for OS notification activation handlers.
func SanitizeActivationURI(raw string) string {
	clean := strings.TrimSpace(raw)
	if len(clean) == 0 || len(clean) > 512 {
		return ""
	}
	if !strings.HasPrefix(clean, "modex://open?") {
		return ""
	}
	for i := 0; i < len(clean); i++ {
		c := clean[i]
		if c <= 0x20 || c >= 0x7f || c == '"' || c == '\'' || c == '<' || c == '>' || c == '\\' {
			return ""
		}
	}
	return clean
}

// SanitizeTag restricts synchronous replacement tags to ASCII identifier characters.
func SanitizeTag(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == ':', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= 64 {
			break
		}
	}
	return strings.Trim(b.String(), "_")
}

var (
	ansiCSIPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	ansiOSCPattern = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	ansiDCSPattern = regexp.MustCompile(`\x1b[PX^_][^\x07\x1b]*(?:\x07|\x1b\\)`)
)

// SanitizeText strips terminal escape sequences, control characters, and bidi overrides,
// collapses excess whitespace, and truncates safely on rune boundaries.
func SanitizeText(raw string, maxRunes int, allowNewline bool) string {
	if raw == "" {
		return ""
	}
	cleaned := ansiOSCPattern.ReplaceAllString(raw, " ")
	cleaned = ansiDCSPattern.ReplaceAllString(cleaned, " ")
	cleaned = ansiCSIPattern.ReplaceAllString(cleaned, " ")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")

	var b strings.Builder
	b.Grow(len(cleaned))
	for _, r := range cleaned {
		switch {
		case r == '\n':
			if allowNewline {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
		case r == '\r' || r == '\t':
			b.WriteByte(' ')
		case isUnsafeControlOrBidi(r):
			continue
		default:
			b.WriteRune(r)
		}
	}

	var normalized string
	if allowNewline {
		rawLines := strings.Split(b.String(), "\n")
		lines := make([]string, 0, len(rawLines))
		for _, ln := range rawLines {
			collapsed := strings.Join(strings.Fields(ln), " ")
			if collapsed != "" {
				lines = append(lines, collapsed)
			}
		}
		normalized = strings.Join(lines, "\n")
	} else {
		normalized = strings.Join(strings.Fields(b.String()), " ")
	}
	if maxRunes <= 0 || normalized == "" {
		return normalized
	}
	if utf8.RuneCountInString(normalized) <= maxRunes {
		return normalized
	}
	runes := []rune(normalized)
	return strings.TrimRightFunc(string(runes[:maxRunes]), unicode.IsSpace)
}

func isUnsafeControlOrBidi(r rune) bool {
	if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
		return true
	}
	switch {
	case r >= 0x202A && r <= 0x202E:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	case r == 0x200E || r == 0x200F:
		return true
	}
	return false
}
