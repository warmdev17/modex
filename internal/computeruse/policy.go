package computeruse

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
)

const configFileName = "computeruse.json"

// LoadConfig loads <stateDir>/computeruse.json. If missing, returns defaults with no warning.
// If corrupt, falls back safely to DefaultConfig() (Enabled: false) and returns a warning.
func LoadConfig(stateDir string) (Config, string) {
	def := DefaultConfig()
	if strings.TrimSpace(stateDir) == "" {
		return def, ""
	}
	path := filepath.Join(stateDir, configFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return def, ""
		}
		return def, "failed reading computeruse.json; defaulting to disabled"
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return def, ""
	}
	cfg := def
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return def, "corrupt computeruse.json recovered to safe disabled defaults"
	}
	return cfg.Normalize(), ""
}

// SaveConfig atomically writes <stateDir>/computeruse.json with mode 0600.
func SaveConfig(stateDir string, cfg Config) error {
	if strings.TrimSpace(stateDir) == "" {
		return errors.New("state directory is required")
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	norm := cfg.Normalize()
	data, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dst := filepath.Join(stateDir, configFileName)
	tmp, err := os.CreateTemp(stateDir, ".computeruse-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		cleanup()
		return err
	}
	return nil
}

// NormToPixel maps normalized 0..1000 coordinates into [0, width-1] x [0, height-1].
func NormToPixel(nx, ny, width, height int) (int, int, error) {
	if width <= 0 || height <= 0 {
		return 0, 0, errors.New("invalid display dimensions")
	}
	if nx < 0 || nx > NormCoordMax || ny < 0 || ny > NormCoordMax {
		return 0, 0, ErrInvalidCoords
	}
	px := (nx * (width - 1)) / NormCoordMax
	py := (ny * (height - 1)) / NormCoordMax
	if px < 0 {
		px = 0
	}
	if px >= width {
		px = width - 1
	}
	if py < 0 {
		py = 0
	}
	if py >= height {
		py = height - 1
	}
	return px, py, nil
}

// ValidateAppURL restricts launched browser URLs to empty, http, or https.
func ValidateAppURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if len(trimmed) > 4096 || strings.ContainsAny(trimmed, "\r\n\x00") {
		return ErrInvalidURL
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ErrInvalidURL
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ErrInvalidURL
	}
	if strings.TrimSpace(u.Host) == "" {
		return ErrInvalidURL
	}
	return nil
}

// DefaultDomainDenylist returns fail-closed sensitive banking/vault domains never shared with agents by default.
func DefaultDomainDenylist() []string {
	return []string{
		"vault.bitwarden.com",
		"*.1password.com",
		"*.lastpass.com",
		"*.chase.com",
		"*.bankofamerica.com",
		"*.wellsfargo.com",
		"*.paypal.com",
		"*.stripe.com",
		"*.binance.com",
		"*.coinbase.com",
	}
}

// NormalizeDomainPatterns cleans, deduplicates, and caps hostname / *.domain.tld patterns (max 100).
func NormalizeDomainPatterns(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		s := strings.ToLower(strings.TrimSpace(raw))
		if s == "" || s == "*" || s == "*." {
			continue
		}
		if strings.Contains(s, "://") {
			if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
				s = strings.ToLower(u.Hostname())
			} else {
				continue
			}
		} else {
			if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
				s = s[:idx]
			}
			if idx := strings.LastIndex(s, ":"); idx >= 0 && !strings.Contains(s, "]") {
				s = s[:idx]
			}
		}
		s = strings.Trim(s, ".")
		wildcard := false
		if strings.HasPrefix(s, "*.") {
			wildcard = true
			s = strings.Trim(strings.TrimPrefix(s, "*."), ".")
		}
		if s == "" || strings.ContainsAny(s, " \t\r\n*\\@") || !strings.Contains(s, ".") {
			continue
		}
		pat := s
		if wildcard {
			pat = "*." + s
		}
		if !seen[pat] {
			seen[pat] = true
			out = append(out, pat)
			if len(out) >= 100 {
				break
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// MatchDomainPattern matches an exact hostname or *.domain.tld wildcard (matching base domain and subdomains).
func MatchDomainPattern(host, pattern string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "."))
	p := strings.ToLower(strings.Trim(strings.TrimSpace(pattern), "."))
	if h == "" || p == "" {
		return false
	}
	if strings.HasPrefix(p, "*.") {
		base := strings.TrimPrefix(p, "*.")
		return h == base || strings.HasSuffix(h, "."+base)
	}
	return h == p
}

// CheckDomainAllowed enforces Zero-Trust domain policy: denylist always wins over allowlist.
func CheckDomainAllowed(rawURL string, denylist, allowlist []string) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || strings.EqualFold(trimmed, "about:blank") {
		return nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "."))
	if host == "" {
		return nil
	}
	for _, pat := range denylist {
		if MatchDomainPattern(host, pat) {
			return fmt.Errorf("%w: %s (matched %s)", ErrDomainBlocked, host, pat)
		}
	}
	if len(allowlist) > 0 {
		for _, pat := range allowlist {
			if MatchDomainPattern(host, pat) {
				return nil
			}
		}
		return fmt.Errorf("%w: %s (not in allowlist)", ErrDomainBlocked, host)
	}
	return nil
}

var sensitiveActionPhrases = []string{
	"delete account",
	"delete repository",
	"permanently delete",
	"wire transfer",
	"send money",
	"confirm payment",
	"place order",
	"pay now",
	"authorize payment",
	"transfer funds",
	"reset password",
	"revoke all",
}

// DetectSensitiveActionPhrase checks visible button/action labels for high-risk financial or destructive operations.
func DetectSensitiveActionPhrase(text string) (string, bool) {
	norm := strings.ToLower(strings.Join(strings.Fields(text), " "))
	if norm == "" {
		return "", false
	}
	for _, phrase := range sensitiveActionPhrases {
		if strings.Contains(norm, phrase) {
			return phrase, true
		}
	}
	return "", false
}

var allowedKeySyms = map[string]string{
	"return": "Return", "enter": "Return",
	"escape": "Escape", "esc": "Escape",
	"tab": "Tab", "iso_left_tab": "ISO_Left_Tab",
	"backspace": "BackSpace", "delete": "Delete", "del": "Delete",
	"insert": "Insert",
	"up": "Up", "down": "Down", "left": "Left", "right": "Right",
	"home": "Home", "end": "End",
	"page_up": "Page_Up", "pageup": "Page_Up", "prior": "Page_Up",
	"page_down": "Page_Down", "pagedown": "Page_Down", "next": "Page_Down",
	"space": "space",
	"minus": "minus", "equal": "equal", "plus": "plus",
	"slash": "slash", "backslash": "backslash",
	"period": "period", "comma": "comma", "colon": "colon", "semicolon": "semicolon",
	"f1": "F1", "f2": "F2", "f3": "F3", "f4": "F4",
	"f5": "F5", "f6": "F6", "f7": "F7", "f8": "F8",
	"f9": "F9", "f10": "F10", "f11": "F11", "f12": "F12",
}

var allowedModifiers = map[string]string{
	"ctrl":    "ctrl",
	"control": "ctrl",
	"alt":     "alt",
	"shift":   "shift",
	"super":   "super",
	"meta":    "super",
}

// ValidateKeyCombo validates and canonicalizes an xdotool key combo string.
// Rejects shell metacharacters, XF86* hardware keys, and VT-switching combos.
func ValidateKeyCombo(keys string) (string, error) {
	trimmed := strings.TrimSpace(keys)
	if trimmed == "" || len(trimmed) > 64 {
		return "", ErrInvalidKey
	}
	if strings.ContainsAny(trimmed, "\r\n\t\x00;`$&|<>\"'\\") {
		return "", ErrInvalidKey
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "xf86") {
		return "", ErrInvalidKey
	}
	parts := strings.Split(trimmed, "+")
	if len(parts) > 4 {
		return "", ErrInvalidKey
	}
	out := make([]string, 0, len(parts))
	hasCtrl := false
	hasAlt := false
	finalKey := ""
	for i, raw := range parts {
		tok := strings.TrimSpace(raw)
		if tok == "" {
			return "", ErrInvalidKey
		}
		low := strings.ToLower(tok)
		if strings.HasPrefix(low, "xf86") {
			return "", ErrInvalidKey
		}
		if i < len(parts)-1 {
			mod, ok := allowedModifiers[low]
			if !ok {
				return "", ErrInvalidKey
			}
			if mod == "ctrl" {
				hasCtrl = true
			}
			if mod == "alt" {
				hasAlt = true
			}
			out = append(out, mod)
			continue
		}
		if sym, ok := allowedKeySyms[low]; ok {
			finalKey = sym
			out = append(out, sym)
			continue
		}
		if len(tok) == 1 {
			r := rune(tok[0])
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
				finalKey = tok
				out = append(out, tok)
				continue
			}
		}
		return "", ErrInvalidKey
	}
	if hasCtrl && hasAlt && strings.HasPrefix(finalKey, "F") && len(finalKey) >= 2 {
		return "", fmt.Errorf("%w: VT-switching combinations are blocked", ErrInvalidKey)
	}
	return strings.Join(out, "+"), nil
}

// ValidateButton normalizes mouse button names.
func ValidateButton(button string) (string, int, error) {
	switch strings.ToLower(strings.TrimSpace(button)) {
	case "", "left":
		return "left", 1, nil
	case "middle":
		return "middle", 2, nil
	case "right":
		return "right", 3, nil
	default:
		return "", 0, errors.New("invalid_button: expected left, middle, or right")
	}
}

// RateLimiter enforces a sliding 1-second action cap.
type RateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	stamps []time.Time
	nowFn  func() time.Time
}

func NewRateLimiter(perSec int) *RateLimiter {
	if perSec <= 0 {
		perSec = DefaultRateLimitPerSec
	}
	return &RateLimiter{
		limit:  perSec,
		window: time.Second,
		nowFn:  time.Now,
	}
}

func (r *RateLimiter) SetLimit(perSec int) {
	if perSec <= 0 {
		perSec = DefaultRateLimitPerSec
	}
	r.mu.Lock()
	r.limit = perSec
	r.mu.Unlock()
}

func (r *RateLimiter) Allow() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.nowFn()
	cutoff := now.Add(-r.window)
	keep := r.stamps[:0]
	for _, ts := range r.stamps {
		if ts.After(cutoff) {
			keep = append(keep, ts)
		}
	}
	r.stamps = keep
	if len(r.stamps) >= r.limit {
		return false
	}
	r.stamps = append(r.stamps, now)
	return true
}

// StepBudget bounds the number of agent mutating GUI actions per turn/session window.
type StepBudget struct {
	mu    sync.Mutex
	used  int
	limit int
}

func NewStepBudget(limit int) *StepBudget {
	if limit <= 0 {
		limit = DefaultMaxStepsPerTurn
	}
	return &StepBudget{limit: limit}
}

func (b *StepBudget) SetLimit(limit int) {
	if limit <= 0 {
		limit = DefaultMaxStepsPerTurn
	}
	b.mu.Lock()
	b.limit = limit
	b.mu.Unlock()
}

func (b *StepBudget) Take() (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used >= b.limit {
		return b.used, false
	}
	b.used++
	return b.used, true
}

func (b *StepBudget) Reset() {
	b.mu.Lock()
	b.used = 0
	b.mu.Unlock()
}

func (b *StepBudget) Used() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// ResizeImage scales src down so its longest edge is <= maxEdge while preserving aspect ratio.
// Returns src unchanged if it already fits.
func ResizeImage(src image.Image, maxEdge int) image.Image {
	if src == nil || maxEdge <= 0 {
		return src
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return src
	}
	longest := sw
	if sh > longest {
		longest = sh
	}
	if longest <= maxEdge {
		return src
	}
	var dw, dh int
	if sw >= sh {
		dw = maxEdge
		dh = (sh * maxEdge) / sw
	} else {
		dh = maxEdge
		dw = (sw * maxEdge) / sh
	}
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := sb.Min.Y + (y*sh)/dh
		for x := 0; x < dw; x++ {
			sx := sb.Min.X + (x*sw)/dw
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

// EncodeBoundedJPEG resizes src to <= maxEdge and adaptively lowers JPEG quality
// (and resolution if needed) until the encoded bytes fit within maxBytes.
func EncodeBoundedJPEG(src image.Image, maxEdge, quality, maxBytes int) ([]byte, int, int, error) {
	if src == nil {
		return nil, 0, 0, errors.New("nil image")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxFrameBytes
	}
	if quality <= 0 {
		quality = DefaultStreamJPEGQuality
	}
	qualities := []int{quality, 55, 42}
	edges := []int{maxEdge, 960, 768, 640}
	var lastData []byte
	var lastW, lastH int
	for _, edge := range edges {
		img := ResizeImage(src, edge)
		b := img.Bounds()
		lastW, lastH = b.Dx(), b.Dy()
		for _, q := range qualities {
			if q > quality {
				continue
			}
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
				return nil, 0, 0, err
			}
			lastData = buf.Bytes()
			if len(lastData) <= maxBytes {
				return lastData, lastW, lastH, nil
			}
		}
	}
	return lastData, lastW, lastH, nil
}

// RenderThumbnailWithDot crops a ThumbnailWidth x ThumbnailHeight patch centered
// around (px, py), draws a red target ring and center dot, and returns base64 JPEG.
func RenderThumbnailWithDot(src image.Image, px, py int) (string, error) {
	if src == nil {
		return "", errors.New("nil image")
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return "", errors.New("empty image")
	}
	tw := ThumbnailWidth
	th := ThumbnailHeight
	if tw > sw {
		tw = sw
	}
	if th > sh {
		th = sh
	}
	x0 := sb.Min.X + px - tw/2
	y0 := sb.Min.Y + py - th/2
	if x0 < sb.Min.X {
		x0 = sb.Min.X
	}
	if x0+tw > sb.Max.X {
		x0 = sb.Max.X - tw
	}
	if y0 < sb.Min.Y {
		y0 = sb.Min.Y
	}
	if y0+th > sb.Max.Y {
		y0 = sb.Max.Y - th
	}
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	draw.Draw(dst, dst.Bounds(), src, image.Pt(x0, y0), draw.Src)

	cx := sb.Min.X + px - x0
	cy := sb.Min.Y + py - y0
	if cx < 0 {
		cx = 0
	}
	if cx >= tw {
		cx = tw - 1
	}
	if cy < 0 {
		cy = 0
	}
	if cy >= th {
		cy = th - 1
	}
	drawTargetDot(dst, cx, cy)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 70}); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// RenderOverviewThumbnail resizes src down to <= maxWidth (preserving aspect ratio),
// optionally overlays a target dot at normalized coordinates (nx, ny in 0..1000),
// and adaptively compresses to JPEG <= MaxOverviewThumbnailBytes as base64.
func RenderOverviewThumbnail(src image.Image, maxWidth, nx, ny int) (string, error) {
	if src == nil {
		return "", errors.New("nil image")
	}
	if maxWidth <= 0 {
		maxWidth = OverviewThumbnailWidth
	}
	widths := []int{maxWidth, 280, 220}
	qualities := []int{68, 55, 42, 32}
	var last []byte
	for _, w := range widths {
		if w > maxWidth {
			continue
		}
		sb := src.Bounds()
		sw, sh := sb.Dx(), sb.Dy()
		if sw <= 0 || sh <= 0 {
			return "", errors.New("empty image")
		}
		dw, dh := sw, sh
		if sw > w {
			dw = w
			dh = (sh * w) / sw
			if dh < 1 {
				dh = 1
			}
		}
		dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
		for y := 0; y < dh; y++ {
			sy := sb.Min.Y + (y*sh)/dh
			for x := 0; x < dw; x++ {
				sx := sb.Min.X + (x*sw)/dw
				dst.Set(x, y, src.At(sx, sy))
			}
		}
		if nx >= 0 && ny >= 0 && nx <= NormCoordMax && ny <= NormCoordMax {
			if cx, cy, err := NormToPixel(nx, ny, dw, dh); err == nil {
				drawTargetDot(dst, cx, cy)
			}
		}
		for _, q := range qualities {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: q}); err != nil {
				return "", err
			}
			last = buf.Bytes()
			if len(last) <= MaxOverviewThumbnailBytes {
				return base64.StdEncoding.EncodeToString(last), nil
			}
		}
	}
	return base64.StdEncoding.EncodeToString(last), nil
}

// RenderOverviewThumbnailFromJPEG decodes a cached JPEG frame and delegates to RenderOverviewThumbnail.
func RenderOverviewThumbnailFromJPEG(jpegBytes []byte, maxWidth, nx, ny int) (string, error) {
	if len(jpegBytes) == 0 {
		return "", errors.New("empty jpeg bytes")
	}
	img, _, err := image.Decode(bytes.NewReader(jpegBytes))
	if err != nil {
		return "", err
	}
	return RenderOverviewThumbnail(img, maxWidth, nx, ny)
}

// RenderElementCropThumbnail crops a padded region around an element bounding box
// (viewport coords px,py,pw,ph within vw x vh), scales down to <=320px wide, draws a
// 2px sapphire highlight rectangle around the element, and adaptively encodes JPEG <= MaxOverviewThumbnailBytes.
func RenderElementCropThumbnail(jpegBytes []byte, px, py, pw, ph, vw, vh int) (string, error) {
	if len(jpegBytes) == 0 {
		return "", errors.New("empty jpeg bytes")
	}
	src, _, err := image.Decode(bytes.NewReader(jpegBytes))
	if err != nil {
		return "", err
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return "", errors.New("empty image")
	}
	scaleX := 1.0
	scaleY := 1.0
	if vw > 0 && vh > 0 {
		scaleX = float64(sw) / float64(vw)
		scaleY = float64(sh) / float64(vh)
	}
	ex := int(float64(px) * scaleX)
	ey := int(float64(py) * scaleY)
	ew := int(float64(pw) * scaleX)
	eh := int(float64(ph) * scaleY)
	if ew < 4 {
		ew = 4
	}
	if eh < 4 {
		eh = 4
	}
	if ex < 0 {
		ex = 0
	}
	if ey < 0 {
		ey = 0
	}
	if ex >= sw {
		ex = sw - 1
	}
	if ey >= sh {
		ey = sh - 1
	}
	if ex+ew > sw {
		ew = sw - ex
	}
	if ey+eh > sh {
		eh = sh - ey
	}

	padX := ew / 2
	if padX < 48 {
		padX = 48
	}
	padY := eh / 2
	if padY < 36 {
		padY = 36
	}
	cropW := ew + padX*2
	cropH := eh + padY*2
	if cropW < 180 {
		cropW = 180
	}
	if cropH < 100 {
		cropH = 100
	}
	if cropW > sw {
		cropW = sw
	}
	if cropH > sh {
		cropH = sh
	}
	cx := ex + ew/2
	cy := ey + eh/2
	x0 := cx - cropW/2
	y0 := cy - cropH/2
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x0+cropW > sw {
		x0 = sw - cropW
	}
	if y0+cropH > sh {
		y0 = sh - cropH
	}

	dw, dh := cropW, cropH
	const maxCropWidth = 320
	if dw > maxCropWidth {
		dw = maxCropWidth
		dh = (cropH * maxCropWidth) / cropW
		if dh < 1 {
			dh = 1
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := sb.Min.Y + y0 + (y*cropH)/dh
		for x := 0; x < dw; x++ {
			sx := sb.Min.X + x0 + (x*cropW)/dw
			dst.Set(x, y, src.At(sx, sy))
		}
	}

	rx0 := ((ex - x0) * dw) / cropW
	ry0 := ((ey - y0) * dh) / cropH
	rx1 := ((ex + ew - x0) * dw) / cropW
	ry1 := ((ey + eh - y0) * dh) / cropH
	if rx0 < 0 {
		rx0 = 0
	}
	if ry0 < 0 {
		ry0 = 0
	}
	if rx1 >= dw {
		rx1 = dw - 1
	}
	if ry1 >= dh {
		ry1 = dh - 1
	}
	drawHighlightRect(dst, rx0, ry0, rx1, ry1, color.RGBA{R: 137, G: 180, B: 250, A: 255}, 2)

	qualities := []int{72, 58, 44, 32}
	var last []byte
	for _, q := range qualities {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: q}); err != nil {
			return "", err
		}
		last = buf.Bytes()
		if len(last) <= MaxOverviewThumbnailBytes {
			return base64.StdEncoding.EncodeToString(last), nil
		}
	}
	return base64.StdEncoding.EncodeToString(last), nil
}

func drawHighlightRect(img *image.RGBA, x0, y0, x1, y1 int, col color.RGBA, thickness int) {
	b := img.Bounds()
	if x1 <= x0 || y1 <= y0 || thickness <= 0 {
		return
	}
	for t := 0; t < thickness; t++ {
		top := y0 + t
		bot := y1 - t
		left := x0 + t
		right := x1 - t
		for x := left; x <= right; x++ {
			if x >= b.Min.X && x < b.Max.X {
				if top >= b.Min.Y && top < b.Max.Y {
					img.SetRGBA(x, top, col)
				}
				if bot >= b.Min.Y && bot < b.Max.Y {
					img.SetRGBA(x, bot, col)
				}
			}
		}
		for y := top; y <= bot; y++ {
			if y >= b.Min.Y && y < b.Max.Y {
				if left >= b.Min.X && left < b.Max.X {
					img.SetRGBA(left, y, col)
				}
				if right >= b.Min.X && right < b.Max.X {
					img.SetRGBA(right, y, col)
				}
			}
		}
	}
}

func drawTargetDot(img *image.RGBA, cx, cy int) {
	b := img.Bounds()
	ringWhite := color.RGBA{R: 255, G: 255, B: 255, A: 235}
	ringRed := color.RGBA{R: 243, G: 68, B: 90, A: 255}
	for dy := -12; dy <= 12; dy++ {
		for dx := -12; dx <= 12; dx++ {
			px := cx + dx
			py := cy + dy
			if px < b.Min.X || px >= b.Max.X || py < b.Min.Y || py >= b.Max.Y {
				continue
			}
			d2 := dx*dx + dy*dy
			switch {
			case d2 <= 16:
				img.SetRGBA(px, py, ringRed)
			case d2 >= 64 && d2 <= 100:
				img.SetRGBA(px, py, ringRed)
			case d2 > 100 && d2 <= 132:
				img.SetRGBA(px, py, ringWhite)
			case d2 > 49 && d2 < 64:
				img.SetRGBA(px, py, ringWhite)
			}
		}
	}
}

func sanitizeActionText(s string, maxRunes int) string {
	var b strings.Builder
	count := 0
	for _, r := range s {
		if unicode.IsControl(r) && r != ' ' {
			continue
		}
		if count >= maxRunes {
			b.WriteRune('…')
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	out := s[:maxBytes]
	for len(out) > 0 && (out[len(out)-1]&0xC0) == 0x80 {
		out = out[:len(out)-1]
	}
	if len(out) > 0 && (out[len(out)-1]&0x80) != 0 {
		out = out[:len(out)-1]
	}
	return out
}
