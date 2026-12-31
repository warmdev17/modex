package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/computeruse"
	"github.com/warmdev/modex/internal/hoststate"
)

const (
	nativeMessagingHostName = "dev.modex.browser"
	maxNativeMessageBytes   = 16 * 1024 * 1024
)

func readNativeMessage(r io.Reader) ([]byte, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(lenBuf[:])
	if n == 0 || n > maxNativeMessageBytes {
		return nil, fmt.Errorf("invalid native message length: %d", n)
	}
	msg := make([]byte, n)
	if _, err := io.ReadFull(r, msg); err != nil {
		return nil, err
	}
	return msg, nil
}

func writeNativeMessage(w io.Writer, msg []byte) error {
	if len(msg) > maxNativeMessageBytes {
		return fmt.Errorf("native message exceeds %d bytes", maxNativeMessageBytes)
	}
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(msg)))
	if _, err := w.Write(lenBuf[:]); err != nil {
		return err
	}
	_, err := w.Write(msg)
	return err
}

func bridgeNativeMessaging(ctx context.Context, stdin io.Reader, stdout io.Writer, conn net.Conn) error {
	errCh := make(chan error, 2)

	// Extension (4-byte LE framed) -> modex-host Unix socket (newline-delimited JSON).
	go func() {
		for {
			msg, err := readNativeMessage(stdin)
			if err != nil {
				errCh <- err
				return
			}
			line := append(append([]byte(nil), msg...), '\n')
			if _, err := conn.Write(line); err != nil {
				errCh <- err
				return
			}
		}
	}()

	// modex-host Unix socket (newline-delimited JSON) -> Extension (4-byte LE framed).
	go func() {
		sc := bufio.NewScanner(conn)
		sc.Buffer(make([]byte, 0, 64*1024), maxNativeMessageBytes)
		for sc.Scan() {
			raw := sc.Bytes()
			if len(raw) == 0 {
				continue
			}
			if err := writeNativeMessage(stdout, raw); err != nil {
				errCh <- err
				return
			}
		}
		if err := sc.Err(); err != nil {
			errCh <- err
			return
		}
		errCh <- io.EOF
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-errCh:
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
}

// resolveComputerUseStateDir maps a supervisor state directory (e.g. ~/.local/state/modex-phone)
// to the agent-chats subdirectory where modex-host binds computeruse.sock and browser-bridge.sock.
// If the input already ends in "agent-chats", it is returned as-is.
func resolveComputerUseStateDir(supervisorStateDir string) string {
	clean := filepath.Clean(strings.TrimSpace(supervisorStateDir))
	if clean == "" || clean == "." {
		return ""
	}
	if filepath.Base(clean) == "agent-chats" {
		return clean
	}
	return filepath.Join(clean, "agent-chats")
}

func runBrowserBridge(ctx context.Context, args []string, deps wrapperDeps) error {
	fs := flag.NewFlagSet("modex __browser-bridge", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	sockFlag := fs.String("socket", "", "Path to modex-host browser-bridge socket")
	stateDir := fs.String("state-dir", "", "Override modex-host supervisor state directory")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	sockPath := strings.TrimSpace(*sockFlag)
	if sockPath == "" {
		if strings.TrimSpace(*stateDir) == "" {
			if env := strings.TrimSpace(os.Getenv("MODEX_AGENT_STATE_DIR")); env != "" {
				sockPath = computeruse.BrowserBridgeSocketPath(env)
			}
		}
	}
	if sockPath == "" {
		resolvedState, err := deps.stateDirFn(strings.TrimSpace(*stateDir))
		if err != nil {
			return err
		}
		sockPath = computeruse.BrowserBridgeSocketPath(resolveComputerUseStateDir(resolvedState))
	}
	if sockPath == "" {
		return errors.New("browser bridge socket path is required")
	}
	if err := hoststate.ValidateUnixSocket(sockPath); err != nil {
		return fmt.Errorf("validate browser bridge socket: %w", err)
	}

	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", sockPath)
	if err != nil {
		return fmt.Errorf("connect browser bridge socket: %w", err)
	}
	defer conn.Close()
	return bridgeNativeMessaging(ctx, os.Stdin, deps.stdout, conn)
}

func runBrowserCommand(_ context.Context, args []string, deps wrapperDeps) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(deps.stdout, "Usage: modex browser install-extension [--state-dir <dir>] [--extension-id <id>]")
		return nil
	}
	switch args[0] {
	case "install-extension":
		return runBrowserInstallExtension(args[1:], deps)
	default:
		return fmt.Errorf("unknown browser subcommand: %s", args[0])
	}
}

func runBrowserInstallExtension(args []string, deps wrapperDeps) error {
	fs := flag.NewFlagSet("modex browser install-extension", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	stateDirFlag := fs.String("state-dir", "", "Override modex-host supervisor state directory")
	extIDFlag := fs.String("extension-id", computeruse.DefaultExtensionID, "Chrome Companion extension ID")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	extID := strings.TrimSpace(*extIDFlag)
	if extID == "" {
		return errors.New("extension-id is required")
	}
	stateDir, err := deps.stateDirFn(strings.TrimSpace(*stateDirFlag))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	modexExe, err := os.Executable()
	if err != nil || strings.TrimSpace(modexExe) == "" {
		modexExe = "modex"
	} else if abs, aerr := filepath.Abs(modexExe); aerr == nil {
		modexExe = abs
	}
	wrapperPath, sockPath, written, err := computeruse.InstallExtensionNativeHost(stateDir, modexExe, extID, "")
	if err != nil {
		return err
	}
	extDir := computeruse.ExtensionDirHint("")
	fmt.Fprintf(deps.stdout, "Installed Modex Browser Companion native host (%s)\n", nativeMessagingHostName)
	fmt.Fprintf(deps.stdout, "  Extension ID : %s\n", extID)
	fmt.Fprintf(deps.stdout, "  Bridge script: %s\n", wrapperPath)
	fmt.Fprintf(deps.stdout, "  Socket       : %s\n", sockPath)
	for _, p := range written {
		fmt.Fprintf(deps.stdout, "  Manifest     : %s\n", p)
	}
	fmt.Fprintf(deps.stdout, "Next: open chrome://extensions -> Developer mode -> Load unpacked -> %s\n", extDir)
	return nil
}
