package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/preview"
)

func runSharedCLI(cwd, binary, home, id, dir string, nativeCLI bool) error {
	fullscreen := interactiveCLI(os.Stdin, os.Stdout)
	if nativeCLI && !fullscreen {
		return errors.New("--native requires an interactive terminal (TTY)")
	}
	if nativeCLI && validTakeoverThread(id) {
		return errors.New("--native is only supported for Claude Code sessions (Codex already opens its native TUI)")
	}
	cwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return err
	}
	endpoint, err := readEndpoint(dir)
	if err != nil {
		return fmt.Errorf("supervisor unavailable in %s; start modex service or modex-host first", dir)
	}
	var probedCodexRemote, codexRemoteSupported bool
	supportsNativeCodex := func() bool {
		if !probedCodexRemote {
			codexRemoteSupported = codexSupportsUnixRemote(context.Background(), binary, endpoint.NativeSocket)
			probedCodexRemote = true
		}
		return codexRemoteSupported
	}
	if validTakeoverThread(id) || (!endpoint.CLIRelay && id == "") {
		if supportsNativeCodex() {
			return runNativeCodex(cwd, binary, home, id, endpoint)
		}
		if !endpoint.CLIRelay {
			if endpoint.NativeSocket == "" {
				return runNativeCodex(cwd, binary, home, id, endpoint)
			}
			return errors.New("native Codex --remote unix:// is unavailable on this host; update the supervisor to use shared CLI relay")
		}
		// Host has shared CLI relay enabled and Codex lacks Windows unix:// remote support:
		// fall through to open the Codex thread via the shared supervisor relay.
	}
	if !endpoint.CLIRelay {
		return errors.New("the running supervisor needs an update to open Antigravity, OpenCode or Claude Code in the CLI")
	}
	ctx := context.Background()
	stop := func() {}
	if fullscreen {
		ctx, stop = signal.NotifyContext(ctx, cliCancelSignals()...)
	}
	defer stop()
	client, err := dialLocalCLI(ctx, endpoint)
	if err != nil {
		return err
	}
	defer client.Close()
	input := bufio.NewReader(os.Stdin)
	openChat := func(agent cliAgent, choice cliChoice) error {
		if nativeCLI && agent.ID != "claude" {
			return errors.New("--native is only supported for Claude Code sessions")
		}
		// Antigravity and Claude Code have no local client-server attach mode (unlike codex --remote or opencode --server).
		// Keep desktop terminal and mobile synced in realtime through the shared supervisor chat client by default;
		// pass --native to launch Claude Code's native Ink TUI directly (with passive JSONL live-tailing on mobile).
		if fullscreen && (agent.ID == "opencode" || (agent.ID == "claude" && nativeCLI)) {
			stop()
			return runNativeAgentCLI(context.Background(), client, agent.ID, choice)
		}
		chatCtx, stopChat := signal.NotifyContext(ctx, cliCancelSignals()...)
		defer stopChat()
		return runAgentCLIChat(chatCtx, input, os.Stdout, client, agent.ID, agent.Label, choice.Workspace, choice.ID)
	}
	if id != "" {
		if validTakeoverThread(id) {
			return openChat(cliAgent{ID: "codex", Label: "Codex", Ready: true}, cliChoice{ID: id, Workspace: cwd})
		}
		agent, ok := catalogCLIThreadAgent(id)
		if !ok {
			return errors.New("--thread must identify a Codex, OpenCode, Antigravity or Claude Code session")
		}
		return openChat(agent, cliChoice{ID: id, Workspace: cwd})
	}
	checkAgent := func(ctx context.Context, id string) (cliAgent, error) {
		discover, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		raw, err := client.Call(discover, "cli/agents/check", map[string]string{"workspace": cwd, "agent": id})
		if err != nil {
			return cliAgent{}, err
		}
		var catalogue struct {
			Data []cliAgent `json:"data"`
		}
		if json.Unmarshal(raw, &catalogue) != nil || len(catalogue.Data) != 1 || catalogue.Data[0].ID != id {
			return cliAgent{}, errors.New("the host returned an invalid agent runtime")
		}
		return catalogue.Data[0], nil
	}
	loadAgents := func(context.Context) ([]cliAgent, error) {
		return catalogCLIAgentDefaults(), nil
	}
	list := func(ctx context.Context, agent cliAgent, cursor string) (json.RawMessage, error) {
		ctx, done := context.WithTimeout(ctx, 20*time.Second)
		defer done()
		params := map[string]any{"agent": agent.ID, "limit": 20, "workspace": cwd}
		if cursor != "" {
			params["cursor"] = cursor
		}
		return client.Call(ctx, "threads/list", params)
	}
	launch := func(agent cliAgent, choice cliChoice) error {
		if nativeCLI && agent.ID != "claude" {
			return errors.New("--native is only supported for Claude Code sessions")
		}
		if agent.ID == "codex" && supportsNativeCodex() {
			client.Close()
			stop()
			return runNativeCodex(choice.Workspace, binary, home, choice.ID, endpoint)
		}
		return openChat(agent, choice)
	}
	if fullscreen {
		agent, choice, err := pickCLIFullscreen(ctx, os.Stdin, os.Stdout, loadAgents, cwd, list, checkAgent)
		if err != nil {
			return err
		}
		return launch(agent, choice)
	}
	fmt.Fprintln(os.Stdout, "Discovering agent runtimes…")
	agents, err := loadAgents(ctx)
	if err != nil {
		return err
	}
	for i := range agents {
		if agents[i].Checking {
			agents[i], err = checkAgent(ctx, agents[i].ID)
			if err != nil {
				return err
			}
		}
	}
	picker := newCLIPicker(input, os.Stdout)
	for {
		agent, err := picker.chooseAgent(agents)
		if err != nil {
			return err
		}
		choice, err := picker.chooseSession(ctx, agent, cwd, func(ctx context.Context, cursor string) (json.RawMessage, error) {
			return list(ctx, agent, cursor)
		})
		if errors.Is(err, errCLIPickerBack) {
			continue
		}
		if err != nil {
			return err
		}
		return launch(agent, choice)
	}
}

func runNativeCodex(cwd, binary, home, id string, endpoint supervisorEndpoint) error {
	socket := endpoint.NativeSocket
	if socket == "" {
		return errors.New("running supervisor predates shared CLI support; stop it when idle and restart with the updated host")
	}
	if !filepath.IsAbs(socket) || checkPrivatePath(filepath.Dir(socket), true) != nil {
		return errors.New("unsafe native supervisor socket directory")
	}
	if hoststate.ValidateUnixSocket(socket) != nil {
		return errors.New("native supervisor socket is unavailable or not private")
	}
	if id == "" && !endpoint.CLIRelay {
		fmt.Fprintln(os.Stdout, "Modex · "+cliLabel(cwd))
		var err error
		id, err = pickCLIThread(context.Background(), os.Stdin, os.Stdout, func(ctx context.Context, cursor string) (json.RawMessage, error) {
			ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			params, _ := json.Marshal(map[string]any{"limit": 20, "cursor": cursor})
			page, err := bridge.Handle(ctx, cwd, bridge.Command{Method: "threads/list", Params: params}, func(ctx context.Context, method string, params any) (json.RawMessage, error) {
				return callNativeSocket(ctx, socket, method, params)
			})
			if err != nil {
				return nil, err
			}
			return json.Marshal(page)
		})
		if err != nil {
			return err
		}
	}
	args := []string{"--remote", "unix://" + socket, "--cd", cwd}
	if id != "" {
		args = append(args, "resume", id)
	}
	cli := exec.Command(binary, args...)
	cli.Dir = cwd
	cli.Env = os.Environ()
	if home != "" {
		cli.Env = append(cli.Env, "CODEX_HOME="+home)
	}
	cli.Stdin, cli.Stdout, cli.Stderr = os.Stdin, os.Stdout, os.Stderr
	return runCLICommand(cli)
}

func runNativeAgentCLI(ctx context.Context, client *localCLIClient, agent string, choice cliChoice) error {
	if choice.ID == "" {
		raw, err := client.Call(ctx, "threads/start", map[string]any{"workspace": choice.Workspace, "agent": agent})
		if err != nil {
			return err
		}
		var created struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
		}
		if json.Unmarshal(raw, &created) != nil || !validCLISessionID(agent, created.Thread.ID) {
			return errors.New("invalid native conversation")
		}
		choice.ID = created.Thread.ID
	}
	params := map[string]string{"workspace": choice.Workspace, "thread_id": choice.ID}
	raw, err := client.Call(ctx, "cli/native", params)
	if err != nil {
		return err
	}
	var descriptor map[string]string
	if json.Unmarshal(raw, &descriptor) != nil || descriptor["workspace"] != choice.Workspace || !filepath.IsAbs(descriptor["binary"]) || !validCLIIdentity(descriptor["session_id"]) {
		return errors.New("invalid native terminal descriptor")
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = client.Call(ctx, "cli/native/end", params)
	}()
	var args []string
	env := os.Environ()
	switch agent {
	case "opencode":
		if !preview.ValidLoopbackURL(descriptor["server"]) || descriptor["password"] == "" {
			return errors.New("invalid OpenCode terminal endpoint")
		}
		args = []string{"--server", descriptor["server"], "--session", descriptor["session_id"], choice.Workspace}
		filtered := make([]string, 0, len(env)+1)
		for _, pair := range env {
			if !strings.HasPrefix(pair, "OPENCODE_PASSWORD=") {
				filtered = append(filtered, pair)
			}
		}
		env = append(filtered, "OPENCODE_PASSWORD="+descriptor["password"])
		if err := seedNativeOpenCodeAuth(ctx, descriptor["binary"], descriptor["server"], env); err != nil {
			return err
		}
	case "claude":
		if descriptor["persisted"] == "false" {
			args = []string{"--session-id", descriptor["session_id"]}
		} else {
			args = []string{"--resume", descriptor["session_id"]}
		}
		if mode := descriptor["permission_mode"]; mode != "" {
			switch mode {
			case "default", "acceptEdits", "auto", "dontAsk", "plan":
				args = append(args, "--permission-mode", mode)
			case "bypassPermissions":
				args = append(args, "--allow-dangerously-skip-permissions", "--permission-mode", mode)
			default:
				return errors.New("invalid Claude Code terminal permission mode")
			}
		}
		if model := descriptor["model"]; model != "" && model != "default" {
			if len(model) > 256 || strings.TrimSpace(model) != model || strings.HasPrefix(model, "-") || strings.ContainsAny(model, "\r\n\x00") {
				return errors.New("invalid Claude Code terminal model")
			}
			args = append(args, "--model", model)
		}
		if level := descriptor["effort"]; level != "" {
			if len(level) > 64 || strings.TrimSpace(level) != level || strings.HasPrefix(level, "-") || strings.ContainsAny(level, "\r\n\x00") {
				return errors.New("invalid Claude Code terminal effort")
			}
			args = append(args, "--effort", level)
		}
	default:
		return errors.New("unsupported native terminal runtime")
	}
	cli := exec.Command(descriptor["binary"], args...)
	cli.Dir, cli.Env = choice.Workspace, env
	cli.Stdin, cli.Stdout, cli.Stderr = os.Stdin, os.Stdout, os.Stderr
	return runCLICommand(cli)
}
