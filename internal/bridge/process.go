package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/diagnostic"
)

const maxUpstreamFrame = 16 * 1024 * 1024

var errUpstreamFrameTooLarge = errors.New("app-server frame exceeds 16 MiB limit; refresh state, do not replay uncertain commands")

// Process owns one app-server. A failed/timed-out exchange closes it rather than
// retrying an operation whose outcome may be unknown.
type cachedListEntry struct {
	method string
	params any
	raw    json.RawMessage
	at     time.Time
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
	var targets []struct {
		key    string
		method string
		params any
	}
	for k, entry := range p.listCache {
		if strings.HasPrefix(k, prefix) && !p.listRefreshing[k] {
			p.listRefreshing[k] = true
			targets = append(targets, struct {
				key    string
				method string
				params any
			}{k, entry.method, entry.params})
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
		if p.listCache == nil {
			p.listCache = make(map[string]cachedListEntry)
		}
		p.listCache[cacheKey] = cachedListEntry{
			method: method,
			params: params,
			raw:    append(json.RawMessage(nil), raw...),
			at:     time.Now(),
		}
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
		if !idle {
			_ = p.cmd.Process.Kill()
			_ = p.cmd.Wait()
			return
		}
		done := make(chan struct{})
		go func() { _ = p.cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			_ = p.cmd.Process.Kill()
			<-done
		}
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
				age := time.Since(entry.at)
				if age < ttl {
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
				if p.listCache == nil {
					p.listCache = make(map[string]cachedListEntry)
				}
				p.listCache[cacheKey] = cachedListEntry{
					method: method,
					params: params,
					raw:    append(json.RawMessage(nil), raw...),
					at:     time.Now(),
				}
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
	oversized := false
	for {
		chunk, prefix, err := reader.ReadLine()
		if err != nil {
			return nil, err
		}
		if oversized || len(line)+len(chunk) > maxUpstreamFrame {
			oversized = true
			line = nil
		} else {
			line = append(line, chunk...)
		}
		if !prefix {
			if oversized {
				return nil, errUpstreamFrameTooLarge
			}
			return line, nil
		}
	}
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
