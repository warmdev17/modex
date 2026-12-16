package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/hubclient"
)

func runAgents(ctx context.Context, args []string, deps Deps) error {
	sub := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		args = args[1:]
	}
	switch sub {
	case "help", "--help", "-h":
		_, _ = fmt.Fprintln(deps.Stdout, "Usage: modex agents [list|check <agent>] [--workspace dir] [--state-dir dir] [--json]")
		return nil
	case "list":
		fs := flag.NewFlagSet("modex agents list", flag.ContinueOnError)
		ws := fs.String("workspace", "", "Workspace directory")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, args, map[string]bool{"json": true}); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return fmt.Errorf("unexpected arguments: %v", fs.Args())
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

		raw, err := hc.Call(ctx, "agents/list", map[string]any{"workspace": cwd})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		var res struct {
			Data []struct {
				ID           string   `json:"id"`
				Label        string   `json:"label"`
				Ready        bool     `json:"ready"`
				Reason       string   `json:"reason"`
				AuthSummary  string   `json:"auth_summary"`
				Capabilities []string `json:"capabilities"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		rows := make([][]string, 0, len(res.Data))
		for _, a := range res.Data {
			detail := a.AuthSummary
			if !a.Ready && a.Reason != "" {
				detail = a.Reason
			}
			rows = append(rows, []string{
				a.ID,
				a.Label,
				boolString(a.Ready, "ready", "unavailable"),
				truncateText(detail, 64),
			})
		}
		return writeTable(deps.Stdout, []string{"AGENT", "LABEL", "STATUS", "DETAIL"}, rows)

	case "check":
		fs := flag.NewFlagSet("modex agents check", flag.ContinueOnError)
		ws := fs.String("workspace", "", "Workspace directory")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, args, map[string]bool{"json": true}); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: modex agents check <agent> [--workspace dir] [--json]")
		}
		agentID := strings.TrimSpace(fs.Arg(0))
		cwd, err := resolveWorkspace(*ws, deps)
		if err != nil {
			return err
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "cli/agents/check", map[string]any{"workspace": cwd, "agent": agentID})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		var res struct {
			Data []struct {
				ID     string `json:"id"`
				Label  string `json:"label"`
				Ready  bool   `json:"ready"`
				Reason string `json:"reason"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &res); err != nil || len(res.Data) == 0 {
			return errors.New("invalid agent check response")
		}
		a := res.Data[0]
		_, err = fmt.Fprintf(deps.Stdout, "%s (%s): %s %s\n",
			hubclient.SanitizeTerminalText(a.ID),
			hubclient.SanitizeTerminalText(a.Label),
			boolString(a.Ready, "ready", "unavailable"),
			hubclient.SanitizeTerminalText(a.Reason),
		)
		return err

	default:
		return fmt.Errorf("unknown agents subcommand %q; expected list or check", sub)
	}
}

func runSessions(ctx context.Context, args []string, deps Deps) error {
	if len(args) == 0 {
		return errors.New("usage: modex sessions <list|start|read|send|interrupt|status> [flags]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "help", "--help", "-h":
		_, _ = fmt.Fprintln(deps.Stdout, "Usage: modex sessions <list|start|read|send|interrupt|status> [flags] [--json]")
		return nil
	case "list":
		return runSessionsList(ctx, rest, deps)
	case "start":
		return runSessionsStart(ctx, rest, deps)
	case "read":
		return runSessionsRead(ctx, rest, deps)
	case "send":
		return runSessionsSend(ctx, rest, deps)
	case "interrupt", "stop":
		return runSessionsInterrupt(ctx, rest, deps)
	case "status":
		return runSessionsStatus(ctx, rest, deps)
	default:
		return fmt.Errorf("unknown sessions subcommand %q", sub)
	}
}

func runSessionsList(ctx context.Context, args []string, deps Deps) error {
	fs := flag.NewFlagSet("modex sessions list", flag.ContinueOnError)
	agent := fs.String("agent", "", "Filter by runtime ID (codex, claude, antigravity, opencode)")
	ws := fs.String("workspace", "", "Workspace directory")
	cursor := fs.String("cursor", "", "Pagination cursor (requires --agent)")
	limit := fs.Int("limit", 20, "Page size")
	stateDir := fs.String("state-dir", "", "Supervisor state directory")
	jsonOut := fs.Bool("json", false, "Output JSON")
	if err := parseFlags(fs, args, map[string]bool{"json": true}); err != nil {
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

	type sessionItem struct {
		ID        string `json:"id"`
		Agent     string `json:"agent,omitempty"`
		Name      string `json:"name,omitempty"`
		Preview   string `json:"preview,omitempty"`
		Workspace string `json:"workspace,omitempty"`
		CWD       string `json:"cwd,omitempty"`
		Active    bool   `json:"active_turn,omitempty"`
	}
	if strings.TrimSpace(*agent) != "" {
		params := map[string]any{"agent": strings.TrimSpace(*agent), "workspace": cwd, "limit": *limit}
		if *cursor != "" {
			params["cursor"] = *cursor
		}
		raw, err := hc.Call(ctx, "threads/list", params)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		var page struct {
			Data []sessionItem `json:"data"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		rows := make([][]string, 0, len(page.Data))
		for _, s := range page.Data {
			title := firstNonEmpty(s.Name, s.Preview, "Untitled")
			wsPath := firstNonEmpty(s.Workspace, s.CWD, cwd)
			rows = append(rows, []string{s.ID, firstNonEmpty(s.Agent, *agent), truncateText(title, 48), wsPath})
		}
		return writeTable(deps.Stdout, []string{"THREAD_ID", "AGENT", "TITLE", "WORKSPACE"}, rows)
	}

	agentsRaw, err := hc.Call(ctx, "agents/list", map[string]any{"workspace": cwd})
	if err != nil {
		return err
	}
	var agList struct {
		Data []struct {
			ID    string `json:"id"`
			Ready bool   `json:"ready"`
		} `json:"data"`
	}
	if err := json.Unmarshal(agentsRaw, &agList); err != nil {
		return err
	}
	var combined []sessionItem
	var warnings []string
	for _, ag := range agList.Data {
		if !ag.Ready {
			continue
		}
		raw, cerr := hc.Call(ctx, "threads/list", map[string]any{"agent": ag.ID, "workspace": cwd, "limit": *limit})
		if cerr != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", ag.ID, cerr))
			continue
		}
		var page struct {
			Data []sessionItem `json:"data"`
		}
		if json.Unmarshal(raw, &page) == nil {
			for i := range page.Data {
				if page.Data[i].Agent == "" {
					page.Data[i].Agent = ag.ID
				}
				combined = append(combined, page.Data[i])
			}
		}
	}
	if *jsonOut {
		return writeJSON(deps.Stdout, map[string]any{"data": combined, "warnings": warnings})
	}
	rows := make([][]string, 0, len(combined))
	for _, s := range combined {
		title := firstNonEmpty(s.Name, s.Preview, "Untitled")
		wsPath := firstNonEmpty(s.Workspace, s.CWD, cwd)
		rows = append(rows, []string{s.ID, s.Agent, truncateText(title, 48), wsPath})
	}
	return writeTable(deps.Stdout, []string{"THREAD_ID", "AGENT", "TITLE", "WORKSPACE"}, rows)
}

func runSessionsStart(ctx context.Context, args []string, deps Deps) error {
	fs := flag.NewFlagSet("modex sessions start", flag.ContinueOnError)
	agent := fs.String("agent", "", "Runtime ID (codex, claude, antigravity, opencode)")
	ws := fs.String("workspace", "", "Workspace directory")
	model := fs.String("model", "", "Optional model override")
	effort := fs.String("effort", "", "Optional reasoning/thinking effort")
	mode := fs.String("mode", "", "Optional initial mode")
	projectID := fs.String("project-id", "", "Optional project ID")
	standalone := fs.Bool("standalone", false, "Start standalone conversation")
	stateDir := fs.String("state-dir", "", "Supervisor state directory")
	jsonOut := fs.Bool("json", false, "Output JSON")
	if err := parseFlags(fs, args, map[string]bool{"standalone": true, "json": true}); err != nil {
		return err
	}
	if strings.TrimSpace(*agent) == "" {
		return errors.New("--agent is required")
	}
	cwd, err := resolveWorkspace(*ws, deps)
	if err != nil {
		return err
	}
	params := map[string]any{"agent": strings.TrimSpace(*agent)}
	if *standalone {
		params["standalone"] = true
	} else {
		params["workspace"] = cwd
	}
	if strings.TrimSpace(*model) != "" {
		params["model"] = strings.TrimSpace(*model)
	}
	if strings.TrimSpace(*effort) != "" {
		params["effort"] = strings.TrimSpace(*effort)
	}
	if strings.TrimSpace(*mode) != "" {
		params["mode"] = strings.TrimSpace(*mode)
	}
	if strings.TrimSpace(*projectID) != "" {
		params["project_id"] = strings.TrimSpace(*projectID)
	}

	hc, _, err := dialHub(ctx, *stateDir, false, deps)
	if err != nil {
		return err
	}
	defer hc.Close()

	if _, hasModel := params["model"]; !hasModel && !*standalone {
		if agentsRaw, aerr := hc.Call(ctx, "agents/list", map[string]any{"workspace": cwd}); aerr == nil {
			var agRes struct {
				Data []struct {
					ID           string   `json:"id"`
					Capabilities []string `json:"capabilities"`
				} `json:"data"`
			}
			if json.Unmarshal(agentsRaw, &agRes) == nil {
				for _, ag := range agRes.Data {
					if ag.ID != strings.TrimSpace(*agent) {
						continue
					}
					needsStartModel := false
					for _, c := range ag.Capabilities {
						if c == "requires_start_model" {
							needsStartModel = true
							break
						}
					}
					if needsStartModel {
						if modelsRaw, merr := hc.Call(ctx, "models/list", map[string]any{"agent": ag.ID, "workspace": cwd}); merr == nil {
							var ml struct {
								Data []struct {
									ID        string `json:"id"`
									IsDefault bool   `json:"isDefault"`
								} `json:"data"`
							}
							if json.Unmarshal(modelsRaw, &ml) == nil && len(ml.Data) > 0 {
								picked := ml.Data[0].ID
								for _, md := range ml.Data {
									if md.IsDefault && md.ID != "" {
										picked = md.ID
										break
									}
								}
								if picked != "" {
									params["model"] = picked
								}
							}
						}
					}
					break
				}
			}
		}
	}

	raw, err := hc.Call(ctx, "threads/start", params)
	if err != nil {
		return err
	}
	if *jsonOut {
		return writeRawJSON(deps.Stdout, raw)
	}
	var started struct {
		Thread struct {
			ID             string `json:"id"`
			ConversationID string `json:"conversation_id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(raw, &started); err != nil {
		return err
	}
	_, err = fmt.Fprintf(deps.Stdout, "Started session %s (conversation %s)\n",
		hubclient.SanitizeTerminalText(started.Thread.ID),
		hubclient.SanitizeTerminalText(firstNonEmpty(started.Thread.ConversationID, "-")),
	)
	return err
}

func runSessionsRead(ctx context.Context, args []string, deps Deps) error {
	fs := flag.NewFlagSet("modex sessions read", flag.ContinueOnError)
	ws := fs.String("workspace", "", "Workspace directory")
	cursor := fs.String("cursor", "", "Pagination cursor")
	limit := fs.Int("limit", 30, "Maximum messages to load")
	stateDir := fs.String("state-dir", "", "Supervisor state directory")
	jsonOut := fs.Bool("json", false, "Output JSON")
	if err := parseFlags(fs, args, map[string]bool{"json": true}); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: modex sessions read <thread_id> [flags]")
	}
	threadID := strings.TrimSpace(fs.Arg(0))
	cwd, err := resolveWorkspace(*ws, deps)
	if err != nil {
		return err
	}
	hc, _, err := dialHub(ctx, *stateDir, false, deps)
	if err != nil {
		return err
	}
	defer hc.Close()

	params := map[string]any{"thread_id": threadID, "workspace": cwd, "include_turns": true, "limit": *limit}
	if *cursor != "" {
		params["cursor"] = *cursor
	}
	raw, err := hc.Call(ctx, "threads/read", params)
	if err != nil {
		return err
	}
	if *jsonOut {
		return writeRawJSON(deps.Stdout, raw)
	}
	var res struct {
		Messages []struct {
			Role string `json:"role"`
			Text string `json:"text"`
		} `json:"messages"`
		Active bool `json:"active_turn"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	for _, m := range res.Messages {
		if strings.TrimSpace(m.Text) == "" {
			continue
		}
		_, _ = fmt.Fprintf(deps.Stdout, "[%s]\n%s\n\n",
			hubclient.SanitizeTerminalText(m.Role),
			hubclient.SanitizeTerminalText(m.Text),
		)
	}
	if res.Active {
		_, _ = fmt.Fprintln(deps.Stdout, "(active turn in progress)")
	}
	return nil
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return errors.New("--attach path cannot be empty")
	}
	*s = append(*s, trimmed)
	return nil
}

func inspectCLIAttachment(cwd, raw string) (map[string]string, error) {
	p := strings.TrimSpace(raw)
	if len(p) >= 2 && ((p[0] == '\'' && p[len(p)-1] == '\'') || (p[0] == '"' && p[len(p)-1] == '"')) {
		p = strings.TrimSpace(p[1 : len(p)-1])
	}
	if p == "" {
		return nil, errors.New("empty attachment path")
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) && cwd != "" {
		p = filepath.Join(cwd, p)
	}
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) || len(p) > 32768 || strings.ContainsAny(p, "\r\n\x00") {
		return nil, fmt.Errorf("invalid attachment path %q", raw)
	}
	f, err := hoststate.OpenRegularNoFollow(p)
	if err != nil {
		return nil, fmt.Errorf("attachment unavailable (%q): %w", p, err)
	}
	info, serr := f.Stat()
	if serr != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("attachment must be a regular file: %s", p)
	}
	var head [512]byte
	n, rerr := io.ReadFull(f, head[:])
	_ = f.Close()
	if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("attachment unreadable (%q): %w", p, rerr)
	}
	kind := "file"
	maxBytes := int64(100 * 1024 * 1024)
	switch http.DetectContentType(head[:n]) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		kind = "image"
		maxBytes = 20 * 1024 * 1024
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("attachment %s exceeds size limit (%d bytes)", filepath.Base(p), maxBytes)
	}
	return map[string]string{"path": p, "kind": kind}, nil
}

func runSessionsSend(ctx context.Context, args []string, deps Deps) error {
	fs := flag.NewFlagSet("modex sessions send", flag.ContinueOnError)
	ws := fs.String("workspace", "", "Workspace directory")
	steer := fs.Bool("steer", false, "Steer an active turn instead of starting a new turn")
	turnID := fs.String("turn-id", "", "Active turn ID when steering")
	model := fs.String("model", "", "Optional model override")
	effort := fs.String("effort", "", "Optional effort override")
	var attachPaths stringSliceFlag
	fs.Var(&attachPaths, "attach", "Attach image or file path (repeatable, up to 8)")
	wait := fs.Bool("wait", false, "Wait for turn completion and stream deltas")
	timeout := fs.Duration("timeout", 5*time.Minute, "Wait timeout")
	stateDir := fs.String("state-dir", "", "Supervisor state directory")
	jsonOut := fs.Bool("json", false, "Output JSON")
	if err := parseFlags(fs, args, map[string]bool{"steer": true, "wait": true, "json": true}); err != nil {
		return err
	}
	if fs.NArg() == 0 || (fs.NArg() < 2 && len(attachPaths) == 0) {
		return errors.New("usage: modex sessions send <thread_id> <prompt...> [--attach <path>] [flags]")
	}
	if len(attachPaths) > 8 {
		return errors.New("too many --attach flags; select up to 8 files")
	}
	threadID := strings.TrimSpace(fs.Arg(0))
	prompt := ""
	if fs.NArg() >= 2 {
		prompt = strings.Join(fs.Args()[1:], " ")
	}
	cwd, err := resolveWorkspace(*ws, deps)
	if err != nil {
		return err
	}
	var attachments []map[string]string
	for _, ap := range attachPaths {
		att, aerr := inspectCLIAttachment(cwd, ap)
		if aerr != nil {
			return aerr
		}
		attachments = append(attachments, att)
	}
	hc, _, err := dialHub(ctx, *stateDir, *wait, deps)
	if err != nil {
		return err
	}
	defer hc.Close()

	method := "turn/start"
	params := map[string]any{"thread_id": threadID, "workspace": cwd, "text": prompt}
	if len(attachments) > 0 {
		params["attachments"] = attachments
	}
	if *steer {
		method = "turn/steer"
		if strings.TrimSpace(*turnID) != "" {
			params["turn_id"] = strings.TrimSpace(*turnID)
		} else {
			readRaw, rerr := hc.Call(ctx, "threads/read", map[string]any{
				"thread_id":     threadID,
				"workspace":     cwd,
				"include_turns": true,
				"limit":         1,
			})
			if rerr != nil {
				return fmt.Errorf("failed resolving active turn_id: %w", rerr)
			}
			var r struct {
				ActiveID string `json:"active_turn_id"`
			}
			if err := json.Unmarshal(readRaw, &r); err != nil {
				return fmt.Errorf("failed decoding threads/read response: %w", err)
			}
			if strings.TrimSpace(r.ActiveID) == "" {
				return errors.New("no active turn to steer (pass --turn-id if known)")
			}
			params["turn_id"] = r.ActiveID
		}
	}
	if strings.TrimSpace(*model) != "" {
		params["model"] = strings.TrimSpace(*model)
	}
	if strings.TrimSpace(*effort) != "" {
		params["effort"] = strings.TrimSpace(*effort)
	}

	raw, err := hc.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if !*wait {
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		_, err = fmt.Fprintf(deps.Stdout, "Dispatched %s to %s\n", method, hubclient.SanitizeTerminalText(threadID))
		return err
	}

	var started struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(raw, &started)
	activeTurnID := started.Turn.ID

	waitCtx, cancelWait := context.WithTimeout(ctx, *timeout)
	defer cancelWait()

	var textBuf strings.Builder
	for {
		select {
		case <-waitCtx.Done():
			return waitCtx.Err()
		case <-hc.Done():
			return errors.New("supervisor disconnected while waiting for turn completion")
		case ev, ok := <-hc.Events():
			if !ok {
				return errors.New("event stream closed while waiting for turn completion")
			}
			var p struct {
				ThreadID string `json:"threadId"`
				Thread   string `json:"thread_id"`
				TurnID   string `json:"turnId"`
				Delta    string `json:"delta"`
				Turn     struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"turn"`
				Item struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"item"`
			}
			if json.Unmarshal(ev.Params, &p) != nil {
				continue
			}
			evThread := firstNonEmpty(p.ThreadID, p.Thread)
			if evThread != "" && evThread != threadID {
				continue
			}
			switch ev.Event {
			case "turn/started":
				if activeTurnID == "" {
					activeTurnID = firstNonEmpty(p.Turn.ID, p.TurnID)
				}
			case "item/agentMessage/delta":
				if p.Delta != "" {
					textBuf.WriteString(p.Delta)
					if !*jsonOut {
						_, _ = fmt.Fprint(deps.Stdout, hubclient.SanitizeTerminalText(p.Delta))
					}
				}
			case "item/completed":
				if p.Item.Type == "agentMessage" && p.Item.Text != "" && textBuf.Len() == 0 {
					textBuf.WriteString(p.Item.Text)
					if !*jsonOut {
						_, _ = fmt.Fprint(deps.Stdout, hubclient.SanitizeTerminalText(p.Item.Text))
					}
				}
			case "turn/completed":
				tid := firstNonEmpty(p.Turn.ID, p.TurnID)
				if activeTurnID != "" && tid != "" && tid != activeTurnID {
					continue
				}
				status := firstNonEmpty(p.Turn.Status, "completed")
				if *jsonOut {
					_ = writeJSON(deps.Stdout, map[string]any{
						"thread_id": threadID,
						"turn_id":   firstNonEmpty(tid, activeTurnID),
						"status":    status,
						"text":      textBuf.String(),
					})
				} else if textBuf.Len() > 0 {
					_, _ = fmt.Fprintln(deps.Stdout)
				}
				if status == "failed" {
					return errors.New("turn failed")
				}
				return nil
			}
		}
	}
}

func runSessionsInterrupt(ctx context.Context, args []string, deps Deps) error {
	fs := flag.NewFlagSet("modex sessions interrupt", flag.ContinueOnError)
	ws := fs.String("workspace", "", "Workspace directory")
	turnID := fs.String("turn-id", "", "Active turn ID")
	stateDir := fs.String("state-dir", "", "Supervisor state directory")
	jsonOut := fs.Bool("json", false, "Output JSON")
	if err := parseFlags(fs, args, map[string]bool{"json": true}); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: modex sessions interrupt <thread_id> [flags]")
	}
	threadID := strings.TrimSpace(fs.Arg(0))
	cwd, err := resolveWorkspace(*ws, deps)
	if err != nil {
		return err
	}
	hc, _, err := dialHub(ctx, *stateDir, false, deps)
	if err != nil {
		return err
	}
	defer hc.Close()

	tid := strings.TrimSpace(*turnID)
	if tid == "" {
		readRaw, rerr := hc.Call(ctx, "threads/read", map[string]any{
			"thread_id":     threadID,
			"workspace":     cwd,
			"include_turns": true,
			"limit":         1,
		})
		if rerr != nil {
			return fmt.Errorf("failed resolving active turn_id: %w", rerr)
		}
		var r struct {
			ActiveID string `json:"active_turn_id"`
		}
		if err := json.Unmarshal(readRaw, &r); err != nil {
			return fmt.Errorf("failed decoding threads/read response: %w", err)
		}
		if strings.TrimSpace(r.ActiveID) == "" {
			return errors.New("no active turn to interrupt (pass --turn-id if known)")
		}
		tid = r.ActiveID
	}
	params := map[string]any{"thread_id": threadID, "workspace": cwd, "turn_id": tid}
	raw, err := hc.Call(ctx, "turn/interrupt", params)
	if err != nil {
		return err
	}
	if *jsonOut {
		return writeRawJSON(deps.Stdout, raw)
	}
	_, err = fmt.Fprintf(deps.Stdout, "Interrupted %s\n", hubclient.SanitizeTerminalText(threadID))
	return err
}

func runSessionsStatus(ctx context.Context, args []string, deps Deps) error {
	fs := flag.NewFlagSet("modex sessions status", flag.ContinueOnError)
	ws := fs.String("workspace", "", "Workspace directory")
	force := fs.Bool("force-reload", false, "Force runtime reload of status/options")
	stateDir := fs.String("state-dir", "", "Supervisor state directory")
	jsonOut := fs.Bool("json", false, "Output JSON")
	if err := parseFlags(fs, args, map[string]bool{"force-reload": true, "json": true}); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: modex sessions status <thread_id> [flags]")
	}
	threadID := strings.TrimSpace(fs.Arg(0))
	cwd, err := resolveWorkspace(*ws, deps)
	if err != nil {
		return err
	}
	hc, _, err := dialHub(ctx, *stateDir, false, deps)
	if err != nil {
		return err
	}
	defer hc.Close()

	params := map[string]any{"thread_id": threadID, "workspace": cwd}
	if *force {
		params["force_reload"] = true
	}
	raw, err := hc.Call(ctx, "threads/status", params)
	if err != nil {
		return err
	}
	if *jsonOut {
		return writeRawJSON(deps.Stdout, raw)
	}
	return printSessionStatusText(deps.Stdout, threadID, raw)
}

func printSessionStatusText(w io.Writer, threadID string, raw json.RawMessage) error {
	var parsed struct {
		Session struct {
			Agent             string `json:"agent"`
			Model             string `json:"model"`
			CollaborationMode string `json:"collaboration_mode"`
			Mode              string `json:"mode"`
			Thread            struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"thread"`
		} `json:"session"`
		ActiveTurn bool   `json:"active_turn"`
		ActiveID   string `json:"active_turn_id"`
		Phase      string `json:"execution_phase"`
		Model      string `json:"model"`
		Mode       string `json:"mode"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return writeRawJSON(w, raw)
	}
	id := hubclient.SanitizeTerminalText(firstNonEmpty(parsed.Session.Thread.ID, threadID))
	model := hubclient.SanitizeTerminalText(firstNonEmpty(parsed.Session.Model, parsed.Model, "-"))
	mode := hubclient.SanitizeTerminalText(firstNonEmpty(parsed.Session.CollaborationMode, parsed.Session.Mode, parsed.Mode, "default"))
	phase := hubclient.SanitizeTerminalText(firstNonEmpty(parsed.Phase, func() string {
		if parsed.ActiveTurn {
			return "busy"
		}
		return "idle"
	}()))
	_, err := fmt.Fprintf(w, "Session: %s\nModel:   %s\nMode:    %s\nPhase:   %s\n", id, model, mode, phase)
	if err != nil {
		return err
	}
	if parsed.ActiveID != "" {
		_, err = fmt.Fprintf(w, "Turn:    %s\n", hubclient.SanitizeTerminalText(parsed.ActiveID))
	}
	return err
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
