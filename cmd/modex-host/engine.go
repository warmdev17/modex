package main

import (
	"bytes"
	"context"
	"crypto/sha256"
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
	"syscall"
	"time"

	"github.com/warmdev/modex/internal/engineipc"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/version"
)

func engineDir(stateDir string) string {
	return filepath.Join(stateDir, "engine")
}

func engineEndpointPath(stateDir string) string {
	return filepath.Join(engineDir(stateDir), "engine.json")
}

func gatewayHandoffPath(stateDir string) string {
	return filepath.Join(stateDir, "gateway-handoff.json")
}

func engineSpecHash(cwd string, b backendSpec) string {
	kind := b.kind
	if kind == "" {
		kind = "codex"
	}
	cleanCwd := filepath.Clean(cwd)
	cleanHome := ""
	if b.home != "" {
		cleanHome = filepath.Clean(b.home)
	}
	h := sha256.New()
	for _, field := range []string{
		cleanCwd,
		kind,
		b.codex,
		b.opencode,
		b.agy,
		b.claude,
		cleanHome,
	} {
		_, _ = h.Write([]byte(field))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func engineArgs(cwd string, b backendSpec, dir string) []string {
	if b.kind == "opencode" {
		return []string{"--engine", "--workspace", cwd, "--backend", "opencode", "--opencode", b.opencode, "--state-dir", dir}
	}
	args := []string{"--engine", "--workspace", cwd, "--codex", b.codex, "--state-dir", dir}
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

func engineChildCommand(self, cwd string, b backendSpec, dir string) *exec.Cmd {
	return execCommand(self, engineArgs(cwd, b, dir)...)
}

func claimEngineState(dir string) (func(), error) {
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		return nil, err
	}
	engDir := engineDir(dir)
	release, err := hoststate.Acquire(engDir)
	if err != nil {
		return nil, err
	}
	epPath := engineEndpointPath(dir)
	if _, err := os.Lstat(epPath); err == nil {
		if err := checkPrivatePath(epPath, false); err != nil {
			release()
			return nil, err
		}
		if err := os.Remove(epPath); err != nil {
			release()
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		release()
		return nil, err
	}
	return func() {
		_ = os.Remove(epPath)
		release()
	}, nil
}

func writeEngineEndpoint(dir string, ep engineipc.Endpoint) error {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(ep); err != nil {
		return err
	}
	if err := hoststate.WritePrivateFileIfAbsent(engineEndpointPath(dir), buf.Bytes()); err != nil {
		return errors.New("cannot publish persistent engine endpoint")
	}
	return nil
}

func readEngineEndpoint(dir string) (engineipc.Endpoint, error) {
	ep, err := readEngineEndpointWaitable(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return engineipc.Endpoint{}, fmt.Errorf("cannot read persistent engine endpoint: %w", err)
		}
		return engineipc.Endpoint{}, err
	}
	return ep, nil
}

var errInvalidEngineEndpoint = errors.New("invalid engine endpoint")

func readEngineEndpointWaitable(dir string) (engineipc.Endpoint, error) {
	var ep engineipc.Endpoint
	engDir := engineDir(dir)
	if _, err := os.Lstat(engDir); err != nil {
		if os.IsNotExist(err) {
			return ep, os.ErrNotExist
		}
		return ep, err
	}
	if err := checkPrivatePath(engDir, true); err != nil {
		return ep, err
	}
	epPath := engineEndpointPath(dir)
	if _, err := os.Lstat(epPath); os.IsNotExist(err) {
		return ep, os.ErrNotExist
	} else if err != nil {
		return ep, err
	}
	file, err := hoststate.OpenPrivateFile(epPath, "engine endpoint")
	if err != nil {
		if os.IsNotExist(err) {
			return ep, fmt.Errorf("cannot read engine endpoint: %w", os.ErrNotExist)
		}
		return ep, err
	}
	defer file.Close()
	if json.NewDecoder(io.LimitReader(file, 8192)).Decode(&ep) != nil {
		return ep, errInvalidEngineEndpoint
	}
	host, _, err := net.SplitHostPort(ep.Address)
	if err != nil || host != "127.0.0.1" || ep.Token == "" || ep.EngineID == "" || ep.SpecHash == "" {
		return ep, errInvalidEngineEndpoint
	}
	return ep, nil
}

func writeGatewayHandoff(dir string, h engineipc.GatewayHandoff) error {
	if err := checkPrivatePath(dir, true); err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(h); err != nil {
		return err
	}
	return hoststate.WritePrivateFileAtomic(gatewayHandoffPath(dir), buf.Bytes())
}

func consumeGatewayHandoff(dir, expectedEngineID string) (uint64, json.RawMessage) {
	if err := checkPrivatePath(dir, true); err != nil {
		return 0, nil
	}
	path := gatewayHandoffPath(dir)
	if _, err := os.Lstat(path); err != nil {
		return 0, nil
	}
	file, err := hoststate.OpenPrivateFile(path, "gateway handoff")
	if err != nil {
		_ = os.Remove(path)
		return 0, nil
	}
	var h engineipc.GatewayHandoff
	decodeErr := json.NewDecoder(io.LimitReader(file, 1024*1024)).Decode(&h)
	_ = file.Close()
	_ = os.Remove(path)
	if decodeErr != nil {
		return 0, nil
	}
	if h.EngineID == "" || h.EngineID != expectedEngineID || h.AfterSeq == 0 || h.CreatedAt <= 0 {
		return 0, nil
	}
	age := time.Since(time.Unix(h.CreatedAt, 0))
	if age > 60*time.Second || age < -60*time.Second {
		return 0, nil
	}
	return h.AfterSeq, h.PushState
}

func runEngineHost(cwd string, b backendSpec, dir string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	release, err := claimEngineState(dir)
	if err != nil {
		return err
	}
	defer release()

	if os.Getenv("MODEX_HOST_STATE_DIR") == "" {
		_ = os.Setenv("MODEX_HOST_STATE_DIR", dir)
	}
	if os.Getenv("MODEX_PLAN_STATE_DIR") == "" {
		_ = os.Setenv("MODEX_PLAN_STATE_DIR", filepath.Join(dir, "plan-receipts"))
	}
	if os.Getenv("MODEX_AGENT_STATE_DIR") == "" {
		_ = os.Setenv("MODEX_AGENT_STATE_DIR", filepath.Join(dir, "agent-chats"))
	}

	nativeSocket := ""
	if b.kind != "opencode" {
		// Engine owns nativeDir so Gateway hot-swaps never break live native CLI/TUI sockets.
		nativeDir, err := os.MkdirTemp("", "modex-native-")
		if err != nil {
			return err
		}
		if err := hoststate.HardenNewPrivateDir(nativeDir); err != nil {
			_ = os.RemoveAll(nativeDir)
			return err
		}
		defer os.RemoveAll(nativeDir)
		nativeSocket = filepath.Join(nativeDir, "codex.sock")
	}

	ipcListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("cannot listen on engine loopback IPC")
	}
	defer ipcListener.Close()

	enginePort := 0
	if tcpAddr, ok := ipcListener.Addr().(*net.TCPAddr); ok {
		enginePort = tcpAddr.Port
	}

	ep := engineipc.Endpoint{
		Address:      ipcListener.Addr().String(),
		Token:        randomID(),
		EngineID:     randomID(),
		PID:          os.Getpid(),
		Version:      version.String("modex-host"),
		Workspace:    cwd,
		Backend:      b.kind,
		SpecHash:     engineSpecHash(cwd, b),
		NativeSocket: nativeSocket,
		StartedAt:    time.Now().Unix(),
	}

	ipcServer := engineipc.NewServer(ctx, ep.Token, ep, stop)
	go func() {
		<-ctx.Done()
		ipcServer.MarkStopping()
	}()
	go ipcServer.Serve(ipcListener)

	dynamicExcluded := func() []int {
		ports := []int{enginePort}
		if gwPort := ipcServer.GatewayPort(); gwPort > 0 {
			ports = append(ports, gwPort)
		}
		return ports
	}
	onReady := func() error {
		return writeEngineEndpoint(dir, ep)
	}

	serveErr := serveHostWithIO(ctx, cwd, b, nativeSocket, ipcServer.Input(), ipcServer.Output(), dynamicExcluded, onReady)
	stop()
	_ = ipcListener.Close()
	ipcServer.Wait()
	if ctx.Err() != nil && (serveErr == nil || errors.Is(serveErr, context.Canceled)) {
		return nil
	}
	return serveErr
}
