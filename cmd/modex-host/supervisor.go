package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/engineipc"
	"github.com/warmdev/modex/internal/gitpanel"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/version"
)

type enginePipeWriter struct {
	client *engineipc.Client
}

func (w enginePipeWriter) Write(p []byte) (int, error) {
	line := bytes.TrimRight(p, "\r\n")
	if len(line) == 0 {
		return len(p), nil
	}
	if err := w.client.WriteLine(line); err != nil {
		return 0, err
	}
	return len(p), nil
}

func randomID() string {
	var data [32]byte
	if _, err := rand.Read(data[:]); err != nil {
		panic("cannot obtain secure randomness")
	}
	return hex.EncodeToString(data[:])
}

// serveArgs builds the child --serve arguments. The Codex form must stay
// byte-identical to the historical layout; OpenCode has no native TUI socket.
func serveArgs(cwd string, b backendSpec, nativeSocket string) []string {
	if b.kind == "opencode" {
		return []string{"--serve", "--workspace", cwd, "--backend", "opencode", "--opencode", b.opencode}
	}
	args := []string{"--serve", "--workspace", cwd, "--codex", b.codex, "--native-socket", nativeSocket}
	if b.home != "" {
		args = append(args, "--codex-home", b.home)
	}
	if b.opencode != "" && b.opencode != "opencode" {
		args = append(args, "--opencode", b.opencode)
	}
	if b.agy != "" && b.agy != "agy" {
		args = append(args, "--agy", b.agy)
	}
	if b.claude != "" && b.claude != "claude" {
		args = append(args, "--claude", b.claude)
	}
	return args
}

// superviseArgs builds the detached supervisor's arguments. The Codex form is
// byte-identical to the historical layout; OpenCode has no codex home.
func superviseArgs(cwd string, b backendSpec, dir string) []string {
	if b.kind == "opencode" {
		return []string{"--supervise", "--workspace", cwd, "--backend", "opencode", "--opencode", b.opencode, "--state-dir", dir}
	}
	args := []string{"--supervise", "--workspace", cwd, "--codex", b.codex, "--state-dir", dir}
	if b.home != "" {
		args = append(args, "--codex-home", b.home)
	}
	if b.opencode != "" && b.opencode != "opencode" {
		args = append(args, "--opencode", b.opencode)
	}
	if b.agy != "" && b.agy != "agy" {
		args = append(args, "--agy", b.agy)
	}
	if b.claude != "" && b.claude != "claude" {
		args = append(args, "--claude", b.claude)
	}
	return args
}

// execCommand is an injectable seam so tests can guard the child argv without
// spawning a process.
var execCommand = exec.Command

func serveChildCommand(self, cwd string, b backendSpec, nativeSocket string) *exec.Cmd {
	return execCommand(self, serveArgs(cwd, b, nativeSocket)...)
}

func superviseChildCommand(self, cwd string, b backendSpec, dir string) *exec.Cmd {
	return execCommand(self, superviseArgs(cwd, b, dir)...)
}

func superviseHost(cwd string, b backendSpec, dir string) error {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	var externalStop atomic.Bool
	stopSigWatch := make(chan struct{})
	var closeSigWatchOnce sync.Once
	stopWatchingSignals := func() { closeSigWatchOnce.Do(func() { close(stopSigWatch) }) }
	go func() {
		defer signal.Stop(sigCh)
		select {
		case <-sigCh:
			externalStop.Store(true)
			stop()
		case <-stopSigWatch:
		}
	}()
	defer stopWatchingSignals()
	execTarget, execTargetErr := resolveReloadExecutable()
	release, err := claimSupervisorState(dir)
	if err != nil {
		return err
	}
	if execTargetErr == nil {
		cleanupStaleOldBinaries(execTarget)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		release()
		return errors.New("cannot listen on loopback")
	}
	gatewayPort := 0
	if tcpAddr, ok := listener.Addr().(*net.TCPAddr); ok {
		gatewayPort = tcpAddr.Port
	}
	gatewayID := randomID()
	self := execTarget
	if execTargetErr != nil || self == "" {
		var exeErr error
		self, exeErr = os.Executable()
		if exeErr != nil {
			_ = listener.Close()
			release()
			return exeErr
		}
	}
	engineEP, engineClient, engineChild, engineChildDone, adopted, handoffPushState, err := ensureEngine(ctx, self, cwd, b, dir, gatewayID, gatewayPort)
	if err != nil {
		_ = listener.Close()
		release()
		return err
	}
	done := make(chan struct{})
	var engineLost atomic.Bool
	var keepEngineOnExec atomic.Bool
	var lastEngineSeq atomic.Uint64
	lastEngineSeq.Store(engineClient.LastSeq())
	var workers sync.WaitGroup
	endpoint := supervisorEndpoint{
		Address:      listener.Addr().String(),
		Token:        randomID(),
		Instance:     gatewayID,
		Workspace:    cwd,
		PID:          os.Getpid(),
		NativeSocket: engineEP.NativeSocket,
		CLIRelay:     b.kind == "codex",
	}
	server := supervisor.NewServer(ctx, endpoint.Token, endpoint.Instance, enginePipeWriter{client: engineClient}, stop)
	server.OnStop = func() {
		externalStop.Store(true)
	}
	pushEmitter := newHostPushEmitter(context.Background(), dir, endpoint.Instance, b.kind)
	pushEmitter.RestoreSnapshot(handoffPushState)
	var cleanupOnce sync.Once
	cleanupAll := func() {
		cleanupOnce.Do(func() {
			keepEngine := keepEngineOnExec.Load() && !externalStop.Load()
			if keepEngine {
				_ = engineClient.Close()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
				}
				_ = writeGatewayHandoff(dir, engineipc.GatewayHandoff{
					EngineID:  engineEP.EngineID,
					AfterSeq:  lastEngineSeq.Load(),
					CreatedAt: time.Now().Unix(),
					PushState: pushEmitter.ExportSnapshot(),
				})
				stop()
				_ = listener.Close()
				workersDone := make(chan struct{})
				go func() {
					workers.Wait()
					close(workersDone)
				}()
				select {
				case <-workersDone:
				case <-time.After(3 * time.Second):
				}
				pushEmitter.Close()
				release()
				return
			}
			stop()
			_ = listener.Close()
			workersDone := make(chan struct{})
			go func() {
				workers.Wait()
				close(workersDone)
			}()
			select {
			case <-workersDone:
			case <-time.After(3 * time.Second):
			}
			sdCtx, sdCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = engineipc.RequestShutdown(sdCtx, engineEP)
			sdCancel()
			_ = engineClient.Close()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
			waitEngineShutdown(dir, engineEP, engineChild, engineChildDone, 5*time.Second)
			_ = os.Remove(gatewayHandoffPath(dir))
			pushEmitter.Close()
			release()
		})
	}
	defer cleanupAll()

	server.OnPublish = pushEmitter.Observe
	server.Backend = b.kind
	checkpointsReady := b.kind == "codex" && checkpoint.CanInit(filepath.Join(dir, "agent-chats", "checkpoints"))
	server.Capabilities = readyCapabilitiesWithFeatures(b.kind, checkpointsReady, gitpanel.Available())
	server.Runtimes = runtimeCatalogIDs(b.kind)
	server.OnAttachment = func(attached bool, sshConnection string) error {
		params := map[string]any{"attached": attached}
		if sshConnection != "" {
			params["ssh_connection"] = sshConnection
		}
		raw, err := json.Marshal(map[string]any{"id": supervisor.AttachmentCommandID, "method": "client/attached", "params": params})
		if err != nil {
			return err
		}
		return engineClient.WriteLine(raw)
	}
	if b.kind == "codex" {
		server.OnCLIContext = func(sshConnection string) error {
			raw, err := json.Marshal(map[string]any{
				"id":     supervisor.AttachmentCommandID,
				"method": "client/attached",
				"params": map[string]any{"cli_ssh": true, "ssh_connection": sshConnection},
			})
			if err != nil {
				return err
			}
			return engineClient.WriteLine(raw)
		}
	}

	var drainReplyMu sync.Mutex
	var drainPending chan controlPipeReply
	var drainCallMu sync.Mutex
	storageDisp := newStorageControlDispatcher()
	drainedNotify := make(chan struct{}, 1)
	drainWake := make(chan struct{}, 1)

	callChildControl := func(
		cmdID int,
		method string,
		params any,
		timeout time.Duration,
		callMu *sync.Mutex,
		replyMu *sync.Mutex,
		pendingSlot *chan controlPipeReply,
	) (json.RawMessage, error) {
		callMu.Lock()
		defer callMu.Unlock()
		ch := make(chan controlPipeReply, 1)
		replyMu.Lock()
		*pendingSlot = ch
		replyMu.Unlock()
		defer func() {
			replyMu.Lock()
			if *pendingSlot == ch {
				*pendingSlot = nil
			}
			replyMu.Unlock()
		}()

		reqBytes, err := json.Marshal(struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
			Params any    `json:"params,omitempty"`
		}{ID: cmdID, Method: method, Params: params})
		if err != nil {
			return nil, err
		}
		if err := server.WriteChildLine(reqBytes); err != nil {
			return nil, err
		}
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case rep := <-ch:
			if len(rep.err) > 0 {
				var errObj struct {
					Message string `json:"message"`
				}
				if json.Unmarshal(rep.err, &errObj) == nil && errObj.Message != "" {
					return nil, errors.New(errObj.Message)
				}
				return nil, errors.New("supervisor control request failed")
			}
			return rep.result, nil
		case <-timer.C:
			if cmdID == supervisor.DrainCommandID {
				return nil, errors.New("drain request timed out")
			}
			return nil, errors.New("storage request timed out")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	callDrain := func(params any) (drainSnapshot, error) {
		resBytes, err := callChildControl(
			supervisor.DrainCommandID,
			"supervisor/drain",
			params,
			2*time.Second,
			&drainCallMu,
			&drainReplyMu,
			&drainPending,
		)
		if err != nil {
			return drainSnapshot{}, err
		}
		var snap drainSnapshot
		if err := json.Unmarshal(resBytes, &snap); err != nil {
			return drainSnapshot{}, errors.New("invalid drain reply")
		}
		return snap, nil
	}

	callStorage := func(method string, params any, timeout time.Duration) (map[string]any, error) {
		resBytes, err := storageDisp.call(ctx, server.WriteChildLine, method, params, timeout)
		if err != nil {
			return nil, err
		}
		var out map[string]any
		dec := json.NewDecoder(bytes.NewReader(resBytes))
		dec.UseNumber()
		if err := dec.Decode(&out); err != nil || out == nil {
			return nil, errors.New("invalid storage reply")
		}
		return out, nil
	}

	var reloadOpMu sync.Mutex
	var reloadStateMu sync.Mutex
	var draining, committing, pendingExec bool
	var execVersion, lastReloadErr string
	var idleSince time.Time

	server.OnReload = func() (map[string]any, error) {
		if !reloadSupported() {
			return nil, errors.New("host reload is unsupported on this platform")
		}
		reloadOpMu.Lock()
		defer reloadOpMu.Unlock()
		reloadStateMu.Lock()
		if committing || pendingExec {
			reloadStateMu.Unlock()
			return nil, errors.New("reload already committing")
		}
		wasDraining := draining
		reloadStateMu.Unlock()
		if execTargetErr != nil {
			return nil, execTargetErr
		}
		ver, err := validateReloadExecutable(execTarget)
		if err != nil {
			return nil, err
		}
		snap, err := callDrain(map[string]any{"draining": true})
		if err != nil {
			if !wasDraining {
				_, _ = callDrain(map[string]any{"draining": false})
			}
			return nil, err
		}
		reloadStateMu.Lock()
		draining = true
		execVersion = ver
		lastReloadErr = ""
		if snap.Active == 0 {
			if idleSince.IsZero() {
				idleSince = time.Now()
			}
		} else {
			idleSince = time.Time{}
		}
		reloadStateMu.Unlock()
		select {
		case drainWake <- struct{}{}:
		default:
		}
		return map[string]any{
			"ok":       true,
			"draining": true,
			"active":   snap.Active,
			"reasons":  snap.Reasons,
			"instance": endpoint.Instance,
			"version":  ver,
		}, nil
	}

	server.OnCancelReload = func() (map[string]any, error) {
		reloadOpMu.Lock()
		defer reloadOpMu.Unlock()
		reloadStateMu.Lock()
		if committing || pendingExec {
			reloadStateMu.Unlock()
			return nil, errors.New("cannot cancel reload while committing replacement")
		}
		wasDraining := draining
		reloadStateMu.Unlock()
		if !wasDraining {
			return map[string]any{
				"cancelled": false,
				"draining":  false,
				"instance":  endpoint.Instance,
			}, nil
		}
		snap, err := callDrain(map[string]any{"draining": false})
		if err != nil {
			return nil, err
		}
		reloadStateMu.Lock()
		if !committing && !pendingExec {
			draining = false
			execVersion = ""
			idleSince = time.Time{}
			lastReloadErr = ""
		}
		reloadStateMu.Unlock()
		return map[string]any{
			"cancelled": true,
			"draining":  snap.Draining,
			"active":    snap.Active,
			"instance":  endpoint.Instance,
		}, nil
	}

	server.OnReloadGateway = func() (map[string]any, error) {
		if !reloadSupported() {
			return nil, errors.New("host reload is unsupported on this platform")
		}
		reloadOpMu.Lock()
		defer reloadOpMu.Unlock()
		reloadStateMu.Lock()
		if committing || pendingExec {
			reloadStateMu.Unlock()
			return nil, errors.New("reload already committing")
		}
		if draining {
			reloadStateMu.Unlock()
			return nil, errors.New("full host reload drain is already in progress; cancel it first or wait for completion")
		}
		reloadStateMu.Unlock()
		if execTargetErr != nil {
			return nil, execTargetErr
		}
		ver, err := validateReloadExecutable(execTarget)
		if err != nil {
			return nil, err
		}
		reloadStateMu.Lock()
		if committing || pendingExec {
			reloadStateMu.Unlock()
			return nil, errors.New("reload already committing")
		}
		committing = true
		pendingExec = true
		execVersion = ver
		lastReloadErr = ""
		keepEngineOnExec.Store(true)
		server.SetCommittingReload(true)
		reloadStateMu.Unlock()
		return map[string]any{
			"ok":           true,
			"committing":   true,
			"gateway_only": true,
			"instance":     endpoint.Instance,
			"version":      ver,
			"engine_pid":   engineEP.PID,
			"engine_id":    engineEP.EngineID,
		}, nil
	}

	server.OnReloadGatewayCommit = func() {
		_ = listener.Close()
	}

	server.OnReloadStatus = func() (map[string]any, error) {
		runningVer := version.String("modex-host")
		commitStatus := func(ver, lastErr string) map[string]any {
			if ver == "" {
				ver = runningVer
			}
			res := map[string]any{
				"architecture":    "split",
				"gateway_pid":     os.Getpid(),
				"engine_pid":      engineEP.PID,
				"engine_id":       engineEP.EngineID,
				"engine_version":  engineEP.Version,
				"draining":        false,
				"committing":      true,
				"active":          0,
				"instance":        endpoint.Instance,
				"running_version": runningVer,
				"version":         ver,
			}
			if lastErr != "" {
				res["last_error"] = lastErr
			}
			return res
		}
		reloadStateMu.Lock()
		c := committing || pendingExec
		ver := execVersion
		lastErr := lastReloadErr
		reloadStateMu.Unlock()
		if ver == "" {
			ver = runningVer
		}
		if c {
			return commitStatus(ver, lastErr), nil
		}
		snap, err := callDrain(nil)
		if err != nil {
			reloadStateMu.Lock()
			cNow := committing || pendingExec
			verNow := execVersion
			lastErrNow := lastReloadErr
			reloadStateMu.Unlock()
			if cNow {
				return commitStatus(verNow, lastErrNow), nil
			}
			return nil, err
		}
		res := map[string]any{
			"architecture":    "split",
			"gateway_pid":     os.Getpid(),
			"engine_pid":      engineEP.PID,
			"engine_id":       engineEP.EngineID,
			"engine_version":  engineEP.Version,
			"draining":        snap.Draining,
			"committing":      false,
			"active":          snap.Active,
			"reasons":         snap.Reasons,
			"instance":        endpoint.Instance,
			"running_version": runningVer,
			"version":         ver,
		}
		if lastErr != "" {
			res["last_error"] = lastErr
		}
		return res, nil
	}

	server.OnStorageStatus = func() (map[string]any, error) {
		return callStorage("storage/status", nil, supervisorStorageStatusTimeout)
	}

	server.OnStorageCleanup = func(params json.RawMessage) (map[string]any, error) {
		return callStorage("storage/cleanup", params, supervisorStorageCleanupTimeout)
	}

	go func() {
		defer close(done)
		for {
			env, err := engineClient.NextEnvelope()
			if err != nil {
				if !keepEngineOnExec.Load() {
					engineLost.Store(true)
					if adopted {
						go reapAdoptedEngine(engineEP.PID)
					}
					stop()
				}
				return
			}
			lastEngineSeq.Store(env.Seq)
			var lifecycle struct {
				ID     int             `json:"id"`
				Event  string          `json:"event"`
				Error  json.RawMessage `json:"error"`
				Result json.RawMessage `json:"result"`
			}
			if json.Unmarshal(env.Frame, &lifecycle) == nil {
				if lifecycle.ID == supervisor.AttachmentCommandID {
					if len(lifecycle.Error) > 0 {
						stop()
						return
					}
					continue
				}
				if lifecycle.ID == supervisor.DrainCommandID {
					if lifecycle.Event == "supervisor/drained" {
						select {
						case drainedNotify <- struct{}{}:
						default:
						}
					} else {
						drainReplyMu.Lock()
						ch := drainPending
						drainReplyMu.Unlock()
						if ch != nil {
							select {
							case ch <- controlPipeReply{result: lifecycle.Result, err: lifecycle.Error}:
							default:
							}
						}
					}
					continue
				}
				if supervisor.IsStorageCommandID(lifecycle.ID) {
					storageDisp.dispatch(lifecycle.ID, controlPipeReply{result: lifecycle.Result, err: lifecycle.Error})
					continue
				}
			}
			if server.Publish(env.Frame) != nil {
				stop()
				return
			}
		}
	}()
	// Validate bridge readiness before publishing the endpoint; do not expose startup stderr.
	if adopted {
		if _, err = callDrain(map[string]any{"draining": false}); err != nil {
			return fmt.Errorf("adopted engine readiness check failed: %w", err)
		}
	} else {
		if err = server.WriteChildLine([]byte(`{"id":2147483647,"method":"status"}`)); err != nil {
			return errors.New("bridge startup failed")
		}
		readyCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		for {
			entries, wake, _ := server.Journal.After(0)
			if len(entries) > 0 {
				var response struct {
					ID     int             `json:"id"`
					Error  json.RawMessage `json:"error"`
					Result json.RawMessage `json:"result"`
				}
				ready := false
				for _, entry := range entries {
					if json.Unmarshal(entry.Message, &response) == nil && response.ID == 2147483647 {
						if len(response.Error) > 0 || len(response.Result) == 0 {
							return errors.New("bridge startup failed")
						}
						ready = true
						break
					}
				}
				if ready {
					break
				}
			}
			select {
			case <-readyCtx.Done():
				return errors.New("bridge startup failed or timed out")
			case <-wake:
			}
		}
	}
	if err = writeEndpoint(dir, endpoint); err != nil {
		return err
	}

	attemptCommit := func() {
		reloadOpMu.Lock()
		defer reloadOpMu.Unlock()
		reloadStateMu.Lock()
		d, c := draining, committing || pendingExec
		since := idleSince
		reloadStateMu.Unlock()
		if !d || c || ctx.Err() != nil {
			return
		}
		snap, err := callDrain(nil)
		if err != nil || !snap.Draining {
			return
		}
		if snap.Active > 0 {
			reloadStateMu.Lock()
			idleSince = time.Time{}
			reloadStateMu.Unlock()
			return
		}
		if since.IsZero() {
			reloadStateMu.Lock()
			idleSince = time.Now()
			reloadStateMu.Unlock()
			return
		}
		if time.Since(since) < reloadSettleGrace {
			return
		}
		if _, err := validateReloadExecutable(execTarget); err != nil {
			reloadStateMu.Lock()
			draining = false
			idleSince = time.Time{}
			lastReloadErr = err.Error()
			reloadStateMu.Unlock()
			_, _ = callDrain(map[string]any{"draining": false})
			return
		}
		if ctx.Err() != nil || externalStop.Load() {
			return
		}
		reloadStateMu.Lock()
		draining = false
		committing = true
		pendingExec = true
		reloadStateMu.Unlock()
		server.SetCommittingReload(true)
		_ = listener.Close()
	}

	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-drainedNotify:
				attemptCommit()
			case <-drainWake:
				attemptCommit()
			case <-ticker.C:
				reloadStateMu.Lock()
				d := draining && !committing && !pendingExec
				reloadStateMu.Unlock()
				if d {
					attemptCommit()
				}
			}
		}
	}()

	go func() { <-ctx.Done(); _ = listener.Close() }()
	slots := make(chan struct{}, 64)
	for {
		conn, err := listener.Accept()
		if err != nil {
			break
		}
		select {
		case slots <- struct{}{}:
			workers.Add(1)
			go func() { defer workers.Done(); defer func() { <-slots }(); server.Handle(conn) }()
		default:
			conn.Close()
		}
	}
	cleanupAll()
	reloadStateMu.Lock()
	doExec := pendingExec
	reloadStateMu.Unlock()
	if doExec && !externalStop.Load() {
		stopWatchingSignals()
		if _, err := validateReloadExecutable(execTarget); err != nil {
			return fmt.Errorf("reload executable failed final validation: %w", err)
		}
		argv := append([]string{execTarget}, superviseArgs(cwd, b, dir)...)
		if err := execReplace(execTarget, argv, os.Environ()); err != nil {
			return fmt.Errorf("execve replacement failed: %w", err)
		}
	} else if engineLost.Load() && !externalStop.Load() {
		return errors.New("persistent engine connection closed unexpectedly")
	}
	return nil
}

func terminateSpawnedEngine(child *exec.Cmd, done <-chan error, grace time.Duration) {
	if child == nil || child.Process == nil {
		return
	}
	if err := child.Process.Signal(os.Interrupt); err == nil && grace > 0 {
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-done:
			return
		case <-timer.C:
		}
	}
	_ = child.Process.Kill()
	<-done
}

func ensureEngine(ctx context.Context, self, cwd string, b backendSpec, dir, gatewayID string, gatewayPort int) (engineipc.Endpoint, *engineipc.Client, *exec.Cmd, chan error, bool, json.RawMessage, error) {
	wantHash := engineSpecHash(cwd, b)
	staleEngineID := ""
	existing, readErr := readEngineEndpointWaitable(dir)
	if readErr == nil {
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		st, probeErr := engineipc.ProbeStatus(probeCtx, existing)
		cancel()
		if probeErr == nil && st.Stopping && st.EngineID == existing.EngineID {
			stopWait := time.Now().Add(5 * time.Second)
			for time.Now().Before(stopWait) {
				if ctx.Err() != nil {
					return engineipc.Endpoint{}, nil, nil, nil, false, nil, ctx.Err()
				}
				time.Sleep(50 * time.Millisecond)
				if _, epWaitErr := readEngineEndpointWaitable(dir); errors.Is(epWaitErr, os.ErrNotExist) {
					if rel, acqErr := hoststate.Acquire(engineDir(dir)); acqErr == nil {
						rel()
						break
					}
				}
			}
			staleEngineID = existing.EngineID
		} else if probeErr == nil && st.Ready && !st.Stopping && st.EngineID == existing.EngineID {
			if existing.SpecHash != wantHash || existing.Workspace != cwd || existing.Backend != b.kind {
				return engineipc.Endpoint{}, nil, nil, nil, false, nil, errors.New("running engine in state directory belongs to a different workspace or backend; stop it first")
			}
			afterSeq, handoffPushState := consumeGatewayHandoff(dir, existing.EngineID)
			client, _, dialErr := engineipc.Dial(ctx, existing, engineipc.Hello{
				Token:       existing.Token,
				GatewayID:   gatewayID,
				GatewayPort: gatewayPort,
				AfterSeq:    afterSeq,
			})
			if dialErr != nil {
				return engineipc.Endpoint{}, nil, nil, nil, false, nil, dialErr
			}
			return existing, client, nil, nil, true, handoffPushState, nil
		} else {
			staleEngineID = existing.EngineID
		}
	} else if errors.Is(readErr, errInvalidEngineEndpoint) {
		// Recover cleanly from a corrupt/truncated engine.json left by a sudden power loss
		// only when no live engine process holds the exclusive engine directory lock.
		release, lockErr := hoststate.Acquire(engineDir(dir))
		if lockErr != nil {
			return engineipc.Endpoint{}, nil, nil, nil, false, nil, readErr
		}
		epPath := engineEndpointPath(dir)
		pathErr := checkPrivatePath(epPath, false)
		if pathErr == nil {
			_ = os.Remove(epPath)
		}
		release()
		if pathErr != nil {
			return engineipc.Endpoint{}, nil, nil, nil, false, nil, pathErr
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return engineipc.Endpoint{}, nil, nil, nil, false, nil, readErr
	}

	child := engineChildCommand(self, cwd, b, dir)
	child.Dir = cwd
	child.Env = append(os.Environ(),
		"MODEX_HOST_STATE_DIR="+dir,
		"MODEX_PLAN_STATE_DIR="+filepath.Join(dir, "plan-receipts"),
		"MODEX_AGENT_STATE_DIR="+filepath.Join(dir, "agent-chats"),
	)
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return engineipc.Endpoint{}, nil, nil, nil, false, nil, err
	}
	defer null.Close()
	child.Stdin = null
	child.Stdout = null
	child.Stderr = null
	detachSupervisor(child)
	if err := child.Start(); err != nil {
		return engineipc.Endpoint{}, nil, nil, nil, false, nil, errors.New("cannot start persistent engine")
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()

	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			terminateSpawnedEngine(child, done, 5*time.Second)
			return engineipc.Endpoint{}, nil, nil, nil, false, nil, ctx.Err()
		case <-done:
			backendName := "Codex"
			if b.kind == "opencode" {
				backendName = "opencode"
			}
			return engineipc.Endpoint{}, nil, nil, nil, false, nil, fmt.Errorf("persistent engine exited during startup; check state ownership and %s configuration", backendName)
		case <-ticker.C:
			newEP, epErr := readEngineEndpointWaitable(dir)
			if epErr != nil {
				if !errors.Is(epErr, os.ErrNotExist) {
					terminateSpawnedEngine(child, done, 5*time.Second)
					return engineipc.Endpoint{}, nil, nil, nil, false, nil, epErr
				}
				continue
			}
			if newEP.EngineID == "" || newEP.EngineID == staleEngineID {
				continue
			}
			client, _, dialErr := engineipc.Dial(ctx, newEP, engineipc.Hello{
				Token:       newEP.Token,
				GatewayID:   gatewayID,
				GatewayPort: gatewayPort,
			})
			if dialErr != nil {
				continue
			}
			return newEP, client, child, done, false, nil, nil
		case <-deadline.C:
			terminateSpawnedEngine(child, done, 7*time.Second)
			return engineipc.Endpoint{}, nil, nil, nil, false, nil, errors.New("persistent engine startup timed out")
		}
	}
}

func waitEngineShutdown(dir string, ep engineipc.Endpoint, child *exec.Cmd, childDone chan error, timeout time.Duration) {
	if childDone != nil {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-childDone:
		case <-timer.C:
			if child != nil && child.Process != nil {
				_ = child.Process.Kill()
			}
			<-childDone
		}
		return
	}
	deadline := time.Now().Add(timeout)
	engDir := engineDir(dir)
	for {
		rel, err := hoststate.Acquire(engDir)
		if err == nil {
			_ = os.Remove(engineEndpointPath(dir))
			rel()
			reapAdoptedEngine(ep.PID)
			return
		}
		if time.Now().After(deadline) {
			probeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			st, probeErr := engineipc.ProbeStatus(probeCtx, ep)
			cancel()
			if probeErr == nil && st.EngineID == ep.EngineID && ep.PID > 0 {
				if proc, findErr := os.FindProcess(ep.PID); findErr == nil {
					_ = proc.Kill()
				}
			}
			postKillDeadline := time.Now().Add(2 * time.Second)
			for {
				if rel2, err2 := hoststate.Acquire(engDir); err2 == nil {
					_ = os.Remove(engineEndpointPath(dir))
					rel2()
					reapAdoptedEngine(ep.PID)
					return
				}
				if time.Now().After(postKillDeadline) {
					reapAdoptedEngine(ep.PID)
					return
				}
				time.Sleep(25 * time.Millisecond)
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
}

const maxLocalHostLogFileBytes = 512 * 1024

func openLocalHostLogFile(dir string) (*os.File, error) {
	if err := checkPrivatePath(dir, true); err != nil {
		return nil, err
	}
	logPath := filepath.Join(dir, "local-host.log")
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Lstat(logPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, errors.New("local-host.log must be a regular non-symlink file")
		}
		if info.Size() > maxLocalHostLogFileBytes {
			flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.OpenFile(logPath, flags, 0o600)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(logPath, 0o600)
	return f, nil
}

func startBackground(cwd string, b backendSpec, dir string) error {
	// Probe ownership with the same crash-safe protocol as the child.
	release, err := claimSupervisorState(dir)
	if err != nil {
		return err
	}
	release()
	self, err := resolveReloadExecutable()
	if err != nil {
		self, err = os.Executable()
		if err != nil {
			return err
		}
	}
	child := superviseChildCommand(self, cwd, b, dir)
	child.Dir = cwd
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer null.Close()
	child.Stdin = null
	if logFile, logErr := openLocalHostLogFile(dir); logErr == nil {
		defer logFile.Close()
		child.Stdout = logFile
		child.Stderr = logFile
	} else {
		child.Stdout = null
		child.Stderr = null
	}
	detachSupervisor(child)
	if err = child.Start(); err != nil {
		return errors.New("cannot start detached supervisor")
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if endpoint, err := readEndpoint(dir); err == nil && endpoint.Workspace == cwd {
				fmt.Fprintln(os.Stdout, "supervisor ready")
				return nil
			}
		case <-done:
			backendName := "Codex"
			if b.kind == "opencode" {
				backendName = "opencode"
			}
			return fmt.Errorf("supervisor exited during startup; check state ownership and %s configuration", backendName)
		case <-deadline.C:
			_ = child.Process.Signal(os.Interrupt)
			select {
			case <-done:
			case <-time.After(7 * time.Second):
				_ = child.Process.Kill()
				<-done
			}
			return errors.New("supervisor startup timed out")
		}
	}
}

var attachWaitTimeout = 5 * time.Second
var reloadPollInterval = 100 * time.Millisecond
var reloadSettleGrace = 500 * time.Millisecond

func translateReloadControlError(err error) error {
	if err == nil {
		return nil
	}
	switch err.Error() {
	case "supervisor instance changed; do not reuse cursor", "supervisor reload is unsupported":
		return errors.New("running supervisor does not support zero-downtime reload yet; perform a one-time bootstrap restart (modex service restart)")
	default:
		return err
	}
}

func isTransientReloadError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrNotExist) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		isConnectionRefused(err) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "forcibly closed") ||
		strings.Contains(msg, "eof")
}

func supervisorControlHello(endpoint supervisorEndpoint, hello supervisor.Hello) (map[string]any, error) {
	conn, err := net.DialTimeout("tcp4", endpoint.Address, 5*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := json.NewEncoder(conn).Encode(hello); err != nil {
		return nil, errors.New("supervisor handshake failed")
	}
	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return nil, errors.New("supervisor handshake failed")
	}
	var reply map[string]any
	if json.Unmarshal(line, &reply) != nil {
		return nil, errors.New("invalid supervisor reply")
	}
	if errMsg, _ := reply["error"].(string); errMsg != "" {
		return nil, errors.New(errMsg)
	}
	return reply, nil
}

func supervisorReloadClient(dir string, reload, cancelReload, reloadStatus, wait bool, timeout time.Duration, out io.Writer) error {
	return supervisorReloadClientWithOptions(dir, reload, false, cancelReload, reloadStatus, wait, timeout, out)
}

func supervisorReloadClientWithOptions(dir string, reload, gatewayOnly, cancelReload, reloadStatus, wait bool, timeout time.Duration, out io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	endpoint, err := readEndpoint(dir)
	if err != nil {
		return err
	}
	reply, err := supervisorControlHello(endpoint, supervisor.Hello{
		Token:        endpoint.Token,
		Instance:     "reload-control",
		Reload:       reload,
		GatewayOnly:  gatewayOnly,
		CancelReload: cancelReload,
		ReloadStatus: reloadStatus,
	})
	if err != nil {
		return translateReloadControlError(err)
	}
	if !reload || !wait {
		return json.NewEncoder(out).Encode(reply)
	}
	origInstance := endpoint.Instance
	if inst, _ := reply["instance"].(string); inst != "" {
		origInstance = inst
	}
	deadline := time.Now().Add(timeout)
	for {
		if time.Now().After(deadline) {
			return errors.New("timed out waiting for host reload; drain remains active or use --cancel-reload")
		}
		time.Sleep(reloadPollInterval)
		ep, err := readEndpointWaitable(dir)
		if err != nil {
			if isTransientReloadError(err) {
				continue
			}
			return err
		}
		if ep.Instance == origInstance {
			st, stErr := supervisorControlHello(ep, supervisor.Hello{Token: ep.Token, Instance: "reload-control", ReloadStatus: true})
			if stErr != nil {
				if translated := translateReloadControlError(stErr); translated != stErr {
					return translated
				}
				msg := stErr.Error()
				if isTransientReloadError(stErr) || strings.Contains(msg, "handshake failed") || strings.Contains(msg, "reload in progress") || strings.Contains(msg, "EOF") || strings.Contains(msg, "context canceled") || strings.Contains(msg, "shutting down") {
					continue
				}
				return stErr
			}
			d, _ := st["draining"].(bool)
			c, _ := st["committing"].(bool)
			if !d && !c {
				if lastErr, _ := st["last_error"].(string); lastErr != "" {
					return fmt.Errorf("reload aborted: %s", lastErr)
				}
				return errors.New("reload cancelled before completion")
			}
			continue
		}
		st, stErr := supervisorControlHello(ep, supervisor.Hello{Token: ep.Token, Instance: "reload-control", ReloadStatus: true})
		if stErr != nil {
			continue
		}
		st["reloaded"] = true
		return json.NewEncoder(out).Encode(st)
	}
}

func effectiveAttachClientID(flagClientID, envClientID string) string {
	if valid := supervisor.ValidClientID(flagClientID); valid != "" {
		return valid
	}
	return supervisor.ValidClientID(envClientID)
}

func supervisorClient(dir string, cursor uint64, instance string, stop, heartbeat bool) error {
	return supervisorClientWithOptions(dir, cursor, instance, stop, heartbeat, "", false, "")
}

func supervisorClientWithID(dir string, cursor uint64, instance string, stop, heartbeat bool, clientID string) error {
	return supervisorClientWithOptions(dir, cursor, instance, stop, heartbeat, clientID, false, "")
}

func supervisorClientWithOptions(dir string, cursor uint64, instance string, stop, heartbeat bool, clientID string, hub bool, clientKind string) error {
	if cursor > 0 && instance == "" && !stop {
		return errors.New("--instance is required when resuming a nonzero cursor")
	}
	if hub {
		var ok bool
		clientKind, ok = supervisor.ValidClientKind(clientKind)
		if !ok {
			return errors.New("invalid client_kind")
		}
	} else if clientKind != "" {
		return errors.New("--client-kind requires --hub")
	}
	var endpoint supervisorEndpoint
	var conn net.Conn
	var err error
	if stop {
		endpoint, err = readEndpoint(dir)
		if err != nil {
			return err
		}
		conn, err = net.DialTimeout("tcp4", endpoint.Address, 5*time.Second)
		if err != nil {
			return errors.New("supervisor is unavailable; do not replay uncertain commands")
		}
	} else {
		deadline := time.Now().Add(attachWaitTimeout)
		for {
			endpoint, err = readEndpointWaitable(dir)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) && time.Now().Before(deadline) {
					time.Sleep(reloadPollInterval)
					continue
				}
				if errors.Is(err, os.ErrNotExist) {
					return errors.New("supervisor is unavailable; do not replay uncertain commands")
				}
				return err
			}
			conn, err = net.DialTimeout("tcp4", endpoint.Address, 5*time.Second)
			if err != nil {
				if isTransientReloadError(err) && time.Now().Before(deadline) {
					time.Sleep(reloadPollInterval)
					continue
				}
				return errors.New("supervisor is unavailable; do not replay uncertain commands")
			}
			targetInstance := instance
			if targetInstance == "" {
				targetInstance = endpoint.Instance
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if err = json.NewEncoder(conn).Encode(supervisor.Hello{
				Token:         endpoint.Token,
				Instance:      targetInstance,
				Cursor:        cursor,
				Heartbeat:     heartbeat,
				Hub:           hub,
				ClientKind:    clientKind,
				SSHConnection: os.Getenv("SSH_CONNECTION"),
				ClientID:      effectiveAttachClientID(clientID, os.Getenv("MODEX_CLIENT_ID")),
			}); err != nil {
				_ = conn.Close()
				if time.Now().Before(deadline) {
					time.Sleep(reloadPollInterval)
					continue
				}
				return errors.New("supervisor handshake failed")
			}
			reader := bufio.NewReader(conn)
			line, readErr := reader.ReadBytes('\n')
			if readErr != nil {
				_ = conn.Close()
				if time.Now().Before(deadline) {
					time.Sleep(reloadPollInterval)
					continue
				}
				return errors.New("supervisor handshake failed")
			}
			var reply struct {
				Ready    bool   `json:"ready"`
				Stopping bool   `json:"stopping"`
				Instance string `json:"instance"`
				Error    string `json:"error"`
			}
			if json.Unmarshal(line, &reply) != nil {
				_ = conn.Close()
				return errors.New("invalid supervisor reply")
			}
			if reply.Error == "supervisor is unavailable; reload in progress" && time.Now().Before(deadline) {
				_ = conn.Close()
				time.Sleep(reloadPollInterval)
				continue
			}
			if reply.Error != "" {
				_ = conn.Close()
				return errors.New(reply.Error)
			}
			if !reply.Ready {
				_ = conn.Close()
				return errors.New("supervisor attach not acknowledged")
			}
			defer conn.Close()
			if _, err = os.Stdout.Write(line); err != nil {
				return err
			}
			_ = conn.SetDeadline(time.Time{})
			copied := make(chan error, 1)
			go func() { _, err := io.Copy(conn, os.Stdin); copied <- err; _ = conn.Close() }()
			_, err = io.Copy(os.Stdout, reader)
			select {
			case copyErr := <-copied:
				return copyErr
			default:
			}
			if err != nil {
				return errors.New("supervisor connection closed; reconnect using last cursor, never replay commands")
			}
			return nil
		}
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err = json.NewEncoder(conn).Encode(supervisor.Hello{
		Token:         endpoint.Token,
		Stop:          true,
		SSHConnection: os.Getenv("SSH_CONNECTION"),
	}); err != nil {
		return errors.New("supervisor handshake failed")
	}
	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return errors.New("supervisor handshake failed")
	}
	var reply struct {
		Stopping bool   `json:"stopping"`
		Error    string `json:"error"`
	}
	if json.Unmarshal(line, &reply) != nil {
		return errors.New("invalid supervisor reply")
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	if !reply.Stopping {
		return errors.New("supervisor stop not acknowledged")
	}
	return nil
}
