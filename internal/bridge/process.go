package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/warmdev/modex/internal/diagnostic"
	"github.com/warmdev/modex/internal/procgroup"
)

const (
	maxUpstreamFrame           = 16 * 1024 * 1024
	maxRawUpstreamFrame        = 128 * 1024 * 1024
	maxCompactedFieldBytes     = 256 * 1024
	maxListCacheEntries        = 24
	maxBackgroundListRefreshes = 2
)

var errUpstreamFrameTooLarge = errors.New("app-server frame exceeds 16 MiB limit; refresh state, do not replay uncertain commands")

func isFrameTooLargeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errUpstreamFrameTooLarge) {
		return true
	}
	msg := err.Error()
	return containsASCIIFold(msg, "exceeds 16 mib limit") ||
		containsASCIIFold(msg, "frame exceeds") ||
		containsASCIIFold(msg, "response_too_large")
}

func containsASCIIFold(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	if len(s) < len(sub) {
		return false
	}
	for i := 0; i <= len(s)-len(sub); i++ {
		match := true
		for j := 0; j < len(sub); j++ {
			a, b := s[i+j], sub[j]
			if a >= 'A' && a <= 'Z' {
				a += 'a' - 'A'
			}
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if a != b {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// Process owns one app-server. A failed/timed-out exchange closes it rather than
// retrying an operation whose outcome may be unknown.
type cachedListEntry struct {
	method   string
	params   any
	raw      json.RawMessage
	at       time.Time
	lastUsed time.Time
}

type listFlight struct {
	done chan struct{}
	raw  json.RawMessage
	err  error
}

type Process struct {
	cmd            *exec.Cmd
	stdin          io.WriteCloser
	reader         *bufio.Reader
	jsonRPC        bool
	mu             sync.Mutex
	writeMu        sync.Mutex
	once           sync.Once
	closed         bool
	id             int
	onNotification func(string, json.RawMessage)
	onRequest      func(json.RawMessage, string, json.RawMessage)
	pending        map[int]chan processResponse
	listCacheTTL   time.Duration
	listCacheMu    sync.Mutex
	listCache      map[string]cachedListEntry
	listInFlight   map[string]*listFlight
	listRefreshing map[string]bool
	listEpoch      uint64
}

func (p *Process) SetListCacheTTL(ttl time.Duration) {
	p.listCacheMu.Lock()
	p.listCacheTTL = ttl
	p.listCacheMu.Unlock()
}

func (p *Process) invalidateListCachePrefix(prefix string) {
	p.listCacheMu.Lock()
	p.listEpoch++
	for k := range p.listCache {
		if strings.HasPrefix(k, prefix) {
			delete(p.listCache, k)
		}
	}
	p.listCacheMu.Unlock()
}

func (p *Process) putListCacheLocked(cacheKey string, entry cachedListEntry) {
	if p.listCache == nil {
		p.listCache = make(map[string]cachedListEntry)
	}
	if entry.lastUsed.IsZero() {
		entry.lastUsed = entry.at
	}
	p.listCache[cacheKey] = entry
	if len(p.listCache) <= maxListCacheEntries {
		return
	}
	now := time.Now()
	if p.listCacheTTL > 0 {
		for k, e := range p.listCache {
			if k != cacheKey && now.Sub(e.at) >= p.listCacheTTL {
				delete(p.listCache, k)
			}
		}
	}
	for len(p.listCache) > maxListCacheEntries {
		var oldestKey string
		var oldestEntry cachedListEntry
		for k, e := range p.listCache {
			if k == cacheKey {
				continue
			}
			if oldestKey == "" ||
				e.lastUsed.Before(oldestEntry.lastUsed) ||
				(e.lastUsed.Equal(oldestEntry.lastUsed) && e.at.Before(oldestEntry.at)) {
				oldestKey = k
				oldestEntry = e
			}
		}
		if oldestKey == "" {
			break
		}
		delete(p.listCache, oldestKey)
	}
}

func (p *Process) refreshCachedListPrefix(prefix string) {
	p.listCacheMu.Lock()
	ttl := p.listCacheTTL
	if ttl <= 0 || len(p.listCache) == 0 {
		p.listCacheMu.Unlock()
		return
	}
	if p.listRefreshing == nil {
		p.listRefreshing = make(map[string]bool)
	}
	type candidate struct {
		key      string
		method   string
		params   any
		at       time.Time
		lastUsed time.Time
	}
	var matching []candidate
	for k, entry := range p.listCache {
		if strings.HasPrefix(k, prefix) {
			matching = append(matching, candidate{
				key:      k,
				method:   entry.method,
				params:   entry.params,
				at:       entry.at,
				lastUsed: entry.lastUsed,
			})
		}
	}
	sort.Slice(matching, func(i, j int) bool {
		if !matching[i].lastUsed.Equal(matching[j].lastUsed) {
			return matching[i].lastUsed.After(matching[j].lastUsed)
		}
		if !matching[i].at.Equal(matching[j].at) {
			return matching[i].at.After(matching[j].at)
		}
		return matching[i].key < matching[j].key
	})
	var targets []candidate
	for i, c := range matching {
		if i < maxBackgroundListRefreshes {
			if !p.listRefreshing[c.key] {
				p.listRefreshing[c.key] = true
				targets = append(targets, c)
			}
		} else {
			delete(p.listCache, c.key)
		}
	}
	p.listCacheMu.Unlock()
	for _, target := range targets {
		go p.runBackgroundListRefresh(target.key, target.method, target.params)
	}
}

func (p *Process) runBackgroundListRefresh(cacheKey, method string, params any) {
	defer func() {
		p.listCacheMu.Lock()
		delete(p.listRefreshing, cacheKey)
		p.listCacheMu.Unlock()
	}()
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p.listCacheMu.Lock()
	startEpoch := p.listEpoch
	p.listCacheMu.Unlock()
	raw, err := p.callUpstream(ctx, method, params, nil, true, nil)
	if err != nil {
		return
	}
	p.listCacheMu.Lock()
	if p.listCacheTTL > 0 && p.listEpoch == startEpoch {
		now := time.Now()
		p.putListCacheLocked(cacheKey, cachedListEntry{
			method:   method,
			params:   params,
			raw:      append(json.RawMessage(nil), raw...),
			at:       now,
			lastUsed: now,
		})
	}
	p.listCacheMu.Unlock()
}

// WarmListCache pre-populates the default project and thread list caches asynchronously.
func (p *Process) WarmListCache(ctx context.Context) {
	go func() {
		warmCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		_, _ = p.CallPersistent(warmCtx, "project/list", map[string]any{"limit": 100})
		_, _ = p.CallPersistent(warmCtx, "thread/list", map[string]any{
			"archived":       false,
			"limit":          100,
			"modelProviders": []string{},
			"sourceKinds":    []string{"cli", "vscode", "appServer"},
			"sortKey":        "updated_at",
		})
	}()
}

func (p *Process) listCacheKey(method string, params any) (string, bool) {
	if method != "thread/list" && method != "project/list" {
		return "", false
	}
	b, err := json.Marshal(params)
	if err != nil {
		return "", false
	}
	return method + ":" + string(b), true
}

type processResponse struct {
	raw json.RawMessage
	err error
}

func (p *Process) SetNotificationHandler(handler func(string, json.RawMessage)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onNotification = handler
}

func (p *Process) SetRequestHandler(handler func(json.RawMessage, string, json.RawMessage)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onRequest = handler
}

func (p *Process) Respond(ctx context.Context, id, result json.RawMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.writeMessage(map[string]any{"id": id, "result": result})
}

func (p *Process) RespondError(ctx context.Context, id, rpcError json.RawMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.writeMessage(map[string]any{"id": id, "error": rpcError})
}

func (p *Process) Reject(id json.RawMessage) error {
	return p.writeMessage(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "unsupported or invalid Modex decision request"}})
}

func StartProcess(ctx context.Context, binary string, args []string, cwd string, env []string) (*Process, error) {
	return startProcess(ctx, binary, args, cwd, env, false)
}

func StartJSONRPCProcess(ctx context.Context, binary string, args []string, cwd string, env []string) (*Process, error) {
	return startProcess(ctx, binary, args, cwd, env, true)
}

func startProcess(ctx context.Context, binary string, args []string, cwd string, env []string, jsonRPC bool) (*Process, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.Stderr = io.Discard
	procgroup.Configure(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, errors.New("cannot create Codex input pipe")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, errors.New("cannot create Codex output pipe")
	}
	if err = cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, errors.New("cannot start Codex executable")
	}
	p := &Process{cmd: cmd, stdin: stdin, reader: bufio.NewReader(stdout), jsonRPC: jsonRPC, pending: map[int]chan processResponse{}}
	go p.readLoop()
	return p, nil
}

// Fork starts an independent app-server with the exact same executable, workspace and environment.
func (p *Process) Fork(ctx context.Context) (*Process, error) {
	return startProcess(ctx, p.cmd.Path, p.cmd.Args[1:], p.cmd.Dir, p.cmd.Environ(), p.jsonRPC)
}

func (p *Process) Close() { p.close(false) }

// CloseIdle lets Codex flush persisted history and stop its tools before reaping it.
func (p *Process) CloseIdle() { p.close(true) }

func (p *Process) close(idle bool) {
	p.once.Do(func() {
		p.mu.Lock()
		p.closed = true
		for id, ch := range p.pending {
			delete(p.pending, id)
			ch <- processResponse{err: errors.New("Codex connection closed")}
		}
		p.mu.Unlock()
		_ = p.stdin.Close()
		pgid := procgroup.PGID(p.cmd)
		if !idle {
			if pgid > 0 {
				_ = procgroup.Signal(pgid, syscall.SIGTERM)
			} else {
				_ = p.cmd.Process.Kill()
			}
			done := make(chan struct{})
			go func() { _ = p.cmd.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(250 * time.Millisecond):
				if pgid > 0 {
					_ = procgroup.Kill(pgid)
				} else {
					_ = p.cmd.Process.Kill()
				}
				<-done
			}
			procgroup.TerminateRemaining(pgid, 150*time.Millisecond)
			return
		}
		done := make(chan struct{})
		go func() { _ = p.cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			if pgid > 0 {
				_ = procgroup.Signal(pgid, syscall.SIGTERM)
				select {
				case <-done:
				case <-time.After(500 * time.Millisecond):
					_ = procgroup.Kill(pgid)
					<-done
				}
			} else {
				_ = p.cmd.Process.Kill()
				<-done
			}
		}
		procgroup.TerminateRemaining(pgid, 150*time.Millisecond)
	})
}

func (p *Process) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return p.CallEvents(ctx, method, params, nil)
}

func (p *Process) CallEvents(ctx context.Context, method string, params any, onNotification func(string, json.RawMessage)) (json.RawMessage, error) {
	return p.callEvents(ctx, method, params, onNotification, false, nil)
}

// CallWithSent signals when a caller can send a follow-up notification.
func (p *Process) CallWithSent(ctx context.Context, method string, params any, sent func()) (json.RawMessage, error) {
	return p.callEvents(ctx, method, params, nil, false, sent)
}

// CallPersistent leaves the supervisor-owned backend alive after an uncertain reply.
// Callers must refresh state, never automatically replay the request.
func (p *Process) CallPersistent(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return p.callEvents(ctx, method, params, nil, true, nil)
}

func (p *Process) callEvents(ctx context.Context, method string, params any, onNotification func(string, json.RawMessage), persistent bool, sent func()) (json.RawMessage, error) {
	switch method {
	case "thread/start", "thread/fork", "thread/archive", "thread/unarchive", "thread/delete", "thread/name/set":
		p.invalidateListCachePrefix("thread/list:")
	case "project/create":
		p.invalidateListCachePrefix("project/list:")
	case "project/delete":
		p.invalidateListCachePrefix("project/list:")
		p.invalidateListCachePrefix("thread/list:")
	case "turn/start":
		defer p.refreshCachedListPrefix("thread/list:")
	}
	cacheKey, cacheable := p.listCacheKey(method, params)
	if cacheable && sent == nil && onNotification == nil {
		p.listCacheMu.Lock()
		ttl := p.listCacheTTL
		if ttl > 0 {
			if entry, ok := p.listCache[cacheKey]; ok {
				now := time.Now()
				age := now.Sub(entry.at)
				if age < ttl {
					entry.lastUsed = now
					p.listCache[cacheKey] = entry
					copied := append(json.RawMessage(nil), entry.raw...)
					if age >= ttl/2 {
						if p.listRefreshing == nil {
							p.listRefreshing = make(map[string]bool)
						}
						if !p.listRefreshing[cacheKey] {
							p.listRefreshing[cacheKey] = true
							go p.runBackgroundListRefresh(cacheKey, method, params)
						}
					}
					p.listCacheMu.Unlock()
					return copied, nil
				}
			}
			if flight := p.listInFlight[cacheKey]; flight != nil {
				p.listCacheMu.Unlock()
				select {
				case <-flight.done:
					if flight.err != nil {
						return nil, flight.err
					}
					return append(json.RawMessage(nil), flight.raw...), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			flight := &listFlight{done: make(chan struct{})}
			if p.listInFlight == nil {
				p.listInFlight = make(map[string]*listFlight)
			}
			p.listInFlight[cacheKey] = flight
			startEpoch := p.listEpoch
			p.listCacheMu.Unlock()

			raw, err := p.callUpstream(ctx, method, params, nil, persistent, nil)
			p.listCacheMu.Lock()
			flight.raw = append(json.RawMessage(nil), raw...)
			flight.err = err
			delete(p.listInFlight, cacheKey)
			if err == nil && p.listCacheTTL > 0 && p.listEpoch == startEpoch {
				now := time.Now()
				p.putListCacheLocked(cacheKey, cachedListEntry{
					method:   method,
					params:   params,
					raw:      append(json.RawMessage(nil), raw...),
					at:       now,
					lastUsed: now,
				})
			}
			close(flight.done)
			p.listCacheMu.Unlock()
			return raw, err
		}
		p.listCacheMu.Unlock()
	}
	return p.callUpstream(ctx, method, params, onNotification, persistent, sent)
}

func (p *Process) callUpstream(ctx context.Context, method string, params any, onNotification func(string, json.RawMessage), persistent bool, sent func()) (json.RawMessage, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errors.New("Codex connection closed")
	}
	p.id++
	id := p.id
	done := make(chan processResponse, 1)
	p.pending[id] = done
	if onNotification != nil {
		p.onNotification = onNotification
	}
	p.mu.Unlock()
	err := p.writeMessage(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		p.removePending(id)
		p.Close()
		return nil, errors.New("cannot write Codex request")
	}
	if sent != nil {
		sent()
	}
	select {
	case result := <-done:
		p.removePending(id)
		if result.err == nil && method == "thread/list" {
			result.raw = p.desktopMembership(result.raw)
		}
		return result.raw, result.err
	case <-ctx.Done():
		p.removePending(id)
		if persistent {
			return nil, errors.New("Codex reply timed out or canceled; backend retained; refresh state before retrying")
		}
		p.Close()
		return nil, errors.New("Codex request timed out or canceled; connection closed")
	}
}

func (p *Process) Notify(method string, params any) error {
	message := map[string]any{"method": method}
	if params != nil {
		message["params"] = params
	}
	return p.writeMessage(message)
}

func (p *Process) writeMessage(message map[string]any) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if p.jsonRPC {
		message["jsonrpc"] = "2.0"
	}
	return json.NewEncoder(p.stdin).Encode(message)
}

func (p *Process) removePending(id int) {
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
}

func (p *Process) readLoop() {
	defer p.Close()
	for {
		line, err := readFrame(p.reader)
		if errors.Is(err, errUpstreamFrameTooLarge) {
			// The frame was drained. Fail uncertain calls without killing other turns.
			p.mu.Lock()
			for id, ch := range p.pending {
				delete(p.pending, id)
				ch <- processResponse{err: err}
			}
			p.mu.Unlock()
			continue
		}
		if err != nil {
			p.mu.Lock()
			if !p.closed {
				p.closed = true
				for id, ch := range p.pending {
					delete(p.pending, id)
					ch <- processResponse{err: errors.New("Codex connection closed")}
				}
			}
			p.mu.Unlock()
			return
		}
		var message struct {
			Version string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
			Result  json.RawMessage `json:"result"`
			Error   json.RawMessage `json:"error"`
		}
		if json.Unmarshal(line, &message) != nil || (p.jsonRPC && message.Version != "2.0") {
			p.failPending(errors.New("invalid app-server JSON"))
			return
		}
		if len(message.ID) == 0 || string(message.ID) == "null" {
			p.mu.Lock()
			handler := p.onNotification
			p.mu.Unlock()
			if message.Method != "" && handler != nil {
				handler(message.Method, message.Params)
			}
			continue
		}
		if message.Method != "" {
			p.mu.Lock()
			handler := p.onRequest
			p.mu.Unlock()
			if handler == nil {
				p.failPending(errors.New("unsupported Codex server request"))
				return
			}
			handler(message.ID, message.Method, message.Params)
			continue
		}
		var id int
		if json.Unmarshal(message.ID, &id) != nil {
			p.failPending(errors.New("invalid Codex response ID"))
			return
		}
		p.mu.Lock()
		ch := p.pending[id]
		delete(p.pending, id)
		p.mu.Unlock()
		if ch == nil {
			continue
		}
		if len(message.Error) > 0 && string(message.Error) != "null" {
			ch <- processResponse{err: diagnostic.NewRPCError(message.Error)}
			continue
		}
		if len(message.Result) == 0 {
			ch <- processResponse{err: errors.New("app-server response has no result")}
			continue
		}
		ch <- processResponse{raw: message.Result}
	}
}

func (p *Process) failPending(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for id, ch := range p.pending {
		delete(p.pending, id)
		ch <- processResponse{err: err}
	}
}

func readFrame(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	var compactor *oversizedFrameCompactor
	rawLen := 0
	oversized := false
	for {
		chunk, prefix, err := reader.ReadLine()
		if err != nil {
			return nil, err
		}
		if !oversized {
			if compactor != nil {
				rawLen += len(chunk)
				if rawLen > maxRawUpstreamFrame || !compactor.feed(chunk) {
					oversized = true
					compactor = nil
				}
			} else if len(line)+len(chunk) > maxUpstreamFrame {
				rawLen = len(line) + len(chunk)
				if rawLen > maxRawUpstreamFrame {
					oversized = true
					line = nil
				} else {
					compactor = newOversizedFrameCompactor(maxCompactedFieldBytes, maxUpstreamFrame)
					if !compactor.feed(line) || !compactor.feed(chunk) {
						oversized = true
						compactor = nil
					}
					line = nil
				}
			} else {
				line = append(line, chunk...)
			}
		}
		if !prefix {
			if oversized {
				return nil, errUpstreamFrameTooLarge
			}
			if compactor != nil {
				out, ok := compactor.finish()
				if !ok {
					return nil, errUpstreamFrameTooLarge
				}
				return out, nil
			}
			return line, nil
		}
	}
}

const (
	jsonObjKeyOrEnd uint8 = iota
	jsonObjKeyOnly
	jsonObjColon
	jsonObjValue
	jsonObjCommaOrEnd
	jsonArrValOrEnd
	jsonArrValOnly
	jsonArrCommaOrEnd
)

type jsonFrame struct {
	isArray bool
	state   uint8
}

// oversizedFrameCompactor streams an oversized JSON object line and truncates
// nested string values at container depth >= 3 past maxField bytes on clean
// UTF-8 and escape boundaries so ignored huge payloads fit within maxOut.
type oversizedFrameCompactor struct {
	maxField   int
	maxOut     int
	out        []byte
	stack      []jsonFrame
	started    bool
	rootDone   bool
	inStr      bool
	strIsKey   bool
	strCompact bool
	strSkip    bool
	strEsc     uint8 // 0=none, 1=saw \, 2..5=saw \u + hex digits
	strUTF8Rem uint8 // remaining UTF-8 continuation bytes in current rune
	strStart   int
	strSafe    int
	inPrim     bool
}

func newOversizedFrameCompactor(maxField, maxOut int) *oversizedFrameCompactor {
	return &oversizedFrameCompactor{
		maxField: maxField,
		maxOut:   maxOut,
		out:      make([]byte, 0, maxOut/4),
		stack:    make([]jsonFrame, 0, 16),
	}
}

func (c *oversizedFrameCompactor) feed(chunk []byte) bool {
	for i := 0; i < len(chunk); {
		if c.inStr {
			if c.strSkip {
				if c.strEsc == 0 {
					for i < len(chunk) {
						b := chunk[i]
						if b == '\\' || b == '"' || b < 0x20 {
							break
						}
						i++
					}
					if i >= len(chunk) {
						break
					}
				}
				b := chunk[i]
				i++
				if c.strEsc != 0 {
					if !c.stepEscape(b) {
						return false
					}
					continue
				}
				if b == '\\' {
					c.strEsc = 1
					continue
				}
				if b == '"' {
					if !c.appendByte('"') {
						return false
					}
					c.endString()
					continue
				}
				return false
			}
			if c.strEsc == 0 {
				start := i
				for i < len(chunk) {
					b := chunk[i]
					if b < 0x20 || b >= 0x80 || b == '\\' || b == '"' {
						break
					}
					i++
				}
				if i > start {
					run := chunk[start:i]
					avail := c.maxOut - len(c.out)
					if !c.strCompact {
						if len(run) > avail {
							return false
						}
						c.out = append(c.out, run...)
						c.strUTF8Rem = 0
						c.strSafe = len(c.out)
					} else {
						room := c.maxField - (len(c.out) - c.strStart)
						if room <= 0 {
							c.out = c.out[:c.strSafe]
							c.strUTF8Rem = 0
							c.strSkip = true
						} else if len(run) <= room {
							if len(run) > avail {
								return false
							}
							c.out = append(c.out, run...)
							c.strUTF8Rem = 0
							c.strSafe = len(c.out)
						} else {
							if room > avail {
								return false
							}
							c.out = append(c.out, run[:room]...)
							c.strUTF8Rem = 0
							c.strSafe = len(c.out)
							c.strSkip = true
						}
					}
					if i >= len(chunk) {
						break
					}
					if c.strSkip {
						continue
					}
				}
			}
			b := chunk[i]
			i++
			if !c.feedStringByte(b) {
				return false
			}
			continue
		}

		b := chunk[i]
		if c.inPrim {
			if isJSONDelimiter(b) {
				c.inPrim = false
				c.finishValue()
				continue
			}
			if !isJSONPrimByte(b) || !c.appendByte(b) {
				return false
			}
			i++
			continue
		}

		i++
		if isJSONWhitespace(b) {
			if c.started && !c.rootDone && !c.appendByte(b) {
				return false
			}
			continue
		}
		if !c.started {
			if b != '{' || !c.appendByte('{') {
				return false
			}
			c.started = true
			c.stack = append(c.stack, jsonFrame{isArray: false, state: jsonObjKeyOrEnd})
			continue
		}
		if c.rootDone || len(c.stack) == 0 {
			return false
		}
		top := &c.stack[len(c.stack)-1]
		if !top.isArray {
			switch top.state {
			case jsonObjKeyOrEnd:
				if b == '}' {
					if !c.appendByte('}') {
						return false
					}
					c.stack = c.stack[:len(c.stack)-1]
					c.finishValue()
				} else if b == '"' {
					if !c.startString(true) {
						return false
					}
				} else {
					return false
				}
			case jsonObjKeyOnly:
				if b != '"' || !c.startString(true) {
					return false
				}
			case jsonObjColon:
				if b != ':' || !c.appendByte(':') {
					return false
				}
				top.state = jsonObjValue
			case jsonObjValue:
				if !c.startValue(b) {
					return false
				}
			case jsonObjCommaOrEnd:
				if b == ',' {
					if !c.appendByte(',') {
						return false
					}
					top.state = jsonObjKeyOnly
				} else if b == '}' {
					if !c.appendByte('}') {
						return false
					}
					c.stack = c.stack[:len(c.stack)-1]
					c.finishValue()
				} else {
					return false
				}
			}
		} else {
			switch top.state {
			case jsonArrValOrEnd:
				if b == ']' {
					if !c.appendByte(']') {
						return false
					}
					c.stack = c.stack[:len(c.stack)-1]
					c.finishValue()
				} else if !c.startValue(b) {
					return false
				}
			case jsonArrValOnly:
				if !c.startValue(b) {
					return false
				}
			case jsonArrCommaOrEnd:
				if b == ',' {
					if !c.appendByte(',') {
						return false
					}
					top.state = jsonArrValOnly
				} else if b == ']' {
					if !c.appendByte(']') {
						return false
					}
					c.stack = c.stack[:len(c.stack)-1]
					c.finishValue()
				} else {
					return false
				}
			}
		}
	}
	return true
}

func (c *oversizedFrameCompactor) finish() ([]byte, bool) {
	if !c.started || !c.rootDone || c.inStr || c.inPrim || len(c.stack) != 0 || len(c.out) > c.maxOut {
		return nil, false
	}
	return c.out, true
}

func (c *oversizedFrameCompactor) appendByte(b byte) bool {
	if len(c.out) >= c.maxOut {
		return false
	}
	c.out = append(c.out, b)
	return true
}

func (c *oversizedFrameCompactor) startString(isKey bool) bool {
	if !c.appendByte('"') {
		return false
	}
	c.inStr = true
	c.strIsKey = isKey
	c.strCompact = !isKey && len(c.stack) >= 3
	c.strSkip = false
	c.strEsc = 0
	c.strUTF8Rem = 0
	c.strStart = len(c.out)
	c.strSafe = len(c.out)
	return true
}

func (c *oversizedFrameCompactor) endString() {
	c.inStr = false
	c.strSkip = false
	c.strEsc = 0
	c.strUTF8Rem = 0
	if c.strIsKey {
		if len(c.stack) > 0 && !c.stack[len(c.stack)-1].isArray {
			c.stack[len(c.stack)-1].state = jsonObjColon
		}
		return
	}
	c.finishValue()
}

func (c *oversizedFrameCompactor) startValue(b byte) bool {
	switch b {
	case '"':
		return c.startString(false)
	case '{':
		if len(c.stack) >= 4096 || !c.appendByte('{') {
			return false
		}
		c.stack = append(c.stack, jsonFrame{isArray: false, state: jsonObjKeyOrEnd})
		return true
	case '[':
		if len(c.stack) >= 4096 || !c.appendByte('[') {
			return false
		}
		c.stack = append(c.stack, jsonFrame{isArray: true, state: jsonArrValOrEnd})
		return true
	case 't', 'f', 'n', '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		if !c.appendByte(b) {
			return false
		}
		c.inPrim = true
		return true
	default:
		return false
	}
}

func (c *oversizedFrameCompactor) finishValue() {
	if len(c.stack) == 0 {
		c.rootDone = true
		return
	}
	top := &c.stack[len(c.stack)-1]
	if top.isArray {
		top.state = jsonArrCommaOrEnd
	} else {
		top.state = jsonObjCommaOrEnd
	}
}

func (c *oversizedFrameCompactor) feedStringByte(b byte) bool {
	if c.strEsc != 0 {
		if !c.stepEscape(b) {
			return false
		}
		if !c.appendByte(b) {
			return false
		}
		if c.strCompact && len(c.out)-c.strStart > c.maxField {
			c.out = c.out[:c.strSafe]
			c.strSkip = true
			return true
		}
		if c.strEsc == 0 {
			c.strSafe = len(c.out)
		}
		return true
	}
	if b == '\\' {
		c.strUTF8Rem = 0
		if c.strCompact && len(c.out)-c.strStart >= c.maxField {
			c.out = c.out[:c.strSafe]
			c.strSkip = true
			c.strEsc = 1
			return true
		}
		c.strSafe = len(c.out)
		if !c.appendByte('\\') {
			return false
		}
		c.strEsc = 1
		return true
	}
	if b == '"' {
		if !c.appendByte('"') {
			return false
		}
		c.endString()
		return true
	}
	if b < 0x20 {
		return false
	}
	if b < 0x80 {
		c.strUTF8Rem = 0
		if !c.appendByte(b) {
			return false
		}
		if c.strCompact && len(c.out)-c.strStart > c.maxField {
			c.out = c.out[:c.strSafe]
			c.strSkip = true
			return true
		}
		c.strSafe = len(c.out)
		return true
	}
	if (b & 0xC0) != 0x80 {
		if c.strUTF8Rem == 0 {
			c.strSafe = len(c.out)
		}
		if c.strCompact && len(c.out)-c.strStart >= c.maxField {
			c.out = c.out[:c.strSafe]
			c.strSkip = true
			return true
		}
		switch {
		case b >= 0xC2 && b <= 0xDF:
			c.strUTF8Rem = 1
		case b >= 0xE0 && b <= 0xEF:
			c.strUTF8Rem = 2
		case b >= 0xF0 && b <= 0xF4:
			c.strUTF8Rem = 3
		default:
			c.strUTF8Rem = 0
		}
		if !c.appendByte(b) {
			return false
		}
		if c.strCompact && len(c.out)-c.strStart > c.maxField {
			c.out = c.out[:c.strSafe]
			c.strSkip = true
		}
		return true
	}
	// UTF-8 continuation byte (10xxxxxx).
	if !c.appendByte(b) {
		return false
	}
	if c.strUTF8Rem > 0 {
		c.strUTF8Rem--
	}
	if c.strCompact && len(c.out)-c.strStart > c.maxField {
		c.out = c.out[:c.strSafe]
		c.strSkip = true
		c.strUTF8Rem = 0
		return true
	}
	if c.strUTF8Rem == 0 {
		c.strSafe = len(c.out)
	}
	return true
}

func (c *oversizedFrameCompactor) stepEscape(b byte) bool {
	if c.strEsc == 1 {
		switch b {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			c.strEsc = 0
			return true
		case 'u':
			c.strEsc = 2
			return true
		default:
			return false
		}
	}
	if !isJSONHexDigit(b) {
		return false
	}
	c.strEsc++
	if c.strEsc == 6 {
		c.strEsc = 0
	}
	return true
}

func isJSONHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func isJSONWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func isJSONDelimiter(b byte) bool {
	return isJSONWhitespace(b) || b == ',' || b == '}' || b == ']'
}

func isJSONPrimByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '-' || b == '+' || b == '.'
}

func (p *Process) Initialize(ctx context.Context) error {
	_, err := p.Call(ctx, "initialize", map[string]any{"clientInfo": map[string]string{"name": "modex_host", "version": "0.0.2"}, "capabilities": map[string]bool{"experimentalApi": true}})
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	return json.NewEncoder(p.stdin).Encode(map[string]string{"method": "initialized"})
}
