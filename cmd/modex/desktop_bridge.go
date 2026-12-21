package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/warmdev/modex/internal/webui"
)

func runDesktopBridge(ctx context.Context, args []string, deps wrapperDeps) error {
	fs := flag.NewFlagSet("modex __desktop-bridge", flag.ContinueOnError)
	fs.SetOutput(deps.stdout)
	cwd, _ := os.Getwd()
	listen := fs.String("listen", "127.0.0.1:0", "Loopback HTTP/WebSocket listen address")
	stateDir := fs.String("state-dir", "", "Override modex-host supervisor state directory")
	workspace := fs.String("workspace", cwd, "Default workspace directory")
	devOrigin := fs.String("dev-origin", "", "Optional loopback Vite dev origin (e.g. http://127.0.0.1:5173)")
	clientKind := fs.String("client-kind", "desktop", "Hub client kind (desktop or web)")
	autoStartLocalHost := fs.Bool("auto-start-local-host", false, "Automatically start the local modex-host supervisor if offline")
	exitOnStdinEOF := fs.Bool("exit-on-stdin-eof", false, "Shut down cleanly when stdin reaches EOF")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	resolvedState, err := deps.stateDirFn(strings.TrimSpace(*stateDir))
	if err != nil {
		return err
	}

	bridgeCtx, stop := signal.NotifyContext(ctx, uiShutdownSignals()...)
	defer stop()

	srv, err := webui.NewServer(bridgeCtx, webui.Config{
		ListenAddr:     strings.TrimSpace(*listen),
		StateDir:       resolvedState,
		Workspace:      strings.TrimSpace(*workspace),
		DevOrigin:      strings.TrimSpace(*devOrigin),
		ClientKind:         strings.TrimSpace(*clientKind),
		AutoStartLocalHost: *autoStartLocalHost,
		ExitOnStdinEOF:     *exitOnStdinEOF,
	})
	if err != nil {
		return err
	}
	defer srv.Close()

	info := srv.Startup()
	out := deps.stdout
	if out == nil {
		out = io.Discard
	}
	line, _ := json.Marshal(info)
	_, _ = fmt.Fprintln(out, string(line))

	return srv.Serve()
}
