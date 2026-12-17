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

func runUI(ctx context.Context, args []string, deps wrapperDeps) error {
	fs := flag.NewFlagSet("modex ui", flag.ContinueOnError)
	fs.SetOutput(deps.stdout)
	cwd, _ := os.Getwd()
	listen := fs.String("listen", "127.0.0.1:0", "Loopback HTTP/WebSocket listen address")
	stateDir := fs.String("state-dir", "", "Override modex-host supervisor state directory")
	workspace := fs.String("workspace", cwd, "Default workspace directory")
	assetsDir := fs.String("assets-dir", "", "Override static UI assets directory")
	devOrigin := fs.String("dev-origin", "", "Optional loopback Vite dev origin (e.g. http://127.0.0.1:5173)")
	clientKind := fs.String("client-kind", "web", "Hub client kind (web or desktop)")
	headless := fs.Bool("headless", false, "Emit single-line JSON startup config and disable browser auto-open")
	noOpen := fs.Bool("no-open", false, "Do not launch a web browser automatically")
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

	uiCtx, stop := signal.NotifyContext(ctx, uiShutdownSignals()...)
	defer stop()

	srv, err := webui.NewServer(uiCtx, webui.Config{
		ListenAddr:     strings.TrimSpace(*listen),
		StateDir:       resolvedState,
		Workspace:      strings.TrimSpace(*workspace),
		AssetsDir:      strings.TrimSpace(*assetsDir),
		DevOrigin:      strings.TrimSpace(*devOrigin),
		ClientKind:     strings.TrimSpace(*clientKind),
		ExitOnStdinEOF: *exitOnStdinEOF,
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
	if *headless {
		line, _ := json.Marshal(info)
		_, _ = fmt.Fprintln(out, string(line))
	} else {
		browserURL := info.URL + "/#token=" + info.Token
		_, _ = fmt.Fprintf(out, "Modex UI running at %s\n", browserURL)
		if !*noOpen {
			_ = webui.OpenBrowser(browserURL)
		}
	}

	return srv.Serve()
}
