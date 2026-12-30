package computeruse

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

const maxIPCLineBytes = 4 * 1024 * 1024

// StartIPC binds a private local AF_UNIX socket at SocketPath(m.stateDir)
// (supported on Linux, macOS, and native Windows 10 1803+ / Windows 11).
func (m *Manager) StartIPC() (string, error) {
	sockPath := SocketPath(m.stateDir)
	if sockPath == "" {
		return "", errors.New("stateDir is required for IPC socket")
	}
	if err := hoststate.EnsurePrivateDir(filepath.Dir(sockPath)); err != nil {
		return "", err
	}
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(sockPath, 0o600); err != nil {
			_ = ln.Close()
			_ = os.Remove(sockPath)
			return "", err
		}
	}

	var closeOnce sync.Once
	closeFn := func() error {
		var cerr error
		closeOnce.Do(func() {
			cerr = ln.Close()
			_ = os.Remove(sockPath)
		})
		return cerr
	}
	m.mu.Lock()
	m.ipcCloseFn = closeFn
	m.mu.Unlock()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go m.serveIPCConn(conn)
		}
	}()
	return sockPath, nil
}

func (m *Manager) serveIPCConn(conn net.Conn) {
	defer conn.Close()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 64*1024), maxIPCLineBytes)
	enc := json.NewEncoder(conn)
	for sc.Scan() {
		var req IPCRequest
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			_ = enc.Encode(IPCResponse{ID: 0, Error: "invalid IPC JSON"})
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		res, err := m.dispatchIPC(ctx, req)
		cancel()
		resp := IPCResponse{ID: req.ID}
		if err != nil {
			resp.Error = err.Error()
		} else if res != nil {
			raw, merr := json.Marshal(res)
			if merr != nil {
				resp.Error = merr.Error()
			} else {
				resp.Result = raw
			}
		}
		if err := enc.Encode(resp); err != nil {
			return
		}
	}
}

// UnixIPCClient dials modex-host's local computeruse AF_UNIX socket.
type UnixIPCClient struct {
	sockPath string
	mu       sync.Mutex
	nextID   atomic.Int64
}

func NewIPCClient(sockPath string) *UnixIPCClient {
	return &UnixIPCClient{sockPath: sockPath}
}

func (c *UnixIPCClient) Call(ctx context.Context, method string, params any, dst any) error {
	if c == nil || c.sockPath == "" {
		return errors.New("computeruse IPC socket path is empty")
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := hoststate.ValidateUnixSocket(c.sockPath); err != nil {
		return fmt.Errorf("validate computeruse socket: %w", err)
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.sockPath)
	if err != nil {
		return fmt.Errorf("connect computeruse socket: %w", err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	}

	var rawParams json.RawMessage
	if params != nil {
		rawParams, err = json.Marshal(params)
		if err != nil {
			return err
		}
	}
	reqID := int(c.nextID.Add(1))
	reqLine, err := json.Marshal(IPCRequest{ID: reqID, Method: method, Params: rawParams})
	if err != nil {
		return err
	}
	reqLine = append(reqLine, '\n')
	if _, err := conn.Write(reqLine); err != nil {
		return err
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 64*1024), maxIPCLineBytes)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return err
		}
		return errors.New("computeruse IPC connection closed")
	}
	var resp IPCResponse
	if err := json.Unmarshal(sc.Bytes(), &resp); err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	if dst != nil && len(resp.Result) > 0 {
		return json.Unmarshal(resp.Result, dst)
	}
	return nil
}
