package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type rateWindow struct {
	Used     *float64 `json:"usedPercent"`
	Duration *int64   `json:"windowDurationMins"`
	Resets   *int64   `json:"resetsAt"`
}

type quotaGroup struct {
	Name      string      `json:"name"`
	Primary   *rateWindow `json:"primary,omitempty"`
	Secondary *rateWindow `json:"secondary,omitempty"`
}

type creditsInfo struct {
	Remaining float64 `json:"remaining"`
}

type rateLimits struct {
	ID        *string      `json:"limitId"`
	Name      *string      `json:"limitName"`
	PlanType  string       `json:"planType,omitempty"`
	Primary   *rateWindow  `json:"primary,omitempty"`
	Secondary *rateWindow  `json:"secondary,omitempty"`
	Groups    []quotaGroup `json:"groups,omitempty"`
	Credits   *creditsInfo `json:"credits,omitempty"`
}

type agyCreditsPayload struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			RemainingCredits *float64 `json:"remaining_credits"`
		} `json:"data"`
	} `json:"command"`
}

func parseCreditsOutput(raw []byte) *creditsInfo {
	var payload agyCreditsPayload
	if err := json.Unmarshal(bytes.TrimSpace(raw), &payload); err != nil {
		return nil
	}
	if payload.Status != "SUCCESS" || payload.Command.Data.RemainingCredits == nil {
		return nil
	}
	rem := *payload.Command.Data.RemainingCredits
	if math.IsNaN(rem) || math.IsInf(rem, 0) || rem < 0 {
		return nil
	}
	return &creditsInfo{Remaining: rem}
}

type agyUsagePayload struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func parseUsageGroups(raw []byte) []quotaGroup {
	var payload agyUsagePayload
	if err := json.Unmarshal(bytes.TrimSpace(raw), &payload); err != nil {
		return nil
	}
	if payload.Status != "SUCCESS" || len(payload.Command.Data.Groups) == 0 {
		return nil
	}
	groups := make([]quotaGroup, 0, len(payload.Command.Data.Groups))
	for _, g := range payload.Command.Data.Groups {
		name := strings.TrimSpace(g.Name)
		if name == "" {
			continue
		}
		var primary, secondary *rateWindow
		for _, b := range g.Buckets {
			if b.RemainingFraction == nil {
				continue
			}
			rem := *b.RemainingFraction
			if math.IsNaN(rem) || math.IsInf(rem, 0) {
				continue
			}
			if rem < 0 {
				rem = 0
			} else if rem > 1 {
				rem = 1
			}
			used := math.Round((1.0-rem)*1000) / 10
			var mins int64
			switch strings.ToLower(strings.TrimSpace(b.Window)) {
			case "5h":
				mins = 5 * 60
			case "weekly":
				mins = 7 * 24 * 60
			default:
				continue
			}
			var resets *int64
			if ts, err := time.Parse(time.RFC3339, strings.TrimSpace(b.ResetTime)); err == nil && ts.Unix() > 0 {
				u := ts.Unix()
				resets = &u
			}
			w := &rateWindow{Used: &used, Duration: &mins, Resets: resets}
			if mins == 5*60 {
				primary = w
			} else {
				secondary = w
			}
		}
		if primary != nil || secondary != nil {
			groups = append(groups, quotaGroup{Name: name, Primary: primary, Secondary: secondary})
		}
	}
	if len(groups) == 0 {
		return nil
	}
	return groups
}

func rateLimitsForModel(groups []quotaGroup, credits *creditsInfo, model string) *rateLimits {
	if len(groups) == 0 {
		return nil
	}
	active := groups[0]
	lower := strings.ToLower(strings.TrimSpace(model))
	preferThirdParty := strings.Contains(lower, "claude") || strings.Contains(lower, "gpt")
	for _, g := range groups {
		gn := strings.ToLower(g.Name)
		if preferThirdParty && (strings.Contains(gn, "claude") || strings.Contains(gn, "gpt")) {
			active = g
			break
		}
		if !preferThirdParty && strings.Contains(gn, "gemini") {
			active = g
			break
		}
	}
	id := "antigravity"
	name := active.Name
	copied := make([]quotaGroup, len(groups))
	copy(copied, groups)
	var copiedCredits *creditsInfo
	if credits != nil {
		c := *credits
		copiedCredits = &c
	}
	return &rateLimits{
		ID:        &id,
		Name:      &name,
		Primary:   active.Primary,
		Secondary: active.Secondary,
		Groups:    copied,
		Credits:   copiedCredits,
	}
}

const (
	creditsCacheTTL        = 5 * time.Minute
	creditsFailureCooldown = 1 * time.Minute
)

func (r *Router) resolvedModelLocked(c *chat) string {
	model := c.usageModel
	if model == "" {
		model = c.Model
	}
	if client := r.clients[c.Workspace]; client != nil && c.loaded {
		for _, opt := range client.Options(c.Native) {
			if opt.ID == modelOption && opt.CurrentValue != "" {
				return opt.CurrentValue
			}
		}
	}
	return model
}

// quotaWindowCrossedReset reports true when at least one non-zero cached quota
// bucket had a future resetsAt at cachedAt that has now crossed into the past.
// Comparing against cachedAt guarantees an immediate post-reset refresh without
// spin-looping if upstream lags after the reset timestamp.
func quotaWindowCrossedReset(groups []quotaGroup, cachedAt, now time.Time) bool {
	if cachedAt.IsZero() {
		return false
	}
	cachedSec := cachedAt.Unix()
	nowSec := now.Unix()
	for _, g := range groups {
		for _, w := range []*rateWindow{g.Primary, g.Secondary} {
			if w == nil || w.Used == nil || *w.Used <= 0 || w.Resets == nil || *w.Resets <= 0 {
				continue
			}
			if cachedSec < *w.Resets && nowSec >= *w.Resets {
				return true
			}
		}
	}
	return false
}

func (r *Router) setActiveQuotaModel(model string) {
	if strings.TrimSpace(model) == "" {
		return
	}
	r.quotaMu.Lock()
	r.activeQuotaModel = model
	r.quotaMu.Unlock()
}

func (r *Router) recordDeliveredQuota(limits *rateLimits, model string) {
	if limits == nil {
		return
	}
	raw, err := json.Marshal(limits)
	if err != nil {
		return
	}
	r.quotaMu.Lock()
	r.lastQuotaJSON = string(raw)
	if strings.TrimSpace(model) != "" {
		r.activeQuotaModel = model
	}
	r.quotaMu.Unlock()
}

func (r *Router) startBackgroundQuotaRefresh(workspace, model string, emit func(string, json.RawMessage), wait chan struct{}) {
	r.mu.Lock()
	if !r.closing {
		if emit == nil {
			emit = r.quotaEmit
		}
		r.quotaWG.Add(1)
		r.mu.Unlock()
		go func() {
			defer r.quotaWG.Done()
			defer func() {
				r.quotaMu.Lock()
				r.quotaRefreshing = false
				if r.quotaWait == wait {
					r.quotaWait = nil
				}
				close(wait)
				r.quotaMu.Unlock()
			}()
			r.emitQuotaUpdate(workspace, model, emit)
		}()
		return
	}
	r.mu.Unlock()
	r.quotaMu.Lock()
	r.quotaRefreshing = false
	if r.quotaWait == wait {
		r.quotaWait = nil
	}
	close(wait)
	r.quotaMu.Unlock()
}

func (r *Router) triggerUsageRefreshIfStale(workspace, model string, emit func(string, json.RawMessage)) {
	r.mu.Lock()
	ttl := r.quotaTTL
	closing := r.closing
	if emit == nil {
		emit = r.quotaEmit
	}
	r.mu.Unlock()
	if closing || ttl <= 0 || emit == nil {
		return
	}
	now := time.Now()
	r.quotaMu.Lock()
	stale := r.quotaAt.IsZero() || len(r.quotaGroups) == 0 ||
		now.Sub(r.quotaAt) >= ttl ||
		quotaWindowCrossedReset(r.quotaGroups, r.quotaAt, now)
	if !stale || r.quotaRefreshing {
		r.quotaMu.Unlock()
		return
	}
	wait := make(chan struct{})
	r.quotaRefreshing = true
	r.quotaWait = wait
	r.quotaMu.Unlock()

	r.startBackgroundQuotaRefresh(workspace, model, emit, wait)
}

func (r *Router) readUsageQuota(ctx context.Context, workspace, model string, force bool) *rateLimits {
	r.mu.Lock()
	ttl := r.quotaTTL
	closing := r.closing
	r.mu.Unlock()

	now := time.Now()
	r.quotaMu.Lock()
	hasCache := ttl > 0 && !r.quotaAt.IsZero() && len(r.quotaGroups) > 0
	if !force && hasCache {
		cached := rateLimitsForModel(r.quotaGroups, r.quotaCredits, model)
		stale := now.Sub(r.quotaAt) >= ttl || quotaWindowCrossedReset(r.quotaGroups, r.quotaAt, now)
		shouldRefresh := stale && !r.quotaRefreshing && !closing
		var refreshWait chan struct{}
		if shouldRefresh {
			refreshWait = make(chan struct{})
			r.quotaRefreshing = true
			r.quotaWait = refreshWait
		}
		r.quotaMu.Unlock()
		r.recordDeliveredQuota(cached, model)
		if shouldRefresh {
			r.startBackgroundQuotaRefresh(workspace, model, nil, refreshWait)
		}
		return cached
	}
	var wait chan struct{}
	if !force && ttl > 0 && r.quotaRefreshing && r.quotaWait != nil {
		wait = r.quotaWait
	}
	r.quotaMu.Unlock()

	if wait != nil {
		select {
		case <-wait:
			r.quotaMu.Lock()
			if !r.quotaAt.IsZero() && len(r.quotaGroups) > 0 {
				cached := rateLimitsForModel(r.quotaGroups, r.quotaCredits, model)
				r.quotaMu.Unlock()
				r.recordDeliveredQuota(cached, model)
				return cached
			}
			r.quotaMu.Unlock()
		case <-ctx.Done():
			return nil
		}
	}

	limits, _ := r.fetchUsageQuota(ctx, workspace, model, force)
	r.recordDeliveredQuota(limits, model)
	return limits
}

// fetchUsageQuota runs agy /usage (and /credits when stale or forced) and returns
// (limits, fresh). fresh is false when a newer probe already updated the cache while
// this call was in flight, preventing stale overwrites and regressive events.
func (r *Router) fetchUsageQuota(ctx context.Context, workspace, model string, forceCredits bool) (*rateLimits, bool) {
	r.mu.Lock()
	ttl := r.quotaTTL
	binary := r.binary
	env := r.childEnvironment()
	if workspace == "" {
		workspace = r.workspace
	}
	r.mu.Unlock()

	path, err := exec.LookPath(binary)
	if err != nil {
		return nil, false
	}
	if ws, err := canonical(workspace); err == nil {
		workspace = ws
	}
	qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()

	probeStartedAt := time.Now()
	r.quotaMu.Lock()
	needCredits := forceCredits || ttl <= 0 || r.creditsAt.IsZero() || probeStartedAt.Sub(r.creditsAt) >= creditsCacheTTL
	r.quotaMu.Unlock()

	runArgsJSON := func(args ...string) []byte {
		cmd := exec.CommandContext(qctx, path, args...)
		cmd.Dir = workspace
		cmd.Env = env
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &limitedWriter{dst: &stdout, remaining: 128 * 1024}
		cmd.Stderr = &limitedWriter{dst: &stderr, remaining: 4096}
		if err := cmd.Run(); err != nil {
			return nil
		}
		return stdout.Bytes()
	}

	var (
		usageRaw   []byte
		creditsRaw []byte
		wg         sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if raw := runArgsJSON("usage", "--json"); len(parseUsageGroups(raw)) > 0 {
			usageRaw = raw
			return
		}
		usageRaw = runArgsJSON("-p", "/usage", "--output-format", "json")
	}()
	if needCredits {
		wg.Add(1)
		go func() {
			defer wg.Done()
			creditsRaw = runArgsJSON("-p", "/credits", "--output-format", "json")
		}()
	}
	wg.Wait()

	groups := parseUsageGroups(usageRaw)
	if len(groups) == 0 {
		return nil, false
	}
	var parsedCredits *creditsInfo
	if needCredits {
		parsedCredits = parseCreditsOutput(creditsRaw)
	}
	r.quotaMu.Lock()
	if ttl > 0 && !r.quotaAt.IsZero() && r.quotaAt.After(probeStartedAt) {
		latest := rateLimitsForModel(r.quotaGroups, r.quotaCredits, model)
		r.quotaMu.Unlock()
		return latest, false
	}
	credits := r.quotaCredits
	if needCredits {
		if parsedCredits != nil {
			credits = parsedCredits
			if ttl > 0 {
				r.quotaCredits = parsedCredits
				r.creditsAt = probeStartedAt
			}
		} else if ttl > 0 {
			// Apply a 1-minute failure cooldown so broken/null /credits does not
			// re-spawn on every background refresh while keeping force_reload immediate.
			r.creditsAt = probeStartedAt.Add(-(creditsCacheTTL - creditsFailureCooldown))
		}
	}
	if ttl > 0 {
		r.quotaGroups = groups
		r.quotaAt = probeStartedAt
	}
	r.quotaMu.Unlock()
	return rateLimitsForModel(groups, credits, model), true
}

func (r *Router) emitQuotaUpdate(workspace, model string, emit func(string, json.RawMessage)) {
	if r.ctx.Err() != nil {
		return
	}
	limits, fresh := r.fetchUsageQuota(r.ctx, workspace, model, false)
	if !fresh || limits == nil || emit == nil {
		return
	}
	r.quotaMu.Lock()
	effectiveModel := model
	if r.activeQuotaModel != "" {
		effectiveModel = r.activeQuotaModel
	}
	if effectiveModel != model && len(r.quotaGroups) > 0 {
		limits = rateLimitsForModel(r.quotaGroups, r.quotaCredits, effectiveModel)
	}
	r.quotaMu.Unlock()
	if limits == nil {
		return
	}
	raw, err := json.Marshal(limits)
	if err != nil {
		return
	}
	r.quotaMu.Lock()
	unchanged := string(raw) == r.lastQuotaJSON
	if !unchanged {
		r.lastQuotaJSON = string(raw)
	}
	r.quotaMu.Unlock()
	if unchanged {
		return
	}
	emitEvent(emit, "account/rateLimits/updated", map[string]any{"rateLimits": limits})
}
