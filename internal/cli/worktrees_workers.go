package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/worker"
	"github.com/warmdev/modex/internal/worktree"
)

func runWorktrees(ctx context.Context, args []string, deps Deps) error {
	if len(args) == 0 {
		return errors.New("usage: modex worktrees <list|create|status|remove> [flags]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "help", "--help", "-h":
		_, _ = fmt.Fprintln(deps.Stdout, "Usage: modex worktrees <list|create|status|remove> [flags] [--json]")
		return nil
	case "list":
		fs := flag.NewFlagSet("modex worktrees list", flag.ContinueOnError)
		ws := fs.String("workspace", "", "Repository workspace directory")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"json": true}); err != nil {
			return err
		}
		cwd, err := resolveWorkspace(*ws, deps)
		if err != nil {
			return err
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "worktrees/list", map[string]any{"workspace": cwd})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		var res worktree.ListResult
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		if !res.IsRepo {
			_, err = fmt.Fprintf(deps.Stdout, "Not a Git repository (%s)\n", hubclient.SanitizeTerminalText(res.UnsupportedReason))
			return err
		}
		rows := make([][]string, 0, len(res.Worktrees))
		for _, wt := range res.Worktrees {
			id := firstNonEmpty(wt.WorktreeID, boolString(wt.Main, "main", "external"))
			state := boolString(wt.Dirty, "dirty", "clean")
			rows = append(rows, []string{id, firstNonEmpty(wt.Branch, wt.HeadOID), state, wt.Path})
		}
		return writeTable(deps.Stdout, []string{"WORKTREE_ID", "BRANCH", "STATE", "PATH"}, rows)

	case "create":
		fs := flag.NewFlagSet("modex worktrees create", flag.ContinueOnError)
		ws := fs.String("workspace", "", "Repository workspace directory")
		branch := fs.String("branch", "", "New branch name")
		baseRef := fs.String("base", "", "Base commit or branch ref")
		label := fs.String("label", "", "Human label")
		key := fs.String("key", "", "Idempotency key")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"json": true}); err != nil {
			return err
		}
		cwd, err := resolveWorkspace(*ws, deps)
		if err != nil {
			return err
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		params := map[string]any{"workspace": cwd}
		if strings.TrimSpace(*branch) != "" {
			params["branch"] = strings.TrimSpace(*branch)
		}
		if strings.TrimSpace(*baseRef) != "" {
			params["base_ref"] = strings.TrimSpace(*baseRef)
		}
		if strings.TrimSpace(*label) != "" {
			params["label"] = strings.TrimSpace(*label)
		}
		if strings.TrimSpace(*key) != "" {
			params["idempotency_key"] = strings.TrimSpace(*key)
		}
		raw, err := hc.Call(ctx, "worktrees/create", params)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		var out struct {
			Worktree worktree.WorktreeInfo `json:"worktree"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return err
		}
		_, err = fmt.Fprintf(deps.Stdout, "%s\t%s\t%s\n",
			hubclient.SanitizeTerminalText(out.Worktree.WorktreeID),
			hubclient.SanitizeTerminalText(out.Worktree.Branch),
			hubclient.SanitizeTerminalText(out.Worktree.Path),
		)
		return err

	case "status":
		fs := flag.NewFlagSet("modex worktrees status", flag.ContinueOnError)
		wtID := fs.String("id", "", "Worktree ID")
		path := fs.String("path", "", "Worktree path")
		ws := fs.String("workspace", "", "Workspace directory")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"json": true}); err != nil {
			return err
		}
		idVal := strings.TrimSpace(*wtID)
		pathVal := strings.TrimSpace(*path)
		if fs.NArg() > 0 && idVal == "" && pathVal == "" {
			arg := strings.TrimSpace(fs.Arg(0))
			if strings.HasPrefix(arg, "wt_") {
				idVal = arg
			} else {
				pathVal = arg
			}
		}
		params := map[string]any{}
		if idVal != "" {
			params["worktree_id"] = idVal
		} else if pathVal != "" {
			params["path"] = pathVal
		} else {
			cwd, err := resolveWorkspace(*ws, deps)
			if err != nil {
				return err
			}
			params["workspace"] = cwd
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "worktrees/status", params)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		var info worktree.WorktreeInfo
		if err := json.Unmarshal(raw, &info); err != nil {
			return err
		}
		_, err = fmt.Fprintf(deps.Stdout, "%s\t%s\t%s\tahead=%d\tbehind=%d\t%s\n",
			hubclient.SanitizeTerminalText(firstNonEmpty(info.WorktreeID, "-")),
			hubclient.SanitizeTerminalText(firstNonEmpty(info.Branch, info.HeadOID)),
			boolString(info.Dirty, "dirty", "clean"),
			info.Ahead,
			info.Behind,
			hubclient.SanitizeTerminalText(info.Path),
		)
		return err

	case "remove":
		fs := flag.NewFlagSet("modex worktrees remove", flag.ContinueOnError)
		force := fs.Bool("force", false, "Force removal even with uncommitted changes or open terminals")
		delBranch := fs.Bool("delete-branch", false, "Delete associated Git branch")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"force": true, "delete-branch": true, "json": true}); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: modex worktrees remove <worktree_id> [--force] [--delete-branch] [--json]")
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "worktrees/remove", map[string]any{
			"worktree_id":   strings.TrimSpace(fs.Arg(0)),
			"force":         *force,
			"delete_branch": *delBranch,
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		_, err = fmt.Fprintf(deps.Stdout, "Removed worktree %s\n", hubclient.SanitizeTerminalText(fs.Arg(0)))
		return err

	default:
		return fmt.Errorf("unknown worktrees subcommand %q", sub)
	}
}

func runWorkers(ctx context.Context, args []string, deps Deps) error {
	if len(args) == 0 {
		return errors.New("usage: modex workers <list|spawn|get|send|stop|cleanup> [flags]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "help", "--help", "-h":
		_, _ = fmt.Fprintln(deps.Stdout, "Usage: modex workers <list|spawn|get|send|stop|cleanup> [flags] [--json]")
		return nil
	case "list":
		fs := flag.NewFlagSet("modex workers list", flag.ContinueOnError)
		ws := fs.String("workspace", "", "Filter by workspace")
		status := fs.String("status", "", "Filter by status")
		agent := fs.String("agent", "", "Filter by agent runtime")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"json": true}); err != nil {
			return err
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		params := map[string]any{}
		if strings.TrimSpace(*ws) != "" {
			params["workspace"] = strings.TrimSpace(*ws)
		}
		if strings.TrimSpace(*status) != "" {
			params["status"] = strings.TrimSpace(*status)
		}
		if strings.TrimSpace(*agent) != "" {
			params["agent"] = strings.TrimSpace(*agent)
		}
		raw, err := hc.Call(ctx, "workers/list", params)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		var res struct {
			Workers []worker.Record `json:"workers"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		rows := make([][]string, 0, len(res.Workers))
		for _, w := range res.Workers {
			rows = append(rows, []string{
				w.ID,
				w.Agent,
				firstNonEmpty(w.Role, "-"),
				w.Status,
				firstNonEmpty(w.WorktreeBranch, "-"),
				truncateText(firstNonEmpty(w.OutputPreview, w.Prompt), 44),
			})
		}
		return writeTable(deps.Stdout, []string{"WORKER_ID", "AGENT", "ROLE", "STATUS", "BRANCH", "PREVIEW"}, rows)

	case "spawn":
		fs := flag.NewFlagSet("modex workers spawn", flag.ContinueOnError)
		agent := fs.String("agent", "", "Agent runtime ID (required)")
		promptFlag := fs.String("prompt", "", "Initial prompt (use '-' for stdin)")
		ws := fs.String("workspace", "", "Workspace directory")
		wt := fs.Bool("worktree", false, "Create isolated Git worktree")
		wtID := fs.String("worktree-id", "", "Existing managed worktree ID")
		branch := fs.String("branch", "", "Branch name when --worktree is set")
		baseRef := fs.String("base", "", "Base ref when --worktree is set")
		role := fs.String("role", "", "Worker role label")
		title := fs.String("title", "", "Worker title")
		model := fs.String("model", "", "Model ID override")
		effort := fs.String("effort", "", "Thinking/reasoning effort")
		permMode := fs.String("permission-mode", "", "Permission mode")
		projectID := fs.String("project-id", "", "Associated Modex project ID")
		parentConv := fs.String("parent", "", "Parent conversation ID")
		wait := fs.Bool("wait", false, "Wait until worker reaches a terminal status")
		timeout := fs.Duration("timeout", 10*time.Minute, "Wait timeout")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"worktree": true, "wait": true, "json": true}); err != nil {
			return err
		}
		if strings.TrimSpace(*agent) == "" {
			return errors.New("--agent is required")
		}
		prompt, err := resolvePromptFlagOrPositional(*promptFlag, fs.Args(), deps.Stdin)
		if err != nil {
			return err
		}
		cwd, err := resolveWorkspace(*ws, deps)
		if err != nil {
			return err
		}
		hc, _, err := dialHub(ctx, *stateDir, *wait, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		params := map[string]any{
			"agent":     strings.TrimSpace(*agent),
			"prompt":    prompt,
			"workspace": cwd,
		}
		if *wt {
			params["worktree"] = true
		}
		if strings.TrimSpace(*wtID) != "" {
			params["worktree_id"] = strings.TrimSpace(*wtID)
		}
		if strings.TrimSpace(*branch) != "" {
			params["branch"] = strings.TrimSpace(*branch)
		}
		if strings.TrimSpace(*baseRef) != "" {
			params["base_ref"] = strings.TrimSpace(*baseRef)
		}
		if strings.TrimSpace(*role) != "" {
			params["role"] = strings.TrimSpace(*role)
		}
		if strings.TrimSpace(*title) != "" {
			params["title"] = strings.TrimSpace(*title)
		}
		if strings.TrimSpace(*model) != "" {
			params["model"] = strings.TrimSpace(*model)
		}
		if strings.TrimSpace(*effort) != "" {
			params["effort"] = strings.TrimSpace(*effort)
		}
		if strings.TrimSpace(*permMode) != "" {
			params["permission_mode"] = strings.TrimSpace(*permMode)
		}
		if strings.TrimSpace(*projectID) != "" {
			params["project_id"] = strings.TrimSpace(*projectID)
		}
		if strings.TrimSpace(*parentConv) != "" {
			params["parent_conversation_id"] = strings.TrimSpace(*parentConv)
		}

		raw, err := hc.Call(ctx, "workers/spawn", params)
		if err != nil {
			return err
		}
		var spawned struct {
			Worker worker.Record `json:"worker"`
		}
		if err := json.Unmarshal(raw, &spawned); err != nil {
			return err
		}
		rec := spawned.Worker
		if *wait && rec.IsActive() {
			rec, err = waitForWorker(ctx, hc, rec.ID, *timeout)
			if err != nil {
				return err
			}
		}
		if *jsonOut {
			_ = writeJSON(deps.Stdout, map[string]any{"worker": rec})
		} else {
			_, _ = fmt.Fprintf(deps.Stdout, "%s\t%s\t%s\n%s\n",
				hubclient.SanitizeTerminalText(rec.ID),
				hubclient.SanitizeTerminalText(rec.Status),
				hubclient.SanitizeTerminalText(rec.EffectiveWorkspace),
				hubclient.SanitizeTerminalText(rec.OutputPreview),
			)
		}
		if rec.Status == worker.StatusFailed {
			return errors.New(firstNonEmpty(rec.LastError, "worker failed"))
		}
		return nil

	case "get":
		fs := flag.NewFlagSet("modex workers get", flag.ContinueOnError)
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"json": true}); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: modex workers get <worker_id> [--json]")
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "workers/get", map[string]any{"worker_id": strings.TrimSpace(fs.Arg(0))})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		var res struct {
			Worker worker.Record `json:"worker"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		w := res.Worker
		_, err = fmt.Fprintf(deps.Stdout, "%s (%s) status=%s workspace=%s\n%s\n",
			hubclient.SanitizeTerminalText(w.ID),
			hubclient.SanitizeTerminalText(w.Agent),
			hubclient.SanitizeTerminalText(w.Status),
			hubclient.SanitizeTerminalText(w.EffectiveWorkspace),
			hubclient.SanitizeTerminalText(w.OutputPreview),
		)
		return err

	case "send":
		fs := flag.NewFlagSet("modex workers send", flag.ContinueOnError)
		promptFlag := fs.String("prompt", "", "Follow-up prompt")
		steer := fs.Bool("steer", false, "Steer active worker turn")
		model := fs.String("model", "", "Model override")
		effort := fs.String("effort", "", "Effort override")
		wait := fs.Bool("wait", false, "Wait until worker completes")
		timeout := fs.Duration("timeout", 10*time.Minute, "Wait timeout")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"steer": true, "wait": true, "json": true}); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("usage: modex workers send <worker_id> [<prompt...>] [flags]")
		}
		workerID := strings.TrimSpace(fs.Arg(0))
		prompt, err := resolvePromptFlagOrPositional(*promptFlag, fs.Args()[1:], deps.Stdin)
		if err != nil {
			return err
		}
		hc, _, err := dialHub(ctx, *stateDir, *wait, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		params := map[string]any{
			"worker_id": workerID,
			"prompt":    prompt,
			"steer":     *steer,
		}
		if strings.TrimSpace(*model) != "" {
			params["model"] = strings.TrimSpace(*model)
		}
		if strings.TrimSpace(*effort) != "" {
			params["effort"] = strings.TrimSpace(*effort)
		}
		raw, err := hc.Call(ctx, "workers/send", params)
		if err != nil {
			return err
		}
		var sent struct {
			Worker worker.Record `json:"worker"`
		}
		if err := json.Unmarshal(raw, &sent); err != nil {
			return err
		}
		rec := sent.Worker
		if *wait && rec.IsActive() {
			rec, err = waitForWorker(ctx, hc, rec.ID, *timeout)
			if err != nil {
				return err
			}
		}
		if *jsonOut {
			_ = writeJSON(deps.Stdout, map[string]any{"worker": rec})
		} else {
			_, _ = fmt.Fprintf(deps.Stdout, "%s\t%s\n%s\n",
				hubclient.SanitizeTerminalText(rec.ID),
				hubclient.SanitizeTerminalText(rec.Status),
				hubclient.SanitizeTerminalText(rec.OutputPreview),
			)
		}
		if rec.Status == worker.StatusFailed {
			return errors.New(firstNonEmpty(rec.LastError, "worker failed"))
		}
		return nil

	case "stop":
		fs := flag.NewFlagSet("modex workers stop", flag.ContinueOnError)
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"json": true}); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: modex workers stop <worker_id> [--json]")
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "workers/stop", map[string]any{"worker_id": strings.TrimSpace(fs.Arg(0))})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		_, err = fmt.Fprintf(deps.Stdout, "Stopped worker %s\n", hubclient.SanitizeTerminalText(fs.Arg(0)))
		return err

	case "cleanup":
		fs := flag.NewFlagSet("modex workers cleanup", flag.ContinueOnError)
		rmWT := fs.Bool("remove-worktree", false, "Remove worker's managed worktree")
		delBranch := fs.Bool("delete-branch", false, "Delete worker worktree branch")
		force := fs.Bool("force", false, "Force worktree/terminal cleanup")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"remove-worktree": true, "delete-branch": true, "force": true, "json": true}); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: modex workers cleanup <worker_id> [--remove-worktree] [--delete-branch] [--force] [--json]")
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "workers/cleanup", map[string]any{
			"worker_id":       strings.TrimSpace(fs.Arg(0)),
			"remove_worktree": *rmWT,
			"delete_branch":   *delBranch,
			"force":           *force,
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		_, err = fmt.Fprintf(deps.Stdout, "Cleaned worker %s\n", hubclient.SanitizeTerminalText(fs.Arg(0)))
		return err

	default:
		return fmt.Errorf("unknown workers subcommand %q", sub)
	}
}

func resolvePromptFlagOrPositional(promptFlag string, tail []string, stdin io.Reader) (string, error) {
	if promptFlag == "-" {
		raw, err := io.ReadAll(io.LimitReader(stdin, 512*1024))
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(string(raw)) == "" {
			return "", errors.New("prompt cannot be empty")
		}
		return string(raw), nil
	}
	if strings.TrimSpace(promptFlag) != "" {
		return promptFlag, nil
	}
	if len(tail) > 0 {
		joined := strings.TrimSpace(strings.Join(tail, " "))
		if joined != "" {
			return joined, nil
		}
	}
	return "", errors.New("prompt is required (pass --prompt or positional prompt)")
}

func waitForWorker(ctx context.Context, hc Client, workerID string, timeout time.Duration) (worker.Record, error) {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Re-fetch once in case a fast worker completed before our event subscription drained.
	if raw, err := hc.Call(waitCtx, "workers/get", map[string]any{"worker_id": workerID}); err == nil {
		var cur struct {
			Worker worker.Record `json:"worker"`
		}
		if json.Unmarshal(raw, &cur) == nil && cur.Worker.ID == workerID && !cur.Worker.IsActive() {
			return cur.Worker, nil
		}
	}

	for {
		select {
		case <-waitCtx.Done():
			return worker.Record{}, waitCtx.Err()
		case <-hc.Done():
			return worker.Record{}, errors.New("supervisor disconnected while waiting for worker")
		case ev, ok := <-hc.Events():
			if !ok {
				return worker.Record{}, errors.New("event stream closed while waiting for worker")
			}
			if ev.Event != "worker/updated" {
				continue
			}
			var p struct {
				Worker worker.Record `json:"worker"`
			}
			if json.Unmarshal(ev.Params, &p) == nil && p.Worker.ID == workerID && !p.Worker.IsActive() {
				return p.Worker, nil
			}
		}
	}
}
