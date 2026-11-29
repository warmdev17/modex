package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os/exec"
	"strings"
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

type rateLimits struct {
	ID        *string      `json:"limitId"`
	Name      *string      `json:"limitName"`
	Primary   *rateWindow  `json:"primary,omitempty"`
	Secondary *rateWindow  `json:"secondary,omitempty"`
	Groups    []quotaGroup `json:"groups,omitempty"`
}

type agyUsagePayload struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					Window            string  `json:"window"`
					RemainingFraction float64 `json:"remaining_fraction"`
					ResetTime         string  `json:"reset_time"`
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
			if math.IsNaN(b.RemainingFraction) || math.IsInf(b.RemainingFraction, 0) {
				continue
			}
			rem := b.RemainingFraction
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

func rateLimitsForModel(groups []quotaGroup, model string) *rateLimits {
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
	return &rateLimits{
		ID:        &id,
		Name:      &name,
		Primary:   active.Primary,
		Secondary: active.Secondary,
		Groups:    copied,
	}
}

func (r *Router) readUsageQuota(ctx context.Context, workspace, model string) *rateLimits {
	r.mu.Lock()
	ttl := r.quotaTTL
	binary := r.binary
	env := r.childEnvironment()
	if workspace == "" {
		workspace = r.workspace
	}
	r.mu.Unlock()

	r.quotaMu.Lock()
	defer r.quotaMu.Unlock()

	if ttl > 0 && !r.quotaAt.IsZero() && time.Since(r.quotaAt) < ttl {
		return rateLimitsForModel(r.quotaGroups, model)
	}

	path, err := exec.LookPath(binary)
	if err != nil {
		return nil
	}
	if ws, err := canonical(workspace); err == nil {
		workspace = ws
	}
	qctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()

	cmd := exec.CommandContext(qctx, path, "-p", "/usage", "--output-format", "json")
	cmd.Dir = workspace
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{dst: &stdout, remaining: 128 * 1024}
	cmd.Stderr = &limitedWriter{dst: &stderr, remaining: 4096}
	if err := cmd.Run(); err != nil {
		// Fail soft: return nil when usage is unsupported (e.g. API key mode or fake test binary).
		return nil
	}
	groups := parseUsageGroups(stdout.Bytes())
	if len(groups) == 0 {
		return nil
	}
	if ttl > 0 {
		r.quotaGroups = groups
		r.quotaAt = time.Now()
	}
	return rateLimitsForModel(groups, model)
}
