package engineipc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultRingEntries = 4096
	defaultRingBytes   = 2 * MaxFrame
	maxHandshakeBytes  = 8192
	maxInputBuffer     = 16 * 1024 * 1024
	preemptWaitTimeout = 2 * time.Second
)

// persistentReader provides a continuous line-oriented io.Reader for the Engine
// bridge. Gateway disconnects leave it open and waiting; only Engine shutdown closes it.
type persistentReader struct {
	ctx    context.Context
	mu     sync.Mutex
	buf    []byte
	wake   chan struct{}
	closed bool
}

func newPersistentReader(ctx context.Context) *persistentReader {
	r := &persistentReader{
		ctx:  ctx,
		wake: make(chan struct{}),
	}
	go func() {
		<-ctx.Done()
		r.mu.Lock()
		r.closed = true
		close(r.wake)
		r.wake = make(chan struct{})
		r.mu.Unlock()
	}()
	return r
}

func (r *persistentReader) pushLine(line []byte) error {
	if len(line) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.ctx.Err() != nil {
		return errors.New("engine input closed")
	}
	need := len(line)
	if !bytes.HasSuffix(line, []byte{'\n'}) {
		need++
	}
	if len(r.buf)+need > maxInputBuffer {
		return errors.New("engine input buffer full")
	}
	r.buf = append(r.buf, line...)
	if !bytes.HasSuffix(line, []byte{'\n'}) {
		r.buf = append(r.buf, '\n')
	}
	close(r.wake)
	r.wake = make(chan struct{})
	return nil
}

func (r *persistentReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		r.mu.Lock()
		if len(r.buf) > 0 {
			n := copy(p, r.buf)
			if n == len(r.buf) {
				r.buf = r.buf[:0]
			} else {
				copy(r.buf, r.buf[n:])
				r.buf = r.buf[:len(r.buf)-n]
			}
			r.mu.Unlock()
			return n, nil
		}
		if r.closed || r.ctx.Err() != nil {
			r.mu.Unlock()
			return 0, io.EOF
		}
		wake := r.wake
		r.mu.Unlock()
		select {
		case <-wake:
		case <-r.ctx.Done():
			return 0, io.EOF
		}
	}
}

type ringWriter struct {
	mu         sync.Mutex
	lineBuf    bytes.Buffer
	entries    []Envelope
	seq        uint64
	ringBytes  int
	maxEntries int
	maxBytes   int
	wake       chan struct{}
}

func newRingWriter(maxEntries, maxBytes int) *ringWriter {
	return &ringWriter{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		wake:       make(chan struct{}),
	}
}

func (w *ringWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.lineBuf.Len()+len(p) > MaxFrame+65536 {
		w.lineBuf.Reset()
		return 0, errors.New("oversized engine output frame")
	}
	if _, err := w.lineBuf.Write(p); err != nil {
		return 0, err
	}
	for {
		raw := w.lineBuf.Bytes()
		idx := bytes.IndexByte(raw, '\n')
		if idx < 0 {
			break
		}
		line := bytes.TrimRight(raw[:idx], "\r")
		frameCopy := append([]byte(nil), line...)
		// Consume through '\n' before validating so one bad line cannot poison the buffer.
		rest := append([]byte(nil), raw[idx+1:]...)
		w.lineBuf.Reset()
		w.lineBuf.Write(rest)

		if len(frameCopy) == 0 || len(frameCopy) > MaxFrame || !json.Valid(frameCopy) {
			continue
		}
		w.seq++
		w.entries = append(w.entries, Envelope{Seq: w.seq, Frame: json.RawMessage(frameCopy)})
		w.ringBytes += len(frameCopy)
		for len(w.entries) > w.maxEntries || (len(w.entries) > 0 && w.ringBytes > w.maxBytes) {
			w.ringBytes -= len(w.entries[0].Frame)
			w.entries[0] = Envelope{}
			w.entries = w.entries[1:]
		}
		close(w.wake)
		w.wake = make(chan struct{})
	}
	return len(p), nil
}

func (w *ringWriter) currentSeq() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.seq
}

func (w *ringWriter) beginReplay(afterSeq uint64) (cursor uint64, truncated bool, current uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	current = w.seq
	if afterSeq == 0 {
		return current, false, current
	}
	if afterSeq > current {
		return current, true, current
	}
	if len(w.entries) == 0 {
		return current, current > afterSeq, current
	}
	oldest := w.entries[0].Seq
	if afterSeq+1 < oldest {
		return oldest - 1, true, current
	}
	return afterSeq, false, current
}

func (w *ringWriter) after(cursor uint64) ([]Envelope, <-chan struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []Envelope
	for _, entry := range w.entries {
		if entry.Seq > cursor {
			out = append(out, entry)
		}
	}
	return out, w.wake
}

// Server multiplexes Gateway IPC connections over a loopback TCP socket without
// resetting the underlying persistent bridge stdio stream across Gateway restarts.
type Server struct {
	ctx      context.Context
	stop     context.CancelFunc
	token    string
	endpoint Endpoint

	input  *persistentReader
	output *ringWriter

	attachMu sync.Mutex
	mu       sync.Mutex
	active   struct {
		attached bool
		seq      uint64
		cancel   context.CancelFunc
		done     chan struct{}
	}
	gatewayPort atomic.Int32
	stopping    atomic.Bool
	workers     sync.WaitGroup
}

// NewServer constructs an authenticated Engine IPC server bound to ctx.
func NewServer(ctx context.Context, token string, ep Endpoint, stop context.CancelFunc) *Server {
	return &Server{
		ctx:      ctx,
		stop:     stop,
		token:    token,
		endpoint: ep,
		input:    newPersistentReader(ctx),
		output:   newRingWriter(defaultRingEntries, defaultRingBytes),
	}
}

// Input returns the virtual stdin stream for the Engine bridge. It never hits EOF on Gateway swaps.
func (s *Server) Input() io.Reader { return s.input }

// Output returns the virtual stdout stream for the Engine bridge, buffered in the replay ring.
func (s *Server) Output() io.Writer { return s.output }

// GatewayPort returns the loopback port reported by the currently attached Gateway, or 0 if detached.
func (s *Server) GatewayPort() int { return int(s.gatewayPort.Load()) }

// MarkStopping marks the Engine IPC server as shutting down so Status probes report
// Stopping=true and new Gateway attachments are rejected while teardown completes.
func (s *Server) MarkStopping() { s.stopping.Store(true) }

// Serve accepts connections on listener until listener closes or Engine context finishes.
func (s *Server) Serve(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		s.workers.Add(1)
		go func(c net.Conn) {
			defer s.workers.Done()
			s.Handle(c)
		}(conn)
	}
}

// Wait waits for all active connection handler goroutines to exit after listener close / shutdown.
func (s *Server) Wait() { s.workers.Wait() }

// Handle processes a single Gateway attachment or Status/Shutdown control connection.
func (s *Server) Handle(conn net.Conn) {
	defer conn.Close()
	connCtx, connCancel := context.WithCancel(s.ctx)
	defer connCancel()

	doneClose := make(chan struct{})
	defer close(doneClose)
	go func() {
		select {
		case <-connCtx.Done():
			_ = conn.Close()
		case <-doneClose:
		}
	}()

	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 4096), MaxRequestFrame+4096)

	send := func(v any) error {
		_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return json.NewEncoder(conn).Encode(v)
	}
	reject := func(msg string) { _ = send(Ready{Error: msg}) }

	if !scanner.Scan() || len(scanner.Bytes()) > maxHandshakeBytes {
		return
	}
	var hello Hello
	if json.Unmarshal(scanner.Bytes(), &hello) != nil ||
		subtle.ConstantTimeCompare([]byte(hello.Token), []byte(s.token)) != 1 {
		reject("authentication failed")
		return
	}
	if hello.Status && hello.Shutdown {
		reject("choose only one control action")
		return
	}
	if hello.GatewayPort < 0 || hello.GatewayPort > 65535 {
		reject("invalid gateway port")
		return
	}
	if hello.Status {
		stopping := s.stopping.Load()
		s.mu.Lock()
		attached := s.active.attached
		s.mu.Unlock()
		_ = send(Ready{
			Ready:           !stopping,
			Stopping:        stopping,
			EngineID:        s.endpoint.EngineID,
			PID:             s.endpoint.PID,
			Version:         s.endpoint.Version,
			NativeSocket:    s.endpoint.NativeSocket,
			CurrentSeq:      s.output.currentSeq(),
			GatewayAttached: attached,
		})
		return
	}
	if hello.Shutdown {
		s.stopping.Store(true)
		_ = send(Ready{
			Stopping:   true,
			EngineID:   s.endpoint.EngineID,
			PID:        s.endpoint.PID,
			Version:    s.endpoint.Version,
			CurrentSeq: s.output.currentSeq(),
		})
		if s.stop != nil {
			s.stop()
		}
		return
	}

	s.attachMu.Lock()
	if s.stopping.Load() || connCtx.Err() != nil {
		s.attachMu.Unlock()
		reject("engine is stopping")
		return
	}
	s.mu.Lock()
	var prevCancel context.CancelFunc
	var prevDone chan struct{}
	if s.active.attached {
		prevCancel, prevDone = s.active.cancel, s.active.done
	}
	s.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
		timer := time.NewTimer(preemptWaitTimeout)
		select {
		case <-prevDone:
		case <-timer.C:
		case <-connCtx.Done():
		}
		timer.Stop()
	}
	s.mu.Lock()
	if s.stopping.Load() || connCtx.Err() != nil {
		s.mu.Unlock()
		s.attachMu.Unlock()
		reject("engine is stopping")
		return
	}
	if s.active.attached {
		s.mu.Unlock()
		s.attachMu.Unlock()
		reject("another gateway transition is still stopping")
		return
	}
	s.active.seq++
	mySeq := s.active.seq
	myDone := make(chan struct{})
	s.active.attached = true
	s.active.cancel = connCancel
	s.active.done = myDone
	s.gatewayPort.Store(int32(hello.GatewayPort))
	s.mu.Unlock()
	s.attachMu.Unlock()

	readerStarted := false
	readerDone := make(chan struct{})
	defer func() {
		connCancel()
		if readerStarted {
			<-readerDone
		}
		s.mu.Lock()
		if s.active.seq == mySeq {
			s.active.attached = false
			s.active.cancel = nil
			s.active.done = nil
			s.gatewayPort.Store(0)
		}
		s.mu.Unlock()
		close(myDone)
	}()

	cursor, truncated, currentSeq := s.output.beginReplay(hello.AfterSeq)
	if err := send(Ready{
		Ready:           true,
		EngineID:        s.endpoint.EngineID,
		PID:             s.endpoint.PID,
		Version:         s.endpoint.Version,
		NativeSocket:    s.endpoint.NativeSocket,
		CurrentSeq:      currentSeq,
		ReplayCursor:    cursor,
		ReplayTruncated: truncated,
		GatewayAttached: true,
	}); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})

	readerStarted = true
	go func() {
		defer close(readerDone)
		defer connCancel()
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			if len(line) > MaxRequestFrame || !json.Valid(line) {
				return
			}
			if s.input.pushLine(line) != nil {
				return
			}
		}
	}()

	for {
		envelopes, wake := s.output.after(cursor)
		for _, env := range envelopes {
			_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
			err := json.NewEncoder(conn).Encode(env)
			_ = conn.SetWriteDeadline(time.Time{})
			if err != nil {
				return
			}
			cursor = env.Seq
		}
		select {
		case <-connCtx.Done():
			return
		case <-readerDone:
			return
		case <-wake:
		}
	}
}
