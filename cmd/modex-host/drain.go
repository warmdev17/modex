package main

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/storage"
	"github.com/warmdev/modex/internal/supervisor"
)

const defaultDrainSettleGrace = 500 * time.Millisecond

var errHostDraining = errors.New("host_draining: host reload in progress; retry after reconnect completes")

type drainSnapshot struct {
	Draining bool     `json:"draining"`
	Active   int      `json:"active"`
	Reasons  []string `json:"reasons,omitempty"`
}

// syncLineWriter serializes complete newline-delimited JSON frames written by
// bridge handlers and asynchronous drain completion notifications.
type syncLineWriter struct {
	mu  sync.Mutex
	out io.Writer
}

func newSyncLineWriter(out io.Writer) *syncLineWriter {
	return &syncLineWriter{out: out}
}

func (w *syncLineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}

func (w *syncLineWriter) WriteLine(raw []byte) error {
	line := append(append([]byte(nil), raw...), '\n')
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err := w.out.Write(line)
	return err
}

// drainController gates new mutating starts while draining active turns,
// pending decisions, checkpoint restores, orchestrator steps, and native CLIs.
type drainController struct {
	mu             sync.Mutex
	draining       bool
	inFlightAdmits int
	gen            uint64
	emittedGen     uint64
	closed         bool
	timer          *time.Timer
	settleGrace    time.Duration
	probe          func() (int, []string)
	onDrained      func(drainSnapshot)
	notifyCh       chan struct{}
	stopCh         chan struct{}
	wg             sync.WaitGroup
	settleWG       sync.WaitGroup
}

func newDrainController(settleGrace time.Duration, probe func() (int, []string), onDrained func(drainSnapshot)) *drainController {
	if settleGrace <= 0 {
		settleGrace = defaultDrainSettleGrace
	}
	if probe == nil {
		probe = func() (int, []string) { return 0, nil }
	}
	dc := &drainController{
		settleGrace: settleGrace,
		probe:       probe,
		onDrained:   onDrained,
		notifyCh:    make(chan struct{}, 1),
		stopCh:      make(chan struct{}),
	}
	dc.wg.Add(1)
	go dc.notifyLoop()
	return dc
}

func (c *drainController) SetDraining(draining bool) drainSnapshot {
	if c == nil {
		return drainSnapshot{}
	}
	c.mu.Lock()
	if c.draining != draining {
		c.gen++
		c.draining = draining
	}
	if !draining {
		c.stopTimerLocked()
	}
	admits := c.inFlightAdmits
	probeFn := c.probe
	c.mu.Unlock()

	active, reasons := probeFn()
	total, allReasons := combineDrainActive(admits, active, reasons)
	snap := drainSnapshot{
		Draining: draining,
		Active:   total,
		Reasons:  allReasons,
	}
	if draining && total == 0 {
		c.NotifyChange()
	}
	return snap
}

func (c *drainController) Status() drainSnapshot {
	if c == nil {
		return drainSnapshot{}
	}
	c.mu.Lock()
	draining := c.draining
	admits := c.inFlightAdmits
	probeFn := c.probe
	c.mu.Unlock()

	active, reasons := probeFn()
	total, allReasons := combineDrainActive(admits, active, reasons)
	return drainSnapshot{
		Draining: draining,
		Active:   total,
		Reasons:  allReasons,
	}
}

func (c *drainController) Admit(method string, params json.RawMessage) (func(), error) {
	if c == nil || !tracksAdmitMethod(method) {
		return func() {}, nil
	}
	blocked := isBlockedWhileDraining(method, params)
	c.mu.Lock()
	if c.draining && blocked {
		c.mu.Unlock()
		return nil, errHostDraining
	}
	if blocked {
		c.inFlightAdmits++
		c.stopTimerLocked()
	}
	c.mu.Unlock()

	if !blocked {
		return func() {}, nil
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			if c.inFlightAdmits > 0 {
				c.inFlightAdmits--
			}
			stillDraining := c.draining
			c.mu.Unlock()
			if stillDraining {
				c.NotifyChange()
			}
		})
	}, nil
}

func (c *drainController) NotifyChange() {
	if c == nil {
		return
	}
	select {
	case c.notifyCh <- struct{}{}:
	default:
	}
}

func (c *drainController) notifyLoop() {
	defer c.wg.Done()
	for {
		select {
		case <-c.stopCh:
			return
		case <-c.notifyCh:
			c.checkAndArmSettle()
		}
	}
}

func (c *drainController) stopTimerLocked() {
	if c.timer == nil {
		return
	}
	if c.timer.Stop() {
		c.settleWG.Done()
	}
	c.timer = nil
}

func (c *drainController) checkAndArmSettle() {
	c.mu.Lock()
	if c.closed || !c.draining || c.inFlightAdmits > 0 {
		c.stopTimerLocked()
		c.mu.Unlock()
		return
	}
	curGen := c.gen
	grace := c.settleGrace
	probeFn := c.probe
	c.mu.Unlock()

	active, _ := probeFn()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !c.draining || c.gen != curGen {
		return
	}
	if c.inFlightAdmits > 0 || active > 0 {
		c.stopTimerLocked()
		return
	}
	if c.emittedGen == curGen || c.timer != nil {
		return
	}
	c.settleWG.Add(1)
	c.timer = time.AfterFunc(grace, func() {
		defer c.settleWG.Done()
		c.finishSettle(curGen)
	})
}

func (c *drainController) finishSettle(expectedGen uint64) {
	c.mu.Lock()
	if c.closed || !c.draining || c.gen != expectedGen {
		c.mu.Unlock()
		return
	}
	c.timer = nil
	if c.inFlightAdmits > 0 || c.emittedGen == expectedGen {
		c.mu.Unlock()
		return
	}
	probeFn := c.probe
	c.mu.Unlock()

	active, _ := probeFn()
	c.mu.Lock()
	if c.closed || !c.draining || c.gen != expectedGen || c.inFlightAdmits > 0 || active > 0 || c.emittedGen == expectedGen {
		c.mu.Unlock()
		return
	}
	c.emittedGen = expectedGen
	onDrained := c.onDrained
	snap := drainSnapshot{Draining: true, Active: 0}
	c.mu.Unlock()

	if onDrained != nil {
		onDrained(snap)
	}
}

func (c *drainController) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	alreadyClosed := c.closed
	c.closed = true
	c.stopTimerLocked()
	c.mu.Unlock()
	if !alreadyClosed {
		close(c.stopCh)
	}
	c.wg.Wait()
	c.settleWG.Wait()
}

func (c *drainController) IsDraining() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	d := c.draining
	c.mu.Unlock()
	return d
}

func tracksAdmitMethod(method string) bool {
	switch method {
	case "turn/start",
		"threads/goal/set",
		"plans/respond",
		"orchestrator/run/start",
		"orchestrator/run/followup",
		"orchestrator/run/retry",
		"orchestrator/run/approve",
		"orchestrator/run/cleanup",
		"orchestrator/run/delete",
		"checkpoints/restore",
		"git/stage",
		"git/stage_hunk",
		"git/discard",
		"git/discard_hunk",
		"git/checkout",
		"git/stash",
		"git/commit",
		"git/push",
		"accounts/switch",
		"accounts/create",
		"accounts/delete",
		"accounts/login/start",
		"storage/cleanup",
		"host/update/apply",
		"extensions/mcp/toggle",
		"extensions/skill/toggle",
		"snippets/upsert",
		"snippets/delete",
		"computer/config/set",
		"computer/session/start",
		"computer/session/launch",
		"computer/input",
		"computer/clipboard/set",
		"computer/browser/start",
		"computer/browser/open",
		"computer/browser/navigate",
		"computer/browser/clear_profile",
		"computer/browser/connect",
		"computer/mcp/register",
		"cli/native",
		"term/create",
		"worktrees/create",
		"worktrees/remove",
		"workers/spawn",
		"workers/send",
		"workers/cleanup":
		return true
	default:
		return false
	}
}

func isBlockedWhileDraining(method string, params json.RawMessage) bool {
	switch method {
	case "turn/start",
		"orchestrator/run/start",
		"orchestrator/run/followup",
		"orchestrator/run/retry",
		"checkpoints/restore",
		"git/stage",
		"git/stage_hunk",
		"git/discard",
		"git/discard_hunk",
		"git/checkout",
		"git/stash",
		"git/commit",
		"git/push",
		"accounts/switch",
		"accounts/create",
		"accounts/delete",
		"accounts/login/start",
		"host/update/apply",
		"extensions/mcp/toggle",
		"extensions/skill/toggle",
		"snippets/upsert",
		"snippets/delete",
		"computer/config/set",
		"computer/session/start",
		"computer/session/launch",
		"computer/input",
		"computer/clipboard/set",
		"computer/browser/start",
		"computer/browser/open",
		"computer/browser/navigate",
		"computer/browser/clear_profile",
		"computer/browser/connect",
		"computer/mcp/register",
		"cli/native",
		"term/create",
		"worktrees/create",
		"worktrees/remove",
		"workers/spawn",
		"workers/cleanup":
		return true
	case "workers/send":
		var p struct {
			Steer bool `json:"steer"`
		}
		if json.Unmarshal(params, &p) != nil {
			return true
		}
		return !p.Steer
	case "storage/cleanup":
		req, err := storage.DecodeCleanupRequestJSON(params)
		if err != nil {
			return true
		}
		norm, err := req.Normalize()
		if err != nil {
			return true
		}
		return !norm.DryRun
	case "threads/goal/set":
		var p struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(params, &p) != nil {
			return true
		}
		return strings.ToLower(strings.TrimSpace(p.Status)) != "paused"
	case "plans/respond":
		var p struct {
			Action string `json:"action"`
		}
		if json.Unmarshal(params, &p) != nil {
			return true
		}
		return strings.ToLower(strings.TrimSpace(p.Action)) != "stay"
	case "orchestrator/run/approve":
		var p struct {
			Action string `json:"action"`
		}
		if json.Unmarshal(params, &p) != nil {
			return true
		}
		return strings.ToLower(strings.TrimSpace(p.Action)) != "reject"
	default:
		return false
	}
}

func combineDrainActive(admits, active int, reasons []string) (int, []string) {
	total := admits + active
	out := make([]string, 0, len(reasons)+1)
	seen := map[string]bool{}
	for _, r := range reasons {
		if r != "" && !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	if admits > 0 && !seen["admission_in_flight"] {
		out = append(out, "admission_in_flight")
	}
	return total, out
}

func handleDrainControlCommand(dc *drainController, params json.RawMessage) (drainSnapshot, error) {
	var p struct {
		Draining *bool `json:"draining"`
	}
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &p); err != nil {
			return drainSnapshot{}, errors.New("invalid supervisor drain params")
		}
	}
	if p.Draining == nil {
		return dc.Status(), nil
	}
	return dc.SetDraining(*p.Draining), nil
}

func emitDrainedNotification(w *syncLineWriter, snap drainSnapshot) {
	if w == nil {
		return
	}
	raw, err := json.Marshal(struct {
		ID     int           `json:"id"`
		Event  string        `json:"event"`
		Result drainSnapshot `json:"result"`
	}{
		ID:     supervisor.DrainCommandID,
		Event:  "supervisor/drained",
		Result: snap,
	})
	if err == nil {
		_ = w.WriteLine(raw)
	}
}
