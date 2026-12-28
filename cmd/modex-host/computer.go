package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/computeruse"
)

func computerMCPCommand(stateDir string) *computeruse.MCPCommandInfo {
	sock := computeruse.SocketPath(stateDir)
	if sock == "" {
		return nil
	}
	cmdName := "modex"
	if exe, err := os.Executable(); err == nil && exe != "" {
		dir := filepath.Dir(exe)
		base := strings.ToLower(filepath.Base(exe))
		if strings.HasPrefix(base, "modex-host") {
			candidateName := "modex"
			if runtime.GOOS == "windows" {
				candidateName = "modex.exe"
			}
			cand := filepath.Join(dir, candidateName)
			if st, statErr := os.Stat(cand); statErr == nil && !st.IsDir() {
				cmdName = cand
			} else if p, lookErr := exec.LookPath(candidateName); lookErr == nil && p != "" {
				cmdName = p
			}
		} else if p, lookErr := exec.LookPath("modex"); lookErr == nil && p != "" {
			cmdName = p
		}
	}
	return &computeruse.MCPCommandInfo{
		Command: cmdName,
		Args:    []string{"__computer-mcp", "--socket", sock},
	}
}

func handleComputerCommand(ctx context.Context, mgr *computeruse.Manager, cmd bridge.Command) (any, error) {
	if mgr == nil {
		return nil, errors.New("computer use manager unavailable on this host")
	}
	switch cmd.Method {
	case "computer/status":
		var p struct{}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/status"); err != nil {
			return nil, err
		}
		return mgr.Status(ctx), nil

	case "computer/config/set":
		var p computeruse.ConfigPatch
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/config/set"); err != nil {
			return nil, err
		}
		cfg, err := mgr.UpdateConfig(ctx, p)
		if err != nil {
			return nil, err
		}
		return map[string]any{"config": cfg}, nil

	case "computer/session/start":
		var p struct{}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/session/start"); err != nil {
			return nil, err
		}
		sess, err := mgr.StartSession(ctx, "user")
		if err != nil {
			return nil, err
		}
		return map[string]any{"session": sess}, nil

	case "computer/session/stop":
		var p struct {
			Reason string `json:"reason,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/session/stop"); err != nil {
			return nil, err
		}
		if err := mgr.StopSession(ctx, p.Reason); err != nil {
			return nil, err
		}
		return map[string]any{"stopped": true}, nil

	case "computer/session/launch":
		var p computeruse.LaunchAppRequest
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/session/launch"); err != nil {
			return nil, err
		}
		app, err := mgr.LaunchApp(ctx, "user", p)
		if err != nil {
			return nil, err
		}
		return map[string]any{"app": app}, nil

	case "computer/frame":
		var p struct {
			Force bool `json:"force,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/frame"); err != nil {
			return nil, err
		}
		frame, err := mgr.LatestFrame(ctx, p.Force)
		if err != nil {
			return nil, err
		}
		return map[string]any{"frame": frame}, nil

	case "computer/stream/set":
		var p struct {
			Watching bool `json:"watching"`
			Paused   bool `json:"paused,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/stream/set"); err != nil {
			return nil, err
		}
		sess := mgr.SetStream(p.Watching, p.Paused)
		return map[string]any{"watching": p.Watching, "paused": p.Paused, "session": sess}, nil

	case "computer/input":
		var p computeruse.InputRequest
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/input"); err != nil {
			return nil, err
		}
		evt, err := mgr.ExecuteInput(ctx, "user", p)
		if err != nil {
			return nil, err
		}
		return map[string]any{"action": evt}, nil

	case "computer/takeover/set":
		var p struct {
			Active *bool  `json:"active"`
			Reason string `json:"reason,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/takeover/set"); err != nil {
			return nil, err
		}
		if p.Active == nil {
			return nil, errors.New("active is required")
		}
		sess, err := mgr.SetTakeover(*p.Active, p.Reason)
		if err != nil {
			return nil, err
		}
		return map[string]any{"session": sess}, nil

	case "computer/panic_stop":
		var p struct {
			Terminate bool `json:"terminate,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/panic_stop"); err != nil {
			return nil, err
		}
		sess, err := mgr.PanicStop(ctx, p.Terminate)
		if err != nil {
			return nil, err
		}
		return map[string]any{"session": sess}, nil

	case "computer/clipboard/get":
		var p struct{}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/clipboard/get"); err != nil {
			return nil, err
		}
		text, err := mgr.ClipboardGet(ctx, "user")
		if err != nil {
			return nil, err
		}
		return map[string]any{"text": text}, nil

	case "computer/clipboard/set":
		var p struct {
			Text string `json:"text"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/clipboard/set"); err != nil {
			return nil, err
		}
		if err := mgr.ClipboardSet(ctx, "user", p.Text); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil

	default:
		return nil, errors.New("unsupported computer use command")
	}
}
