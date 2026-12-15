package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/warmdev/modex/internal/doctor"
)

func runDoctorWithDeps(args []string, out io.Writer, deps doctor.Deps) error {
	f := flag.NewFlagSet("modex doctor", flag.ContinueOnError)
	f.SetOutput(out)
	var opts doctor.Options
	jsonOut := f.Bool("json", false, "Emit JSON report")
	f.StringVar(&opts.StateDir, "state-dir", "", "Override host supervisor state directory")
	f.StringVar(&opts.HostBinary, "host-binary", "", "Override modex-host executable path")
	f.StringVar(&opts.RelayConfig, "relay-config", "", "Override relay.json path")
	f.StringVar(&opts.CloudURL, "cloud-url", "", "Override Modex Cloud URL for /v1/ping probe")
	f.StringVar(&opts.Workspace, "workspace", "", "Workspace directory for runtime readiness probes")
	f.StringVar(&opts.CodexBin, "codex", "codex", "Codex CLI executable")
	f.StringVar(&opts.ClaudeBin, "claude", "claude", "Claude Code CLI executable")
	f.StringVar(&opts.OpenCodeBin, "opencode", "opencode", "OpenCode CLI executable")
	f.StringVar(&opts.AgyBin, "agy", "agy", "Antigravity CLI executable")
	f.BoolVar(&opts.NoNetwork, "no-network", false, "Skip remote HTTPS checks against Modex Cloud Relay")
	f.DurationVar(&opts.Timeout, "timeout", 15*time.Second, "Maximum overall doctor timeout")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments; use modex doctor --help")
	}

	report := doctor.RunWithDeps(context.Background(), opts, deps)
	if *jsonOut {
		if err := doctor.FormatJSON(out, report); err != nil {
			return err
		}
	} else {
		doctor.FormatText(out, report)
	}
	if report.Summary.Failed > 0 {
		return &cliExitError{code: 1}
	}
	return nil
}

func runDoctor(args []string, out io.Writer) error {
	return runDoctorWithDeps(args, out, doctor.Deps{})
}
