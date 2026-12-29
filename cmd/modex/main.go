// modex is a thin OpenSSH client for a target-owned Modex supervisor.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"

	"github.com/warmdev/modex/internal/cli"
	"github.com/warmdev/modex/internal/service"
	"github.com/warmdev/modex/internal/sshtransport"
	"github.com/warmdev/modex/internal/version"
)

func main() {
	if err := run(); err != nil {
		var exitErr *cliExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.code)
		}
		fmt.Fprintln(os.Stderr, "modex:", err)
		os.Exit(1)
	}
}

func run() error {
	return runArgs(context.Background(), os.Args[1:], defaultWrapperDeps())
}

func runArgs(ctx context.Context, args []string, deps wrapperDeps) error {
	if len(args) == 0 {
		if deps.isTTY() {
			return runTUI(ctx, nil, deps)
		}
		cli.WriteHelp(deps.stdout)
		return nil
	}
	switch args[0] {
	case "help", "--help", "-h":
		cli.WriteHelp(deps.stdout)
		return nil
	case "tui":
		return runTUI(ctx, args[1:], deps)
	case "__desktop-bridge":
		return runDesktopBridge(ctx, args[1:], deps)
	case "__computer-mcp":
		return runComputerMCP(ctx, args[1:], deps)
	case "computer":
		return runComputerCommand(ctx, args[1:], deps)
	case "__browser-bridge":
		return runBrowserBridge(ctx, args[1:], deps)
	case "browser":
		return runBrowserCommand(ctx, args[1:], deps)
	case "cli":
		return deps.launchCLI(args[1:])
	case "agents", "sessions", "threads", "worktrees", "wt", "workers", "wk", "term", "pty", "events":
		cmdCtx, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		return cli.Run(cmdCtx, args, deps.cliDeps)
	case "service":
		return service.Run(args[1:], deps.stdout)
	case "doctor":
		return runDoctor(args[1:], deps.stdout)
	case "pair":
		return runPair(args[1:], deps.stdout)
	case "cleanup":
		return runCleanup(args[1:], deps.stdout)
	case "upgrade":
		return runUpgrade(args[1:], deps.stdout)
	case "--version":
		if len(args) == 1 {
			fmt.Println(version.String("modex"))
			return nil
		}
	}
	var o sshtransport.Options
	sshFlags := flag.NewFlagSet("modex", flag.ContinueOnError)
	sshFlags.StringVar(&o.Target, "target", "", "SSH hostname, user@host, or configured alias")
	sshFlags.StringVar(&o.HostBinary, "host-binary", "", "Absolute POSIX path to remote modex-host")
	sshFlags.StringVar(&o.StateDir, "state-dir", "", "Absolute private supervisor state directory on target")
	sshFlags.StringVar(&o.Instance, "instance", "", "Supervisor instance for cursor reconnect")
	sshFlags.Uint64Var(&o.Cursor, "cursor", 0, "Last fully handled journal sequence")
	sshFlags.IntVar(&o.Port, "port", 0, "SSH port override")
	sshFlags.StringVar(&o.Identity, "identity", "", "Local SSH private key file")
	sshFlags.StringVar(&o.KnownHosts, "known-hosts", "", "Local verified known_hosts file")
	binary := sshFlags.String("ssh", "ssh", "OpenSSH executable")
	if err := sshFlags.Parse(args); err != nil {
		return err
	}
	if sshFlags.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	sshArgs, err := sshtransport.Args(o)
	if err != nil {
		return err
	}
	cmdCtx, cancel := signal.NotifyContext(ctx, os.Interrupt)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, *binary, sshArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	// OpenSSH diagnostics can contain local paths/config details. Keep the JSON channel clean.
	cmd.Stderr = io.Discard
	if cmd.Run() != nil {
		return fmt.Errorf("SSH attach ended unsuccessfully; check connectivity, verified host key, key authentication and remote supervisor; reconnect with last instance/cursor, never resend uncertain commands")
	}
	return nil
}
