package supervisor

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/bridge"
)

const defaultHubHeartbeatInterval = 25 * time.Second

// HubDialOptions configures a multi-client Hub connection to a running supervisor.
type HubDialOptions struct {
	Cursor            uint64
	ClientID          string
	ClientKind        string
	CLI               bool
	Heartbeat         bool
	HeartbeatInterval time.Duration
	SSHConnection     string
	IgnoreEvents      bool
	EventBuffer       int
}

// HubReady captures the supervisor ready handshake returned to a Hub client.
type HubReady struct {
	Ready        bool     `json:"ready"`
	Hub          bool     `json:"hub"`
	Instance     string   `json:"instance"`
	Cursor       uint64   `json:"cursor"`
	Resynced     bool     `json:"resynced"`
	Clients      int      `json:"clients"`
	Backend      string   `json:"backend"`
	Capabilities []string `json:"capabilities"`
	Runtimes     []string `json:"runtimes"`
	Error        string   `json:"error,omitempty"`
}

// HubEvent represents a journaled event, initial snapshot, or ephemeral event received from the Hub.
type HubEvent struct {
	Seq       uint64
	Snapshot  bool
	Ephemeral bool
	Event     string
	Params    json.RawMessage
	Raw       json.RawMessage
}

type hubWireReply struct {
	ID        uint64          `json:"id"`
	Result    json.RawMessage `json:"result"`
	Error     json.RawMessage `json:"error"`
	Seq       uint64          `json:"seq"`
	Snapshot  bool            `json:"snapshot"`
	Ephemeral bool            `json:"ephemeral"`
	Message   json.RawMessage `json:"message"`
}

// HubClient maintains an authenticated multi-client Hub connection over loopback TCP.
type HubClient struct {
	conn         net.Conn
	ready        HubReady
	ignoreEvents bool
	writeMu      sync.Mutex
	mu           sync.Mutex
	next         uint64
	lastCursor   uint64
	pending      map[uint64]chan hubWireReply
	events       chan HubEvent
	done         chan struct{}
	closeOnce    sync.Once
}

// DialHub connects to a Modex supervisor using the additive Hub: true handshake.
func DialHub(ctx context.Context, addr, token, instance string, opts HubDialOptions) (*HubClient, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" || token == "" {
		return nil, errors.New("invalid supervisor endpoint")
	}
	if opts.Cursor > 0 && instance == "" {
		return nil, errors.New("instance is required when resuming a nonzero cursor")
	}
	kind, ok := ValidClientKind(opts.ClientKind)
	if !ok {
		return nil, errors.New("invalid client_kind")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", addr)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			_ = conn.Close()
		}
	}()

	deadline := time.Now().Add(5 * time.Second)
	if d, hasDeadline := ctx.Deadline(); hasDeadline && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCancel()

	hello := Hello{
		Token:         token,
		Instance:      instance,
		Cursor:        opts.Cursor,
		Hub:           true,
		CLI:           opts.CLI,
		Heartbeat:     opts.Heartbeat,
		ClientID:      ValidClientID(opts.ClientID),
		ClientKind:    kind,
		SSHConnection: opts.SSHConnection,
	}
	if err = json.NewEncoder(conn).Encode(hello); err != nil {
		return nil, err
	}

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 4096), bridge.MaxResponseFrame)
	if !scanner.Scan() {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("supervisor handshake failed")
	}
	var ready HubReady
	if json.Unmarshal(scanner.Bytes(), &ready) != nil {
		return nil, errors.New("invalid supervisor handshake reply")
	}
	if ready.Error != "" {
		return nil, errors.New(ready.Error)
	}
	if !ready.Ready || !ready.Hub || ready.Instance == "" {
		return nil, errors.New("supervisor Hub attach rejected")
	}
	if instance != "" && ready.Instance != instance {
		return nil, errors.New("supervisor instance mismatch")
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})

	bufSize := opts.EventBuffer
	if bufSize <= 0 {
		bufSize = 512
	}
	client := &HubClient{
		conn:         conn,
		ready:        ready,
		ignoreEvents: opts.IgnoreEvents,
		lastCursor:   ready.Cursor,
		pending:      make(map[uint64]chan hubWireReply),
		events:       make(chan HubEvent, bufSize),
		done:         make(chan struct{}),
	}
	success = true
	go client.readLoop(scanner)
	if opts.Heartbeat {
		interval := opts.HeartbeatInterval
		if interval <= 0 {
			interval = defaultHubHeartbeatInterval
		}
		go client.heartbeatLoop(interval)
	}
	return client, nil
}

func (c *HubClient) Ready() HubReady { return c.ready }

func (c *HubClient) LastCursor() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastCursor
}

func (c *HubClient) Events() <-chan HubEvent { return c.events }

func (c *HubClient) Done() <-chan struct{} { return c.done }

func (c *HubClient) Close() error {
	c.closeOnce.Do(func() {
		close(c.done)
		_ = c.conn.Close()
	})
	return nil
}

func (c *HubClient) readLoop(scanner *bufio.Scanner) {
	defer close(c.events)
	defer c.Close()
	for scanner.Scan() {
		var frame hubWireReply
		if json.Unmarshal(scanner.Bytes(), &frame) != nil {
			return
		}
		if frame.ID > 0 {
			c.mu.Lock()
			ch := c.pending[frame.ID]
			delete(c.pending, frame.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- frame
			}
			continue
		}
		if len(frame.Message) == 0 {
			continue
		}
		if frame.Seq > 0 {
			c.mu.Lock()
			if frame.Seq > c.lastCursor {
				c.lastCursor = frame.Seq
			}
			c.mu.Unlock()
		}
		if c.ignoreEvents {
			continue
		}
		var inner struct {
			Event  string          `json:"event"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(frame.Message, &inner) != nil || inner.Event == "" {
			continue
		}
		ev := HubEvent{
			Seq:       frame.Seq,
			Snapshot:  frame.Snapshot,
			Ephemeral: frame.Ephemeral,
			Event:     inner.Event,
			Params:    inner.Params,
			Raw:       append(json.RawMessage(nil), frame.Message...),
		}
		if ev.Ephemeral {
			select {
			case c.events <- ev:
			default:
			}
			continue
		}
		select {
		case c.events <- ev:
		case <-c.done:
			return
		}
	}
}

func (c *HubClient) heartbeatLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-ticker.C:
			c.writeMu.Lock()
			_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_, err := c.conn.Write([]byte(`{"heartbeat":true}` + "\n"))
			if err == nil {
				_ = c.conn.SetWriteDeadline(time.Time{})
			}
			c.writeMu.Unlock()
			if err != nil {
				_ = c.Close()
				return
			}
		}
	}
}

// Call invokes a Modex bridge command over the Hub connection and awaits its private reply.
func (c *HubClient) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		return nil, errors.New("supervisor disconnected")
	default:
	}
	c.next++
	id := c.next
	ch := make(chan hubWireReply, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	payload, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	if len(payload) >= MaxFrame {
		return nil, errors.New("request exceeds frame limit")
	}

	writeErr := false
	c.writeMu.Lock()
	if err = ctx.Err(); err == nil {
		deadline := time.Now().Add(5 * time.Second)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		_ = c.conn.SetWriteDeadline(deadline)
		stop := context.AfterFunc(ctx, func() { _ = c.conn.SetWriteDeadline(time.Now()) })
		_, err = c.conn.Write(append(payload, '\n'))
		if !stop() || err != nil {
			writeErr = true
		} else {
			_ = c.conn.SetWriteDeadline(time.Time{})
		}
	}
	c.writeMu.Unlock()
	if writeErr {
		_ = c.Close()
	}
	if err != nil {
		return nil, err
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		return nil, errors.New("supervisor disconnected")
	case reply := <-ch:
		if len(reply.Error) > 0 && string(reply.Error) != "null" {
			var e struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(reply.Error, &e) == nil && e.Message != "" {
				return nil, fmt.Errorf("%s", e.Message)
			}
			return nil, errors.New("supervisor request failed")
		}
		return reply.Result, nil
	}
}
