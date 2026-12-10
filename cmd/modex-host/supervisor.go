package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/supervisor"
)

func randomID() string {
	var data [32]byte
	if _, err := rand.Read(data[:]); err != nil {
		panic("cannot obtain secure randomness")
	}
	return hex.EncodeToString(data[:])
}

// serveArgs builds the child --serve arguments. The Codex form must stay
// byte-identical to the historical layout; OpenCode has no native TUI socket.
func serveArgs(cwd string, b backendSpec, nativeSocket string) []string {
	if b.kind == "opencode" {
		return []string{"--serve", "--workspace", cwd, "--backend", "opencode", "--opencode", b.opencode}
	}
	args := []string{"--serve", "--workspace", cwd, "--codex", b.codex, "--native-socket", nativeSocket}
	if b.home != "" {
		args = append(args, "--codex-home", b.home)
	}
	if b.opencode != "" && b.opencode != "opencode" {
		args = append(args, "--opencode", b.opencode)
	}
	if b.agy != "" && b.agy != "agy" {
		args = append(args, "--agy", b.agy)
	}
	if b.claude != "" && b.claude != "claude" {
		args = append(args, "--claude", b.claude)
	}
	return args
}

// superviseArgs builds the detached supervisor's arguments. The Codex form is
// byte-identical to the historical layout; OpenCode has no codex home.
func superviseArgs(cwd string, b backendSpec, dir string) []string {
	if b.kind == "opencode" {
		return []string{"--supervise", "--workspace", cwd, "--backend", "opencode", "--opencode", b.opencode, "--state-dir", dir}
	}
	args := []string{"--supervise", "--workspace", cwd, "--codex", b.codex, "--state-dir", dir}
	if b.home != "" {
		args = append(args, "--codex-home", b.home)
	}
	if b.opencode != "" && b.opencode != "opencode" {
		args = append(args, "--opencode", b.opencode)
	}
	if b.agy != "" && b.agy != "agy" {
		args = append(args, "--agy", b.agy)
	}
	if b.claude != "" && b.claude != "claude" {
		args = append(args, "--claude", b.claude)
	}
	return args
}

// execCommand is an injectable seam so tests can guard the child argv without
// spawning a process.
var execCommand = exec.Command

func serveChildCommand(self, cwd string, b backendSpec, nativeSocket string) *exec.Cmd {
	return execCommand(self, serveArgs(cwd, b, nativeSocket)...)
}

func superviseChildCommand(self, cwd string, b backendSpec, dir string) *exec.Cmd {
	return execCommand(self, superviseArgs(cwd, b, dir)...)
}

func superviseHost(cwd string, b backendSpec, dir string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	release, err := claimSupervisorState(dir)
	if err != nil {
		return err
	}
	defer release()
	// Keep the native socket short enough for Unix sun_path, beneath a private directory.
	nativeDir, err := os.MkdirTemp("", "modex-native-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(nativeDir)
	nativeSocket := filepath.Join(nativeDir, "codex.sock")
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("cannot listen on loopback")
	}
	defer listener.Close()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	child := serveChildCommand(self, cwd, b, nativeSocket)
	childEnv := append(os.Environ(),
		"MODEX_HOST_STATE_DIR="+dir,
		"MODEX_PLAN_STATE_DIR="+filepath.Join(dir, "plan-receipts"),
		"MODEX_AGENT_STATE_DIR="+filepath.Join(dir, "agent-chats"),
	)
	if _, portStr, splitErr := net.SplitHostPort(listener.Addr().String()); splitErr == nil && portStr != "" {
		childEnv = append(childEnv, "MODEX_SUPERVISOR_PORT="+portStr)
	}
	child.Env = childEnv
	child.Dir = cwd
	child.Stderr = io.Discard
	input, err := child.StdinPipe()
	if err != nil {
		return err
	}
	output, err := child.StdoutPipe()
	if err != nil {
		input.Close()
		return err
	}
	if err = child.Start(); err != nil {
		input.Close()
		output.Close()
		return errors.New("cannot start persistent bridge")
	}
	defer input.Close()
	done := make(chan struct{})
	defer func() {
		stop()
		_ = input.Close()
		_ = child.Process.Signal(os.Interrupt)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = child.Process.Kill()
			<-done
		}
	}()
	endpoint := supervisorEndpoint{Address: listener.Addr().String(), Token: randomID(), Instance: randomID(), Workspace: cwd, NativeSocket: nativeSocket, CLIRelay: b.kind == "codex"}
	server := supervisor.NewServer(ctx, endpoint.Token, endpoint.Instance, input, stop)
	pushEmitter := newHostPushEmitter(ctx, dir, endpoint.Instance, b.kind)
	defer pushEmitter.Close()
	server.OnPublish = pushEmitter.Observe
	server.Backend = b.kind
	checkpointsReady := b.kind == "codex" && checkpoint.CanInit(filepath.Join(dir, "agent-chats", "checkpoints"))
	server.Capabilities = readyCapabilitiesWithCheckpoints(b.kind, checkpointsReady)
	server.Runtimes = runtimeCatalogIDs(b.kind)
	server.OnAttachment = func(attached bool, sshConnection string) error {
		params := map[string]any{"attached": attached}
		if sshConnection != "" {
			params["ssh_connection"] = sshConnection
		}
		return json.NewEncoder(input).Encode(map[string]any{"id": supervisor.AttachmentCommandID, "method": "client/attached", "params": params})
	}
	if b.kind == "codex" {
		server.OnCLIContext = func(sshConnection string) error {
			return json.NewEncoder(input).Encode(map[string]any{"id": supervisor.AttachmentCommandID, "method": "client/attached", "params": map[string]any{"cli_ssh": true, "ssh_connection": sshConnection}})
		}
	}
	go func() {
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 4096), bridge.MaxResponseFrame)
		for scanner.Scan() {
			var lifecycle struct {
				ID    int             `json:"id"`
				Error json.RawMessage `json:"error"`
			}
			if json.Unmarshal(scanner.Bytes(), &lifecycle) == nil && lifecycle.ID == supervisor.AttachmentCommandID {
				if len(lifecycle.Error) > 0 {
					break
				}
				continue
			}
			if server.Publish(json.RawMessage(scanner.Bytes())) != nil {
				break
			}
		}
		stop()
		_ = child.Wait()
		close(done)
	}()
	// Validate bridge readiness before publishing the endpoint; do not expose startup stderr.
	if _, err = input.Write([]byte("{\"id\":2147483647,\"method\":\"status\"}\n")); err != nil {
		return errors.New("bridge startup failed")
	}
	readyCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	for {
		entries, wake, _ := server.Journal.After(0)
		if len(entries) > 0 {
			var response struct {
				ID     int             `json:"id"`
				Error  json.RawMessage `json:"error"`
				Result json.RawMessage `json:"result"`
			}
			ready := false
			for _, entry := range entries {
				if json.Unmarshal(entry.Message, &response) == nil && response.ID == 2147483647 {
					if len(response.Error) > 0 || len(response.Result) == 0 {
						return errors.New("bridge startup failed")
					}
					ready = true
					break
				}
			}
			if ready {
				break
			}
		}
		select {
		case <-readyCtx.Done():
			return errors.New("bridge startup failed or timed out")
		case <-wake:
		}
	}
	if err = writeEndpoint(dir, endpoint); err != nil {
		return err
	}
	var workers sync.WaitGroup
	go func() { <-ctx.Done(); _ = listener.Close() }()
	slots := make(chan struct{}, 16)
	for {
		conn, err := listener.Accept()
		if err != nil {
			break
		}
		select {
		case slots <- struct{}{}:
			workers.Add(1)
			go func() { defer workers.Done(); defer func() { <-slots }(); server.Handle(conn) }()
		default:
			conn.Close()
		}
	}
	stop()
	workers.Wait()
	return nil
}

func startBackground(cwd string, b backendSpec, dir string) error {
	// Probe ownership with the same crash-safe protocol as the child.
	release, err := claimSupervisorState(dir)
	if err != nil {
		return err
	}
	release()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	child := superviseChildCommand(self, cwd, b, dir)
	child.Dir = cwd
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer null.Close()
	child.Stdin = null
	child.Stdout = null
	child.Stderr = null
	detachSupervisor(child)
	if err = child.Start(); err != nil {
		return errors.New("cannot start detached supervisor")
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if endpoint, err := readEndpoint(dir); err == nil && endpoint.Workspace == cwd {
				fmt.Fprintln(os.Stdout, "supervisor ready")
				return nil
			}
		case <-done:
			backendName := "Codex"
			if b.kind == "opencode" {
				backendName = "opencode"
			}
			return fmt.Errorf("supervisor exited during startup; check state ownership and %s configuration", backendName)
		case <-deadline.C:
			_ = child.Process.Signal(os.Interrupt)
			select {
			case <-done:
			case <-time.After(7 * time.Second):
				_ = child.Process.Kill()
				<-done
			}
			return errors.New("supervisor startup timed out")
		}
	}
}

func supervisorClient(dir string, cursor uint64, instance string, stop, heartbeat bool) error {
	endpoint, err := readEndpoint(dir)
	if err != nil {
		return err
	}
	if cursor > 0 && instance == "" {
		return errors.New("--instance is required when resuming a nonzero cursor")
	}
	if instance == "" {
		instance = endpoint.Instance
	}
	conn, err := net.DialTimeout("tcp4", endpoint.Address, 5*time.Second)
	if err != nil {
		return errors.New("supervisor is unavailable; do not replay uncertain commands")
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err = json.NewEncoder(conn).Encode(supervisor.Hello{
		Token:         endpoint.Token,
		Instance:      instance,
		Cursor:        cursor,
		Stop:          stop,
		Heartbeat:     heartbeat,
		SSHConnection: os.Getenv("SSH_CONNECTION"),
		ClientID:      supervisor.ValidClientID(os.Getenv("MODEX_CLIENT_ID")),
	}); err != nil {
		return errors.New("supervisor handshake failed")
	}
	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return errors.New("supervisor handshake failed")
	}
	var reply struct {
		Ready    bool   `json:"ready"`
		Stopping bool   `json:"stopping"`
		Instance string `json:"instance"`
		Error    string `json:"error"`
	}
	if json.Unmarshal(line, &reply) != nil {
		return errors.New("invalid supervisor reply")
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	if stop {
		if !reply.Stopping {
			return errors.New("supervisor stop not acknowledged")
		}
		return nil
	}
	if !reply.Ready {
		return errors.New("supervisor attach not acknowledged")
	}
	if _, err = os.Stdout.Write(line); err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Time{})
	// EOF deliberately detaches; the supervisor keeps the bridge input open.
	copied := make(chan error, 1)
	go func() { _, err := io.Copy(conn, os.Stdin); copied <- err; _ = conn.Close() }()
	_, err = io.Copy(os.Stdout, reader)
	select {
	case copyErr := <-copied:
		return copyErr
	default:
	}
	if err != nil {
		return errors.New("supervisor connection closed; reconnect using last cursor, never replay commands")
	}
	return nil
}
