package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/warmdev/modex/internal/cli"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/tui"
)

type wrapperDeps struct {
	cliDeps     cli.Deps
	isTTY       func() bool
	runTUI      func(ctx context.Context, opts tui.Options) error
	launchCLI   func(args []string) error
	stdout      io.Writer
	stateDirFn  func(flagStateDir string) (string, error)
	resolveHost func(stateDir, query string) (string, error)
}

func defaultWrapperDeps() wrapperDeps {
	return wrapperDeps{
		cliDeps: cli.Deps{},
		isTTY: func() bool {
			return os.Getenv("TERM") != "dumb" && term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
		},
		runTUI:      tui.Run,
		launchCLI:   launchCLI,
		stdout:      os.Stdout,
		stateDirFn:  hubclient.ResolveStateDir,
		resolveHost: defaultResolveTUIHost,
	}
}

func defaultResolveTUIHost(stateDir, query string) (string, error) {
	prof, isRemote, err := tui.ResolveHostProfile(remotehub.NewStore(stateDir), query)
	if err != nil {
		return "", err
	}
	if !isRemote {
		return remotehub.LocalProfileID, nil
	}
	return prof.ID, nil
}

func runTUI(ctx context.Context, args []string, deps wrapperDeps) error {
	fs := flag.NewFlagSet("modex tui", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cwd, _ := os.Getwd()
	ws := fs.String("workspace", cwd, "Workspace directory")
	stateDir := fs.String("state-dir", "", "Supervisor state directory")
	hostID := fs.String("host", "", "Connect to a saved host ID or name (default: local)")
	threadID := fs.String("thread", "", "Open existing conversation ID directly")
	agentID := fs.String("agent", "", "Start or filter by runtime ID")
	detail := fs.String("detail", string(tui.DetailVibe), "Detail level: vibe or tech")
	nativeCLI := fs.Bool("native", false, "Open native CLI runtime flow (--native)")
	codexBin := fs.String("codex", "codex", "Codex executable when --native is set")
	codexHome := fs.String("codex-home", "", "Override CODEX_HOME when --native is set")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintln(deps.stdout, "Usage: modex tui [--host id|name] [--workspace dir] [--state-dir dir] [--thread id] [--agent id] [--detail vibe|tech] [--native]")
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	if *nativeCLI {
		if strings.TrimSpace(*hostID) != "" {
			return errors.New("--host cannot be combined with --native; omit --native to open the multi-host Modex TUI")
		}
		forward := []string{"--workspace", *ws, "--codex", *codexBin, "--native"}
		if strings.TrimSpace(*stateDir) != "" {
			forward = append(forward, "--state-dir", strings.TrimSpace(*stateDir))
		}
		if strings.TrimSpace(*codexHome) != "" {
			forward = append(forward, "--codex-home", strings.TrimSpace(*codexHome))
		}
		if strings.TrimSpace(*threadID) != "" {
			forward = append(forward, "--thread", strings.TrimSpace(*threadID))
		}
		return deps.launchCLI(forward)
	}

	if !deps.isTTY() {
		return errors.New("modex tui requires an interactive terminal (TTY); use 'modex agents|sessions|workers|worktrees|term --json' for non-interactive scripting")
	}

	detailExplicit := false
	workspaceExplicit := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "detail":
			detailExplicit = true
		case "workspace":
			workspaceExplicit = true
		}
	})
	var lvl tui.DetailLevel
	switch strings.ToLower(strings.TrimSpace(*detail)) {
	case "", "vibe":
		lvl = tui.DetailVibe
	case "tech":
		lvl = tui.DetailTech
	default:
		return fmt.Errorf("invalid --detail %q; expected vibe or tech", *detail)
	}

	resolvedState, err := deps.stateDirFn(strings.TrimSpace(*stateDir))
	if err != nil {
		return err
	}

	resolvedHost := ""
	if rawHost := strings.TrimSpace(*hostID); rawHost != "" {
		resolveFn := deps.resolveHost
		if resolveFn == nil {
			resolveFn = defaultResolveTUIHost
		}
		resolvedHost, err = resolveFn(resolvedState, rawHost)
		if err != nil {
			return err
		}
	}

	tuiCtx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	return deps.runTUI(tuiCtx, tui.Options{
		Workspace:         *ws,
		WorkspaceExplicit: workspaceExplicit,
		StateDir:          resolvedState,
		ConfigPath:        tui.DefaultConfigPath(),
		HostID:            resolvedHost,
		ThreadID:          strings.TrimSpace(*threadID),
		AgentID:           strings.TrimSpace(*agentID),
		Detail:             lvl,
		DetailExplicit:     detailExplicit,
		AutoStartLocalHost: true,
		InTmux:             strings.TrimSpace(os.Getenv("TMUX")) != "",
	})
}
