// Package cli implements Modex's scriptable (--json) and human-readable CLI
// subcommands over the multi-client modex-host supervisor Event Hub.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/charmbracelet/x/term"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/supervisor"
)

// Client is the minimal Hub transport consumed by CLI commands.
type Client interface {
	Ready() supervisor.HubReady
	Call(ctx context.Context, method string, params any) (json.RawMessage, error)
	Events() <-chan supervisor.HubEvent
	Done() <-chan struct{}
	Close() error
}

// Deps injects IO, terminal, and Hub dial dependencies for CLI execution and tests.
type Deps struct {
	Dial        func(ctx context.Context, stateDir string, opts supervisor.HubDialOptions) (Client, supervisor.Endpoint, error)
	Stdout      io.Writer
	Stderr      io.Writer
	Stdin       io.Reader
	Getwd       func() (string, error)
	IsTTY       func(f any) bool
	TermSize    func(f any) (int, int, error)
	MakeRaw     func(f any) (any, error)
	RestoreTerm func(f any, state any) error
}

func (d Deps) withDefaults() Deps {
	if d.Dial == nil {
		d.Dial = func(ctx context.Context, stateDir string, opts supervisor.HubDialOptions) (Client, supervisor.Endpoint, error) {
			return hubclient.DialLocal(ctx, stateDir, opts)
		}
	}
	if d.Stdout == nil {
		d.Stdout = os.Stdout
	}
	if d.Stderr == nil {
		d.Stderr = os.Stderr
	}
	if d.Stdin == nil {
		d.Stdin = os.Stdin
	}
	if d.Getwd == nil {
		d.Getwd = os.Getwd
	}
	if d.IsTTY == nil {
		d.IsTTY = func(v any) bool {
			f, ok := v.(*os.File)
			return ok && term.IsTerminal(f.Fd())
		}
	}
	if d.TermSize == nil {
		d.TermSize = func(v any) (int, int, error) {
			f, ok := v.(*os.File)
			if !ok {
				return 0, 0, errors.New("not an OS terminal file")
			}
			return term.GetSize(f.Fd())
		}
	}
	if d.MakeRaw == nil {
		d.MakeRaw = func(v any) (any, error) {
			f, ok := v.(*os.File)
			if !ok {
				return nil, errors.New("not an OS terminal file")
			}
			return term.MakeRaw(f.Fd())
		}
	}
	if d.RestoreTerm == nil {
		d.RestoreTerm = func(v any, st any) error {
			f, ok := v.(*os.File)
			state, sok := st.(*term.State)
			if !ok || !sok || state == nil {
				return nil
			}
			return term.Restore(f.Fd(), state)
		}
	}
	return d
}

// WriteHelp writes the grouped CLI & TUI command reference to w.
func WriteHelp(w io.Writer) {
	_, _ = fmt.Fprint(w, `Modex — cross-device AI coding agent cockpit

Usage:
  modex                        Launch interactive Modex TUI (TTY) or print help
  modex <command> [args...]    Run a subcommand

TUI & Sessions:
  modex tui [flags]            Open Borderless Bubble Tea TUI (--workspace, --thread, --agent, --detail vibe|tech, --native)
  modex ui [flags]             Launch local Modex Web/Desktop cockpit bridge (--listen, --workspace, --no-open)
  modex cli [flags]            Direct runtime/native CLI launcher (supports Claude --native and Codex --remote)
  modex agents [list|check]    Inspect installed agent runtimes and Zero-Trust readiness (--json)
  modex sessions <subcmd>      Manage chats: list, start, read, send (--attach --steer --wait), interrupt, status (alias: threads)

Worktrees & Workers:
  modex worktrees <subcmd>     Manage isolated Git worktrees: list, create, status, remove (alias: wt)
  modex workers <subcmd>       Orchestrate background agent workers: list, spawn (--worktree --wait), get, send, stop, cleanup (alias: wk)

Terminals & Events:
  modex term <subcmd>          Persistent host PTYs: list, create, read, write, resize, signal, close, attach (alias: pty)
  modex events [flags]         Stream real-time supervisor Hub events (--since, --filter, --ephemeral, --json)

Host, Pairing & Utilities:
  modex pair                   Print SSH/Relay pairing QR code
  modex service <subcmd>       Manage background modex-host service (install, start, stop, restart, reload, status)
  modex doctor                 Diagnose host & agent readiness
  modex cleanup                Inspect/prune local state storage
  modex upgrade                Check for or apply modex/modex-host updates
  modex --target <ssh-host>    Open authenticated SSH bridge stdio stream
`)
}

// Run executes a Hub-backed CLI subcommand (agents, sessions/threads, worktrees/wt,
// workers/wk, term/pty, events, or help).
func Run(ctx context.Context, args []string, deps Deps) error {
	deps = deps.withDefaults()
	if len(args) == 0 {
		WriteHelp(deps.Stdout)
		return nil
	}
	sub := args[0]
	rest := args[1:]
	var err error
	switch sub {
	case "help", "--help", "-h":
		WriteHelp(deps.Stdout)
		return nil
	case "agents":
		err = runAgents(ctx, rest, deps)
	case "sessions", "threads":
		err = runSessions(ctx, rest, deps)
	case "worktrees", "wt":
		err = runWorktrees(ctx, rest, deps)
	case "workers", "wk":
		err = runWorkers(ctx, rest, deps)
	case "term", "pty":
		err = runTerm(ctx, rest, deps)
	case "events":
		err = runEvents(ctx, rest, deps)
	default:
		return fmt.Errorf("unknown command %q; run 'modex help'", sub)
	}
	var helpErr helpError
	if errors.As(err, &helpErr) {
		_, _ = io.WriteString(deps.Stdout, helpErr.text)
		return nil
	}
	return err
}

// dialHub opens a local Hub connection with default CLI flags and non-ignored events when requested.
func dialHub(ctx context.Context, stateDir string, wantEvents bool, deps Deps) (Client, supervisor.Endpoint, error) {
	return deps.Dial(ctx, stateDir, supervisor.HubDialOptions{
		ClientKind:   "cli",
		CLI:          true,
		Heartbeat:    true,
		IgnoreEvents: !wantEvents,
	})
}

func resolveWorkspace(explicit string, deps Deps) (string, error) {
	trimmed := strings.TrimSpace(explicit)
	if trimmed != "" {
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return "", err
		}
		return filepath.Clean(abs), nil
	}
	cwd, err := deps.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.Clean(cwd), nil
}

type helpError struct {
	text string
}

func (e helpError) Error() string { return e.text }

// parseFlags reorders flags around positional args (up to "--") so users can place
// flags such as --json or --wait after positional IDs without flag.FlagSet stopping early.
func parseFlags(fs *flag.FlagSet, args []string, boolFlags map[string]bool) error {
	fs.SetOutput(io.Discard)
	reordered := reorderFlags(args, boolFlags)
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			var buf strings.Builder
			fs.SetOutput(&buf)
			fs.Usage()
			return helpError{text: buf.String()}
		}
		return err
	}
	return nil
}

func reorderFlags(args []string, boolFlags map[string]bool) []string {
	var flagsOut []string
	var posOut []string
	var afterDash []string
	sawDash := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			sawDash = true
			afterDash = args[i+1:]
			break
		}
		if len(a) > 1 && strings.HasPrefix(a, "-") {
			name := strings.TrimLeft(a, "-")
			if eqIdx := strings.IndexByte(name, '='); eqIdx >= 0 {
				flagsOut = append(flagsOut, a)
				continue
			}
			flagsOut = append(flagsOut, a)
			if !boolFlags[name] && name != "h" && name != "help" && i+1 < len(args) {
				flagsOut = append(flagsOut, args[i+1])
				i++
			}
			continue
		}
		posOut = append(posOut, a)
	}
	if !sawDash {
		return append(flagsOut, posOut...)
	}
	// Keep "--" right after parsed flags so flag.FlagSet consumes it and leaves
	// pre-"--" positionals and post-"--" literal arguments intact in fs.Args().
	out := make([]string, 0, len(flagsOut)+1+len(posOut)+len(afterDash))
	out = append(out, flagsOut...)
	out = append(out, "--")
	out = append(out, posOut...)
	out = append(out, afterDash...)
	return out
}

func writeJSON(w io.Writer, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(raw))
	return err
}

func writeRawJSON(w io.Writer, raw json.RawMessage) error {
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		_, werr := fmt.Fprintln(w, string(raw))
		return werr
	}
	return writeJSON(w, parsed)
}

func writeTable(w io.Writer, headers []string, rows [][]string) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if len(headers) > 0 {
		_, _ = fmt.Fprintln(tw, strings.Join(headers, "\t"))
	}
	for _, row := range rows {
		safe := make([]string, len(row))
		for i, col := range row {
			safe[i] = strings.ReplaceAll(hubclient.SanitizeTerminalText(col), "\n", " ")
		}
		_, _ = fmt.Fprintln(tw, strings.Join(safe, "\t"))
	}
	return tw.Flush()
}

func truncateText(s string, max int) string {
	s = strings.TrimSpace(hubclient.SanitizeTerminalText(s))
	s = strings.ReplaceAll(s, "\n", " ")
	runes := []rune(s)
	if max <= 0 || len(runes) <= max {
		return s
	}
	if max <= 1 {
		return "…"
	}
	return string(runes[:max-1]) + "…"
}

func boolString(v bool, yes, no string) string {
	if v {
		return yes
	}
	return no
}
