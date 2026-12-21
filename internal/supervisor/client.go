package supervisor

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

// Endpoint describes a running modex-host supervisor published in endpoint.json.
type Endpoint struct {
	Address      string `json:"address"`
	Token        string `json:"token"`
	Instance     string `json:"instance"`
	Workspace    string `json:"workspace"`
	PID          int    `json:"pid,omitempty"`
	NativeSocket string `json:"native_socket,omitempty"`
	CLIRelay     bool   `json:"cli_relay,omitempty"`
}

// ReadEndpoint validates the private state directory and reads endpoint.json.
func ReadEndpoint(stateDir string) (Endpoint, error) {
	var ep Endpoint
	if err := hoststate.ValidatePrivateDir(stateDir, "state directory"); err != nil {
		return ep, err
	}
	path := filepath.Join(stateDir, "endpoint.json")
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return ep, fmt.Errorf("cannot read supervisor endpoint: %w", os.ErrNotExist)
	}
	file, err := hoststate.OpenPrivateFile(path, "supervisor endpoint")
	if err != nil {
		if os.IsNotExist(err) {
			return ep, fmt.Errorf("cannot read supervisor endpoint: %w", os.ErrNotExist)
		}
		return ep, err
	}
	defer file.Close()
	if json.NewDecoder(io.LimitReader(file, 8192)).Decode(&ep) != nil {
		return ep, errors.New("invalid supervisor endpoint")
	}
	host, _, err := net.SplitHostPort(ep.Address)
	if err != nil || host != "127.0.0.1" || ep.Token == "" || ep.Instance == "" {
		return ep, errors.New("invalid supervisor endpoint")
	}
	return ep, nil
}

// ControlHello sends a single authenticated control handshake to the running supervisor.
func ControlHello(ep Endpoint, hello Hello, timeout time.Duration) (map[string]any, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	conn, err := net.DialTimeout("tcp4", ep.Address, 5*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	hello.Token = ep.Token
	if err := json.NewEncoder(conn).Encode(hello); err != nil {
		return nil, errors.New("supervisor handshake failed")
	}
	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return nil, errors.New("supervisor handshake failed")
	}
	var reply map[string]any
	if json.Unmarshal(line, &reply) != nil {
		return nil, errors.New("invalid supervisor reply")
	}
	if errMsg, _ := reply["error"].(string); errMsg != "" {
		return nil, errors.New(errMsg)
	}
	return reply, nil
}
