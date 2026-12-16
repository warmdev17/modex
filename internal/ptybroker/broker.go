package ptybroker

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MaxSessions     = 16
	RingBufferBytes = 256 * 1024
	MaxWriteBytes   = 64 * 1024
	DefaultCols     = 120
	DefaultRows     = 36
	MinCols         = 20
	MaxCols         = 400
	MinRows         = 5
	MaxRows         = 200
	FlushInterval   = 16 * time.Millisecond
	FlushChunkBytes = 8 * 1024
	maxEnvEntries   = 32
	exitDrainGrace  = 120 * time.Millisecond
)

var (
	ErrTooManySessions = errors.New("maximum active terminal sessions (16) reached")
	ErrSessionNotFound = errors.New("terminal session not found")
	ErrSessionExited   = errors.New("terminal session has already exited")
	ErrClosed          = errors.New("terminal broker is closed")
)

// CreateRequest defines validated options for creating a persistent PTY session.
type CreateRequest struct {
	Cwd     string
	Title   string
	Shell   string
	Command []string
	Cols    int
	Rows    int
	Env     map[string]string
}

// SessionInfo is the public wire metadata snapshot for a terminal session.
type SessionInfo struct {
	TermID    string   `json:"term_id"`
	Title     string   `json:"title,omitempty"`
	Cwd       string   `json:"cwd"`
	Shell     string   `json:"shell"`
	Command   []string `json:"command,omitempty"`
	Cols      int      `json:"cols"`
	Rows      int      `json:"rows"`
	PID       int      `json:"pid,omitempty"`
	Status    string   `json:"status"`
	ExitCode  *int     `json:"exit_code,omitempty"`
	Offset    uint64   `json:"offset"`
	CreatedAt int64    `json:"created_at"`
	ExitedAt  *int64   `json:"exited_at,omitempty"`
}

// ReadResult returns a slice of terminal output starting at Offset.
type ReadResult struct {
	TermID     string `json:"term_id"`
	Offset     uint64 `json:"offset"`
	NextOffset uint64 `json:"next_offset"`
	Truncated  bool   `json:"truncated,omitempty"`
	DataB64    string `json:"data_b64"`
	Status     string `json:"status"`
	ExitCode   *int   `json:"exit_code,omitempty"`
}

type ptyHandle interface {
	io.ReadWriteCloser
	PID() int
	Resize(cols, rows int) error
	Signal(sig string) error
	Wait() (int, error)
}

type ringBuffer struct {
	data       []byte
	start      int
	size       int
	baseOffset uint64
	nextOffset uint64
}

func newRingBuffer(capacity int) *ringBuffer {
	return &ringBuffer{data: make([]byte, capacity)}
}

func (r *ringBuffer) Append(p []byte) (startOff, nextOff uint64) {
	if len(p) == 0 {
		return r.nextOffset, r.nextOffset
	}
	capBytes := len(r.data)
	startOff = r.nextOffset
	if len(p) >= capBytes {
		tail := p[len(p)-capBytes:]
		copy(r.data, tail)
		r.start = 0
		r.size = capBytes
		r.nextOffset += uint64(len(p))
		r.baseOffset = r.nextOffset - uint64(capBytes)
		return startOff, r.nextOffset
	}
	if r.size+len(p) > capBytes {
		drop := r.size + len(p) - capBytes
		r.start = (r.start + drop) % capBytes
		r.size -= drop
		r.baseOffset += uint64(drop)
	}
	writePos := (r.start + r.size) % capBytes
	firstPart := capBytes - writePos
	if firstPart > len(p) {
		firstPart = len(p)
	}
	copy(r.data[writePos:], p[:firstPart])
	if firstPart < len(p) {
		copy(r.data[0:], p[firstPart:])
	}
	r.size += len(p)
	r.nextOffset += uint64(len(p))
	return startOff, r.nextOffset
}

func (r *ringBuffer) Read(sinceOffset uint64, maxBytes int) (offset, nextOffset uint64, truncated bool, out []byte) {
	if sinceOffset < r.baseOffset {
		truncated = true
		sinceOffset = r.baseOffset
	}
	if sinceOffset >= r.nextOffset {
		return r.nextOffset, r.nextOffset, truncated, nil
	}
	avail := int(r.nextOffset - sinceOffset)
	if maxBytes <= 0 || maxBytes > avail {
		maxBytes = avail
	}
	rel := int(sinceOffset - r.baseOffset)
	capBytes := len(r.data)
	out = make([]byte, maxBytes)
	readPos := (r.start + rel) % capBytes
	firstPart := capBytes - readPos
	if firstPart > maxBytes {
		firstPart = maxBytes
	}
	copy(out, r.data[readPos:readPos+firstPart])
	if firstPart < maxBytes {
		copy(out[firstPart:], r.data[:maxBytes-firstPart])
	}
	return sinceOffset, sinceOffset + uint64(maxBytes), truncated, out
}

type session struct {
	id        string
	title     string
	cwd       string
	shell     string
	command   []string
	pid       int
	createdAt int64
	handle    ptyHandle
	drainDone chan struct{}
	exitDone  chan struct{}

	mu       sync.Mutex
	cols     int
	rows     int
	status   string
	exitCode *int
	exitedAt *int64
	closing  bool
	ring     *ringBuffer
}

func (s *session) infoLocked() SessionInfo {
	var exitCodeCopy *int
	if s.exitCode != nil {
		v := *s.exitCode
		exitCodeCopy = &v
	}
	var exitedAtCopy *int64
	if s.exitedAt != nil {
		v := *s.exitedAt
		exitedAtCopy = &v
	}
	var cmdCopy []string
	if len(s.command) > 0 {
		cmdCopy = append([]string(nil), s.command...)
	}
	return SessionInfo{
		TermID:    s.id,
		Title:     s.title,
		Cwd:       s.cwd,
		Shell:     s.shell,
		Command:   cmdCopy,
		Cols:      s.cols,
		Rows:      s.rows,
		PID:       s.pid,
		Status:    s.status,
		ExitCode:  exitCodeCopy,
		Offset:    s.ring.nextOffset,
		CreatedAt: s.createdAt,
		ExitedAt:  exitedAtCopy,
	}
}

// Broker owns persistent pseudo-terminal sessions and fans output via emit.
type Broker struct {
	emit func(method string, payload any)

	mu       sync.Mutex
	closed   bool
	creating int
	createWG sync.WaitGroup
	sessions map[string]*session
}

// New creates a PTY broker emitting lifecycle and coalesced output events to emit.
func New(emit func(method string, payload any)) *Broker {
	return &Broker{
		emit:     emit,
		sessions: make(map[string]*session),
	}
}

func randomTermID() string {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("tm_%d", time.Now().UnixNano())
	}
	return "tm_" + hex.EncodeToString(raw[:])
}

// ValidID reports whether id has valid Modex term_id syntax.
func ValidID(id string) bool {
	if len(id) < 4 || len(id) > 64 || !strings.HasPrefix(id, "tm_") {
		return false
	}
	for i := 3; i < len(id); i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// ValidSignal normalizes and checks supported signal names.
func ValidSignal(raw string) (string, bool) {
	sig := strings.ToUpper(strings.TrimSpace(raw))
	switch sig {
	case "SIGINT", "SIGTERM", "SIGKILL", "SIGHUP", "EOF":
		return sig, true
	default:
		return "", false
	}
}

func normalizeSize(cols, rows int, strict bool) (int, int, error) {
	if cols == 0 && !strict {
		cols = DefaultCols
	}
	if rows == 0 && !strict {
		rows = DefaultRows
	}
	if cols < MinCols || cols > MaxCols {
		return 0, 0, fmt.Errorf("cols must be between %d and %d", MinCols, MaxCols)
	}
	if rows < MinRows || rows > MaxRows {
		return 0, 0, fmt.Errorf("rows must be between %d and %d", MinRows, MaxRows)
	}
	return cols, rows, nil
}

func buildSanitizedEnv(termID string, overrides map[string]string) ([]string, error) {
	if len(overrides) > maxEnvEntries {
		return nil, fmt.Errorf("env accepts at most %d overrides", maxEnvEntries)
	}
	blocked := map[string]bool{
		"BASH_ENV": true,
		"ENV":      true,
		"IFS":      true,
	}
	merged := make(map[string]string)
	var keys []string
	setKey := func(k, v string) {
		if _, exists := merged[k]; !exists {
			keys = append(keys, k)
		}
		merged[k] = v
	}
	for _, entry := range os.Environ() {
		idx := strings.IndexByte(entry, '=')
		if idx <= 0 {
			continue
		}
		setKey(entry[:idx], entry[idx+1:])
	}
	for k, v := range overrides {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, "=\r\n\x00") || strings.ContainsAny(v, "\r\n\x00") {
			return nil, errors.New("invalid environment variable")
		}
		upper := strings.ToUpper(k)
		if blocked[upper] || strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") {
			return nil, fmt.Errorf("protected environment variable %q cannot be overridden", k)
		}
		setKey(k, v)
	}
	setKey("TERM", "xterm-256color")
	setKey("COLORTERM", "truecolor")
	setKey("MODEX_TERM_ID", termID)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+merged[k])
	}
	return out, nil
}

func validateCwd(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !filepath.IsAbs(trimmed) || strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", errors.New("cwd must be an existing absolute directory")
	}
	resolved, err := filepath.EvalSymlinks(trimmed)
	if err != nil {
		return "", errors.New("cwd does not exist")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", errors.New("cwd must be a directory")
	}
	return resolved, nil
}

// Create spawns a new persistent PTY session and starts its background coalescing pump.
func (b *Broker) Create(req CreateRequest) (SessionInfo, error) {
	cwd, err := validateCwd(req.Cwd)
	if err != nil {
		return SessionInfo{}, err
	}
	cols, rows, err := normalizeSize(req.Cols, req.Rows, false)
	if err != nil {
		return SessionInfo{}, err
	}
	title := strings.TrimSpace(req.Title)
	if len(title) > 120 {
		title = title[:120]
	}
	for _, arg := range req.Command {
		if strings.ContainsRune(arg, 0) {
			return SessionInfo{}, errors.New("command contains invalid NUL byte")
		}
	}
	if strings.ContainsRune(req.Shell, 0) || strings.ContainsAny(req.Shell, "\r\n") {
		return SessionInfo{}, errors.New("shell contains invalid characters")
	}

	termID := randomTermID()
	env, err := buildSanitizedEnv(termID, req.Env)
	if err != nil {
		return SessionInfo{}, err
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return SessionInfo{}, ErrClosed
	}
	if len(b.sessions)+b.creating >= MaxSessions {
		var oldestExited *session
		for _, s := range b.sessions {
			s.mu.Lock()
			st := s.status
			s.mu.Unlock()
			if st == "exited" && (oldestExited == nil || s.createdAt < oldestExited.createdAt) {
				oldestExited = s
			}
		}
		if oldestExited == nil {
			b.mu.Unlock()
			return SessionInfo{}, ErrTooManySessions
		}
		delete(b.sessions, oldestExited.id)
	}
	b.creating++
	b.createWG.Add(1)
	b.mu.Unlock()
	defer b.createWG.Done()

	reserved := true
	defer func() {
		if reserved {
			b.mu.Lock()
			b.creating--
			b.mu.Unlock()
		}
	}()

	shellUsed, cmdCopy, handle, err := spawnPTY(cwd, req.Shell, req.Command, cols, rows, env)
	if err != nil {
		return SessionInfo{}, err
	}

	sess := &session{
		id:        termID,
		title:     title,
		cwd:       cwd,
		shell:     shellUsed,
		command:   cmdCopy,
		pid:       handle.PID(),
		createdAt: time.Now().Unix(),
		handle:    handle,
		drainDone: make(chan struct{}),
		exitDone:  make(chan struct{}),
		cols:      cols,
		rows:      rows,
		status:    "running",
		ring:      newRingBuffer(RingBufferBytes),
	}

	b.mu.Lock()
	b.creating--
	reserved = false
	if b.closed {
		b.mu.Unlock()
		terminateHandle(handle)
		return SessionInfo{}, ErrClosed
	}
	b.sessions[termID] = sess
	info := sess.infoLocked()
	b.mu.Unlock()

	chunkCh := make(chan []byte, 64)
	go b.readPTY(sess, chunkCh)
	go b.coalescePTY(sess, chunkCh)
	go b.waitPTY(sess)

	b.emitEvent("term/created", map[string]any{"term": info})
	return info, nil
}

func (b *Broker) emitEvent(method string, payload any) {
	if b.emit != nil {
		b.emit(method, payload)
	}
}

func (b *Broker) readPTY(sess *session, chunkCh chan<- []byte) {
	defer close(chunkCh)
	buf := make([]byte, FlushChunkBytes)
	for {
		n, err := sess.handle.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			chunkCh <- chunk
		}
		if err != nil {
			return
		}
	}
}

func (b *Broker) coalescePTY(sess *session, chunkCh <-chan []byte) {
	defer close(sess.drainDone)
	var pending []byte
	var timer *time.Timer
	var timerCh <-chan time.Time

	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer = nil
			timerCh = nil
		}
	}

	flush := func() {
		stopTimer()
		if len(pending) == 0 {
			return
		}
		batch := pending
		pending = nil

		sess.mu.Lock()
		startOff, nextOff := sess.ring.Append(batch)
		sess.mu.Unlock()

		b.emitEvent("term/output", map[string]any{
			"term_id":     sess.id,
			"offset":      startOff,
			"next_offset": nextOff,
			"data_b64":    base64.StdEncoding.EncodeToString(batch),
		})
	}

	for {
		select {
		case chunk, ok := <-chunkCh:
			if !ok {
				flush()
				return
			}
			pending = append(pending, chunk...)
			if len(pending) >= FlushChunkBytes {
				flush()
			} else if timer == nil {
				timer = time.NewTimer(FlushInterval)
				timerCh = timer.C
			}
		case <-timerCh:
			flush()
		}
	}
}

func (b *Broker) waitPTY(sess *session) {
	defer close(sess.exitDone)
	exitCode, waitErr := sess.handle.Wait()
	if waitErr != nil && exitCode == 0 {
		exitCode = -1
	}

	// Allow kernel/ConPTY tail output to finish flushing before closing the PTY handle.
	grace := time.NewTimer(exitDrainGrace)
	select {
	case <-sess.drainDone:
		grace.Stop()
	case <-grace.C:
		_ = sess.handle.Close()
		<-sess.drainDone
	}
	_ = sess.handle.Close()

	now := time.Now().Unix()
	code := exitCode
	sess.mu.Lock()
	sess.status = "exited"
	sess.exitCode = &code
	sess.exitedAt = &now
	sess.mu.Unlock()

	b.emitEvent("term/exited", map[string]any{
		"term_id":   sess.id,
		"status":    "exited",
		"exit_code": code,
		"exited_at": now,
	})
}

func (b *Broker) get(termID string) (*session, error) {
	if !ValidID(termID) {
		return nil, ErrSessionNotFound
	}
	b.mu.Lock()
	sess := b.sessions[termID]
	b.mu.Unlock()
	if sess == nil {
		return nil, ErrSessionNotFound
	}
	return sess, nil
}

// List returns active and exited terminal sessions optionally filtered by canonical workspace prefix.
func (b *Broker) List(workspace string) []SessionInfo {
	var filterDir string
	if strings.TrimSpace(workspace) != "" {
		if resolved, err := filepath.EvalSymlinks(filepath.Clean(workspace)); err == nil {
			filterDir = resolved
		} else {
			filterDir = filepath.Clean(workspace)
		}
	}
	b.mu.Lock()
	sessions := make([]*session, 0, len(b.sessions))
	for _, s := range b.sessions {
		sessions = append(sessions, s)
	}
	b.mu.Unlock()

	out := make([]SessionInfo, 0, len(sessions))
	for _, s := range sessions {
		s.mu.Lock()
		info := s.infoLocked()
		s.mu.Unlock()
		if filterDir != "" && !isSameOrSubpath(filterDir, info.Cwd) {
			continue
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].TermID < out[j].TermID
	})
	return out
}

// Read returns ring-buffer output from sinceOffset bounded by maxBytes (default 64 KiB).
func (b *Broker) Read(termID string, sinceOffset uint64, maxBytes int) (ReadResult, error) {
	sess, err := b.get(termID)
	if err != nil {
		return ReadResult{}, err
	}
	if maxBytes <= 0 || maxBytes > MaxWriteBytes {
		maxBytes = MaxWriteBytes
	}
	sess.mu.Lock()
	off, nextOff, truncated, data := sess.ring.Read(sinceOffset, maxBytes)
	st := sess.status
	var exitCodeCopy *int
	if sess.exitCode != nil {
		v := *sess.exitCode
		exitCodeCopy = &v
	}
	sess.mu.Unlock()

	return ReadResult{
		TermID:     termID,
		Offset:     off,
		NextOffset: nextOff,
		Truncated:  truncated,
		DataB64:    base64.StdEncoding.EncodeToString(data),
		Status:     st,
		ExitCode:   exitCodeCopy,
	}, nil
}

// Write forwards raw bytes (<= 64 KiB) to a running PTY session.
func (b *Broker) Write(termID string, data []byte) (int, error) {
	if len(data) > MaxWriteBytes {
		return 0, fmt.Errorf("write exceeds %d byte limit", MaxWriteBytes)
	}
	sess, err := b.get(termID)
	if err != nil {
		return 0, err
	}
	sess.mu.Lock()
	exited := sess.status != "running" || sess.closing
	sess.mu.Unlock()
	if exited {
		return 0, ErrSessionExited
	}
	if len(data) == 0 {
		return 0, nil
	}
	return sess.handle.Write(data)
}

// Resize updates the PTY dimensions cleanly.
func (b *Broker) Resize(termID string, cols, rows int) (SessionInfo, error) {
	cols, rows, err := normalizeSize(cols, rows, true)
	if err != nil {
		return SessionInfo{}, err
	}
	sess, err := b.get(termID)
	if err != nil {
		return SessionInfo{}, err
	}
	sess.mu.Lock()
	if sess.status != "running" || sess.closing {
		sess.mu.Unlock()
		return SessionInfo{}, ErrSessionExited
	}
	sess.cols = cols
	sess.rows = rows
	info := sess.infoLocked()
	sess.mu.Unlock()

	if err := sess.handle.Resize(cols, rows); err != nil {
		return SessionInfo{}, err
	}
	b.emitEvent("term/resized", map[string]any{
		"term_id": info.TermID,
		"cols":    info.Cols,
		"rows":    info.Rows,
	})
	return info, nil
}

// Signal delivers SIGINT/SIGTERM/SIGKILL/SIGHUP or Ctrl+D EOF to a running PTY.
func (b *Broker) Signal(termID, sig string) error {
	normalized, ok := ValidSignal(sig)
	if !ok {
		return errors.New("unsupported signal; expected SIGINT, SIGTERM, SIGKILL, SIGHUP, or EOF")
	}
	sess, err := b.get(termID)
	if err != nil {
		return err
	}
	sess.mu.Lock()
	if sess.status != "running" || sess.closing {
		sess.mu.Unlock()
		return ErrSessionExited
	}
	sess.mu.Unlock()
	if normalized == "EOF" {
		_, err = sess.handle.Write([]byte{0x04})
		return err
	}
	return sess.handle.Signal(normalized)
}

// Close terminates and removes a PTY session, freeing its slot cleanly.
func (b *Broker) Close(termID string) error {
	if !ValidID(termID) {
		return ErrSessionNotFound
	}
	b.mu.Lock()
	sess := b.sessions[termID]
	if sess != nil {
		delete(b.sessions, termID)
	}
	b.mu.Unlock()
	if sess == nil {
		return ErrSessionNotFound
	}

	b.terminateSession(sess)
	b.emitEvent("term/closed", map[string]any{"term_id": termID})
	return nil
}

// CloseAll terminates every PTY session during host shutdown or reload.
func (b *Broker) CloseAll() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	sessions := make([]*session, 0, len(b.sessions))
	for id, s := range b.sessions {
		sessions = append(sessions, s)
		delete(b.sessions, id)
	}
	b.mu.Unlock()

	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Add(1)
		go func(target *session) {
			defer wg.Done()
			b.terminateSession(target)
		}(s)
	}
	wg.Wait()
	b.createWG.Wait()
}

func terminateHandle(handle ptyHandle) {
	if handle == nil {
		return
	}
	waitDone := make(chan struct{})
	go func() {
		_, _ = handle.Wait()
		close(waitDone)
	}()
	_ = handle.Signal("SIGHUP")
	grace := time.NewTimer(150 * time.Millisecond)
	select {
	case <-waitDone:
		grace.Stop()
		_ = handle.Close()
	case <-grace.C:
		_ = handle.Signal("SIGKILL")
		_ = handle.Close()
		<-waitDone
	}
}

func (b *Broker) terminateSession(sess *session) {
	sess.mu.Lock()
	sess.closing = true
	stillRunning := sess.status == "running"
	sess.mu.Unlock()

	if stillRunning {
		_ = sess.handle.Signal("SIGHUP")
		grace := time.NewTimer(150 * time.Millisecond)
		select {
		case <-sess.exitDone:
			grace.Stop()
		case <-grace.C:
			_ = sess.handle.Signal("SIGKILL")
			_ = sess.handle.Close()
		}
	} else {
		_ = sess.handle.Close()
	}
	<-sess.exitDone
}

// ActiveInWorkspace reports whether any running PTY session has its cwd under dir.
func (b *Broker) ActiveInWorkspace(dir string) bool {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return false
	}
	target := filepath.Clean(trimmed)
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		target = resolved
	}
	b.mu.Lock()
	sessions := make([]*session, 0, len(b.sessions))
	for _, s := range b.sessions {
		sessions = append(sessions, s)
	}
	b.mu.Unlock()

	for _, s := range sessions {
		s.mu.Lock()
		running := s.status == "running" && !s.closing
		cwd := s.cwd
		s.mu.Unlock()
		if running && isSameOrSubpath(target, cwd) {
			return true
		}
	}
	return false
}

func isSameOrSubpath(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
