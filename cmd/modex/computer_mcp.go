package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/warmdev/modex/internal/computeruse"
)

func runComputerMCP(ctx context.Context, args []string, deps wrapperDeps) error {
	fs := flag.NewFlagSet("modex __computer-mcp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	sockFlag := fs.String("socket", "", "Path to modex-host computeruse IPC socket")
	stateDir := fs.String("state-dir", "", "Override modex-host supervisor state directory")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	sockPath := strings.TrimSpace(*sockFlag)
	if sockPath == "" {
		sockPath = strings.TrimSpace(os.Getenv("MODEX_COMPUTER_SOCKET"))
	}
	if sockPath == "" {
		if strings.TrimSpace(*stateDir) == "" {
			if env := strings.TrimSpace(os.Getenv("MODEX_AGENT_STATE_DIR")); env != "" {
				sockPath = computeruse.SocketPath(env)
			}
		}
	}
	if sockPath == "" {
		resolvedState, err := deps.stateDirFn(strings.TrimSpace(*stateDir))
		if err != nil {
			return err
		}
		sockPath = computeruse.SocketPath(resolveComputerUseStateDir(resolvedState))
	}
	if sockPath == "" {
		return errors.New("computeruse IPC socket path is required")
	}
	client := computeruse.NewIPCClient(sockPath)
	return computeruse.ServeStdioMCP(ctx, os.Stdin, deps.stdout, client)
}
