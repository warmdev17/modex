package engineipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const dialTimeout = 5 * time.Second

// Client connects an authenticated Gateway (or control probe) to a running Engine IPC socket.
type Client struct {
	conn    net.Conn
	scanner *bufio.Scanner
	writeMu sync.Mutex
	lastSeq atomic.Uint64
}

// Dial connects to ep and performs the authenticated Hello/Ready handshake.
func Dial(ctx context.Context, ep Endpoint, hello Hello) (*Client, Ready, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, dialTimeout)
		defer cancel()
	}
	dialer := &net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp4", ep.Address)
	if err != nil {
		return nil, Ready{}, err
	}
	deadline, _ := ctx.Deadline()
	if !deadline.IsZero() {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(dialTimeout))
	}

	if err := json.NewEncoder(conn).Encode(hello); err != nil {
		_ = conn.Close()
		return nil, Ready{}, fmt.Errorf("engine handshake write failed: %w", err)
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 4096), MaxFrame+65536)
	if !scanner.Scan() {
		scanErr := scanner.Err()
		_ = conn.Close()
		if scanErr != nil {
			return nil, Ready{}, fmt.Errorf("engine handshake read failed: %w", scanErr)
		}
		return nil, Ready{}, io.ErrUnexpectedEOF
	}
	var ready Ready
	if err := json.Unmarshal(scanner.Bytes(), &ready); err != nil {
		_ = conn.Close()
		return nil, Ready{}, fmt.Errorf("invalid engine handshake reply: %w", err)
	}
	if ready.Error != "" {
		_ = conn.Close()
		return nil, ready, errors.New(ready.Error)
	}
	if !ready.Ready && !hello.Shutdown && !(hello.Status && ready.Stopping) {
		_ = conn.Close()
		return nil, ready, errors.New("engine attach not acknowledged")
	}
	_ = conn.SetDeadline(time.Time{})

	c := &Client{conn: conn, scanner: scanner}
	initSeq := ready.CurrentSeq
	if hello.AfterSeq > 0 || ready.ReplayTruncated {
		initSeq = ready.ReplayCursor
	}
	c.lastSeq.Store(initSeq)
	return c, ready, nil
}

// ProbeStatus verifies that an Engine IPC socket is live and returns its current metadata.
func ProbeStatus(ctx context.Context, ep Endpoint) (Ready, error) {
	c, ready, err := Dial(ctx, ep, Hello{Token: ep.Token, Status: true})
	if c != nil {
		_ = c.Close()
	}
	return ready, err
}

// RequestShutdown asks a running Engine daemon to stop gracefully.
func RequestShutdown(ctx context.Context, ep Endpoint) error {
	c, ready, err := Dial(ctx, ep, Hello{Token: ep.Token, Shutdown: true})
	if c != nil {
		_ = c.Close()
	}
	if err != nil {
		return err
	}
	if !ready.Stopping {
		return errors.New("engine shutdown not acknowledged")
	}
	return nil
}

// WriteLine transmits one serialized JSON command line to the Engine's persistent Input().
func (c *Client) WriteLine(raw []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(dialTimeout))
	defer func() { _ = c.conn.SetWriteDeadline(time.Time{}) }()
	buf := make([]byte, len(raw)+1)
	copy(buf, raw)
	buf[len(raw)] = '\n'
	_, err := c.conn.Write(buf)
	return err
}

// NextEnvelope reads the next sequenced Envelope emitted by the Engine.
func (c *Client) NextEnvelope() (Envelope, error) {
	if !c.scanner.Scan() {
		if err := c.scanner.Err(); err != nil {
			return Envelope{}, err
		}
		return Envelope{}, io.EOF
	}
	var env Envelope
	if err := json.Unmarshal(c.scanner.Bytes(), &env); err != nil {
		return Envelope{}, err
	}
	c.lastSeq.Store(env.Seq)
	return env, nil
}

// LastSeq returns the highest sequence number observed on this Engine connection.
func (c *Client) LastSeq() uint64 { return c.lastSeq.Load() }

// Close closes the underlying TCP connection to the Engine.
func (c *Client) Close() error { return c.conn.Close() }
