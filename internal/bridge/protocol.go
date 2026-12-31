package bridge

import (
	"encoding/json"
	"errors"
)

// MaxResponseFrame includes the supervisor journal envelope and line delimiter.
const MaxResponseFrame = 32 * 1024 * 1024

// Reserve room for the sequence envelope; commands retain their separate 4 MiB limit.
const maxResultBytes = MaxResponseFrame - 1024

type Command struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func DecodeCommand(raw []byte) (Command, error) {
	var cmd Command
	if err := json.Unmarshal(raw, &cmd); err != nil {
		return Command{}, errors.New("invalid Modex command JSON")
	}
	if cmd.ID < 1 {
		return Command{}, errors.New("command id must be positive")
	}
	switch cmd.Method {
	case "threads/commands", "threads/goal/get", "threads/goal/set", "threads/goal/clear", "cli/native", "cli/native/end", "cli/agents/check", "threads/permissions", "threads/options", "threads/options/set", "agents/list", "workspace/files", "checkpoints/list", "checkpoints/preview", "checkpoints/restore", "storage/status", "storage/cleanup", "host/update/check", "host/update/apply", "host/doctor", "extensions/list", "extensions/mcp/toggle", "extensions/skill/toggle", "snippets/list", "snippets/upsert", "snippets/delete", "preview/list", "preview/register", "preview/unregister", "computer/status", "computer/config/set", "computer/session/start", "computer/session/stop", "computer/session/launch", "computer/frame", "computer/stream/set", "computer/input", "computer/takeover/set", "computer/panic_stop", "computer/clipboard/get", "computer/clipboard/set", "computer/tabs/list", "computer/browser/start", "computer/browser/stop", "computer/browser/open", "computer/browser/select", "computer/browser/navigate", "computer/browser/close_tab", "computer/browser/clear_profile", "computer/browser/connect", "computer/browser/reload_extension", "computer/browser/pick", "computer/mcp/register", "computer/view/source", "accounts/list", "accounts/create", "accounts/switch", "accounts/delete", "accounts/login/start", "accounts/login/cancel", "orchestrator/config/get", "orchestrator/config/set", "orchestrator/run/start", "orchestrator/run/list", "orchestrator/run/get", "orchestrator/run/approve", "orchestrator/run/cancel", "orchestrator/run/retry", "orchestrator/run/followup", "orchestrator/run/cleanup", "orchestrator/run/delete", "git/status", "git/diff", "git/branches", "git/stashes", "git/stage", "git/stage_hunk", "git/discard", "git/discard_hunk", "git/checkout", "git/stash", "git/commit", "git/push", "term/create", "term/list", "term/read", "term/write", "term/resize", "term/signal", "term/close", "worktrees/list", "worktrees/create", "worktrees/status", "worktrees/remove", "workers/spawn", "workers/list", "workers/get", "workers/send", "workers/stop", "workers/cleanup":
		return cmd, nil
	case "threads/mode", "threads/status", "plans/respond", "references/list", "client/attached", "supervisor/drain", "projects/create", "projects/delete", "projects/list", "models/list", "status", "threads/archive", "threads/unarchive", "threads/delete", "threads/fork", "threads/rename", "threads/list", "threads/start", "threads/read", "threads/turn_activity", "threads/resume", "threads/takeover", "turn/start", "turn/steer", "turn/interrupt", "decision/respond":
		return cmd, nil
	default:
		return cmd, errors.New("unsupported Modex command")
	}
}

func EncodeEvent(method string, params json.RawMessage) ([]byte, error) {
	var err error
	params, err = mobileEventParams(method, params)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Method string          `json:"event"`
		Params json.RawMessage `json:"params"`
	}{method, params})
}

func EncodeResult(id int, result any) ([]byte, error) {
	raw, err := json.Marshal(struct {
		ID     int `json:"id"`
		Result any `json:"result"`
	}{id, result})
	// shortcut: whole-history responses remain bounded; paginate when sessions exceed this budget.
	if err == nil && len(raw) > maxResultBytes {
		return nil, errors.New("response_too_large: history exceeds relay budget; open this session on the computer")
	}
	return raw, err
}

func EncodeError(id int, message string) ([]byte, error) {
	return json.Marshal(struct {
		ID    int `json:"id"`
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{id, struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}{-32000, message}})
}

// IsExtensionsMethod reports whether method belongs to the Skills & MCP manager surface.
func IsExtensionsMethod(method string) bool {
	switch method {
	case "extensions/list", "extensions/mcp/toggle", "extensions/skill/toggle":
		return true
	default:
		return false
	}
}

// IsSnippetsMethod reports whether method belongs to the host-synced prompt snippets surface.
func IsSnippetsMethod(method string) bool {
	switch method {
	case "snippets/list", "snippets/upsert", "snippets/delete":
		return true
	default:
		return false
	}
}

// IsGitReadMethod reports whether method is a read-only workspace Git query safe for concurrent OOB dispatch.
func IsGitReadMethod(method string) bool {
	switch method {
	case "git/status", "git/diff", "git/branches", "git/stashes":
		return true
	default:
		return false
	}
}

// IsGitMethod reports whether method belongs to the workspace Git panel surface.
func IsGitMethod(method string) bool {
	if IsGitReadMethod(method) {
		return true
	}
	switch method {
	case "git/stage", "git/stage_hunk", "git/discard", "git/discard_hunk", "git/checkout", "git/stash", "git/commit", "git/push":
		return true
	default:
		return false
	}
}

// IsTermMethod reports whether method belongs to the persistent PTY terminal surface.
func IsTermMethod(method string) bool {
	switch method {
	case "term/create", "term/list", "term/read", "term/write", "term/resize", "term/signal", "term/close":
		return true
	default:
		return false
	}
}

// IsWorktreeReadMethod reports whether method is a read-only worktree query safe for OOB dispatch.
func IsWorktreeReadMethod(method string) bool {
	switch method {
	case "worktrees/list", "worktrees/status":
		return true
	default:
		return false
	}
}

// IsWorktreeMethod reports whether method belongs to the standalone Git worktree surface.
func IsWorktreeMethod(method string) bool {
	if IsWorktreeReadMethod(method) {
		return true
	}
	return method == "worktrees/create" || method == "worktrees/remove"
}

// IsWorkerReadMethod reports whether method is a read-only worker status query.
func IsWorkerReadMethod(method string) bool {
	return method == "workers/list" || method == "workers/get"
}

// IsComputerReadMethod reports whether method is a read-only Computer Use query safe for OOB dispatch.
func IsComputerReadMethod(method string) bool {
	switch method {
	case "computer/status", "computer/frame", "computer/clipboard/get", "computer/tabs/list", "computer/browser/pick":
		return true
	default:
		return false
	}
}

// IsComputerMethod reports whether method belongs to the Computer Use surface.
func IsComputerMethod(method string) bool {
	if IsComputerReadMethod(method) {
		return true
	}
	switch method {
	case "computer/config/set",
		"computer/session/start",
		"computer/session/stop",
		"computer/session/launch",
		"computer/stream/set",
		"computer/input",
		"computer/takeover/set",
		"computer/panic_stop",
		"computer/clipboard/set",
		"computer/browser/start",
		"computer/browser/stop",
		"computer/browser/open",
		"computer/browser/select",
		"computer/browser/navigate",
		"computer/browser/close_tab",
		"computer/browser/clear_profile",
		"computer/browser/connect",
		"computer/browser/reload_extension",
		"computer/mcp/register",
		"computer/view/source":
		return true
	default:
		return false
	}
}

// IsWorkerMethod reports whether method belongs to the standalone worker orchestration surface.
func IsWorkerMethod(method string) bool {
	if IsWorkerReadMethod(method) {
		return true
	}
	switch method {
	case "workers/spawn", "workers/send", "workers/stop", "workers/cleanup":
		return true
	default:
		return false
	}
}
