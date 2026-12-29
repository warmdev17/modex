package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/computeruse"
	"github.com/warmdev/modex/internal/extensions"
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

func runComputerCommand(_ context.Context, args []string, deps wrapperDeps) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(deps.stdout, "Usage: modex computer install-mcp [--agent all|antigravity|codex|claude|opencode] [--uninstall] [--state-dir <dir>]")
		return nil
	}
	switch args[0] {
	case "install-mcp":
		return runComputerInstallMCP(args[1:], deps)
	default:
		return fmt.Errorf("unknown computer subcommand: %s", args[0])
	}
}

func runComputerInstallMCP(args []string, deps wrapperDeps) error {
	fs := flag.NewFlagSet("modex computer install-mcp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agentFlag := fs.String("agent", "all", "Target agent runtime: all, antigravity, codex, claude, or opencode")
	uninstallFlag := fs.Bool("uninstall", false, "Remove modex-computer MCP registration instead of installing")
	stateDirFlag := fs.String("state-dir", "", "Override modex-host supervisor state directory")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	resolvedState, err := deps.stateDirFn(strings.TrimSpace(*stateDirFlag))
	if err != nil {
		return err
	}
	sockPath := computeruse.SocketPath(resolveComputerUseStateDir(resolvedState))
	if sockPath == "" {
		return errors.New("computeruse IPC socket path is required")
	}
	modexExe, err := os.Executable()
	if err != nil || strings.TrimSpace(modexExe) == "" {
		modexExe = "modex"
	} else if abs, aerr := filepath.Abs(modexExe); aerr == nil {
		modexExe = abs
	}

	enabled := !*uninstallFlag
	mcpArgs := []string{"__computer-mcp", "--socket", sockPath}
	res, err := extensions.RegisterStdioMCPServer(
		extensions.Options{},
		strings.TrimSpace(*agentFlag),
		computeruse.ComputerMCPServerName,
		modexExe,
		mcpArgs,
		enabled,
	)
	if err != nil {
		return err
	}
	verb := "Registered"
	if !enabled {
		verb = "Removed"
	}
	fmt.Fprintf(deps.stdout, "%s %s MCP server (%s)\n", verb, computeruse.ComputerMCPServerName, strings.Join(res.Changed, ", "))
	fmt.Fprintf(deps.stdout, "  Command: %s %s\n", modexExe, strings.Join(mcpArgs, " "))
	for _, a := range res.Agents {
		state := "not connected"
		if a.Registered {
			state = "registered"
			if a.NeedsUpdate {
				state = "registered (outdated)"
			}
		} else if a.Disabled {
			state = "disabled"
		} else if !a.Installed {
			state = "not installed"
		}
		fmt.Fprintf(deps.stdout, "  %-12s %-22s %s\n", a.Label, state, a.ConfigPath)
	}
	if res.Note != "" {
		fmt.Fprintln(deps.stdout, res.Note)
	}
	return nil
}
