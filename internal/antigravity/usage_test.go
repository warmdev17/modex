package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestParseUsageGroupsAndModelSelection(t *testing.T) {
	raw := []byte(`{
		"conversation_id": "",
		"status": "SUCCESS",
		"command": {
			"name": "usage",
			"data": {
				"groups": [
					{
						"name": "Gemini Models",
						"buckets": [
							{"id": "gemini-weekly", "window": "weekly", "remaining_fraction": 0.6532, "reset_time": "2026-12-05T00:16:52Z"},
							{"id": "gemini-5h", "window": "5h", "remaining_fraction": 0.70, "reset_time": "2026-11-29T10:51:21Z"}
						]
					},
					{
						"name": "Claude and GPT models",
						"buckets": [
							{"id": "3p-weekly", "window": "weekly", "remaining_fraction": 1.0, "reset_time": "1970-01-01T00:00:00Z"},
							{"id": "3p-5h", "window": "5h", "remaining_fraction": 0.85, "reset_time": "2026-11-29T11:00:00Z"}
						]
					}
				]
			}
		}
	}`)
	groups := parseUsageGroups(raw)
	if len(groups) != 2 {
		t.Fatalf("got %d groups, want 2", len(groups))
	}
	if groups[0].Name != "Gemini Models" || groups[0].Primary == nil || groups[0].Secondary == nil {
		t.Fatalf("unexpected gemini group: %+v", groups[0])
	}
	if *groups[0].Primary.Used != 30.0 || *groups[0].Primary.Duration != 300 || groups[0].Primary.Resets == nil {
		t.Fatalf("unexpected gemini 5h window: %+v", groups[0].Primary)
	}
	if *groups[0].Secondary.Used != 34.7 || *groups[0].Secondary.Duration != 10080 || groups[0].Secondary.Resets == nil {
		t.Fatalf("unexpected gemini weekly window: %+v", groups[0].Secondary)
	}
	if groups[1].Secondary == nil || groups[1].Secondary.Resets != nil {
		t.Fatalf("expected epoch reset_time to become nil, got %+v", groups[1].Secondary)
	}

	gem := rateLimitsForModel(groups, &creditsInfo{Remaining: 42}, "gemini-4-neon-high")
	if gem == nil || *gem.ID != "antigravity" || *gem.Name != "Gemini Models" || len(gem.Groups) != 2 || gem.Credits == nil || gem.Credits.Remaining != 42 {
		t.Fatalf("unexpected gemini rateLimits: %+v", gem)
	}
	claude := rateLimitsForModel(groups, nil, "claude-sonnet-5-5-high")
	if claude == nil || *claude.Name != "Claude and GPT models" || *claude.Primary.Used != 15.0 || claude.Credits != nil {
		t.Fatalf("unexpected claude rateLimits: %+v", claude)
	}
	if c := parseCreditsOutput([]byte(`{"status":"SUCCESS","command":{"name":"credits","data":{"remaining_credits":12.5}}}`)); c == nil || c.Remaining != 12.5 {
		t.Fatalf("unexpected parsed credits: %+v", c)
	}
	if parseCreditsOutput([]byte(`{"status":"ERROR"}`)) != nil {
		t.Fatal("expected nil for error credits payload")
	}

	if parseUsageGroups([]byte(`not json`)) != nil {
		t.Fatal("expected nil for invalid json")
	}
	if parseUsageGroups([]byte(`{"status":"ERROR"}`)) != nil {
		t.Fatal("expected nil for error status")
	}
}

func TestReadUsageQuotaCachesAndFailsSoft(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	counter := filepath.Join(dir, "count")
	script := filepath.Join(dir, "fake-agy")
	body := `#!/bin/sh
if [ "$2" = "/credits" ]; then
  echo '{"status":"SUCCESS","command":{"name":"credits","data":{"remaining_credits":5}}}'
  exit 0
fi
echo x >> ` + counter + `
cat << 'EOF'
{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.75,"reset_time":"2026-11-29T10:00:00Z"},{"window":"weekly","remaining_fraction":0.5,"reset_time":"2026-12-05T00:00:00Z"}]}]}}}
EOF
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}

	r := New(context.Background(), script, dir, dir)
	defer r.Close()
	r.SetUsageCacheTTL(time.Minute)

	first := r.readUsageQuota(context.Background(), dir, "gemini-4-neon-high", false)
	if first == nil || first.Primary == nil || *first.Primary.Used != 25.0 || first.Credits == nil || first.Credits.Remaining != 5 {
		t.Fatalf("unexpected first quota: %+v", first)
	}
	second := r.readUsageQuota(context.Background(), dir, "gemini-4-neon-high", false)
	if second == nil || second.Primary == nil || *second.Primary.Used != 25.0 {
		t.Fatalf("unexpected cached quota: %+v", second)
	}
	data, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 2 { // single "x\n"
		t.Fatalf("expected 1 subprocess call due to cache, got counter %q", string(data))
	}
	// Force reload bypasses cache.
	forced := r.readUsageQuota(context.Background(), dir, "gemini-4-neon-high", true)
	if forced == nil || forced.Primary == nil {
		t.Fatalf("unexpected forced quota: %+v", forced)
	}
	data, _ = os.ReadFile(counter)
	if len(data) != 4 {
		t.Fatalf("expected 2 subprocess calls after force reload, got counter %q", string(data))
	}

	// Failing binary fails soft to nil.
	badScript := filepath.Join(dir, "bad-agy")
	if err := os.WriteFile(badScript, []byte("#!/bin/sh\nexit 2\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r2 := New(context.Background(), badScript, dir, dir)
	defer r2.Close()
	if got := r2.readUsageQuota(context.Background(), dir, "", false); got != nil {
		t.Fatalf("expected nil on exit 2, got %+v", got)
	}
}

func TestDiscoveryCacheTTL(t *testing.T) {
	dir := t.TempDir()
	r := New(context.Background(), "agy", dir, dir)
	defer r.Close()

	// Default TTL is 0 (caching disabled unless configured).
	r.markDiscoveryFresh(dir, true, "env", r.currentBinaryEpoch())
	if _, _, ok := r.discoveryCacheHit(dir, true, "env"); ok {
		t.Fatal("expected cache disabled when discoveryTTL == 0")
	}

	r.SetDiscoveryCacheTTL(time.Minute)
	r.markDiscoveryFresh(dir, true, "env", r.currentBinaryEpoch())
	if stale, refreshAll, ok := r.discoveryCacheHit(dir, true, "env"); !ok || stale || !refreshAll {
		t.Fatalf("expected fresh all-workspace hit, got stale=%v refreshAll=%v ok=%v", stale, refreshAll, ok)
	}
	if stale, refreshAll, ok := r.discoveryCacheHit("/other", false, "env"); !ok || stale || !refreshAll {
		t.Fatalf("expected all-workspace scan to satisfy single-workspace check with refreshAll=true, got stale=%v refreshAll=%v ok=%v", stale, refreshAll, ok)
	}
	if _, _, ok := r.discoveryCacheHit(dir, true, "other-env"); ok {
		t.Fatal("expected mismatched envKey to miss discovery cache")
	}

	// Age in [ttl/2, ttl) is stale hit with refreshAll preserved.
	r.mu.Lock()
	r.discoveryAt[discoveryCacheKey{workspace: dir, all: true}] = discoveryCacheEntry{at: time.Now().Add(-35 * time.Second), envKey: "env"}
	r.mu.Unlock()
	if stale, refreshAll, ok := r.discoveryCacheHit("/other", false, "env"); !ok || !stale || !refreshAll {
		t.Fatalf("expected stale hit with refreshAll=true, got stale=%v refreshAll=%v ok=%v", stale, refreshAll, ok)
	}

	// Age >= ttl expires and misses cache.
	r.mu.Lock()
	r.discoveryAt[discoveryCacheKey{workspace: dir, all: true}] = discoveryCacheEntry{at: time.Now().Add(-65 * time.Second), envKey: "env"}
	r.mu.Unlock()
	if _, _, ok := r.discoveryCacheHit(dir, true, "env"); ok {
		t.Fatal("expected expired entry (age >= ttl) to miss discovery cache")
	}
}

func TestEmitQuotaUpdateDeduplicatesAndEmitsChanges(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	remFile := filepath.Join(dir, "remaining")
	if err := os.WriteFile(remFile, []byte("0.80"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "fake-agy")
	body := `#!/bin/sh
if [ "$2" = "/credits" ]; then
  echo '{"status":"SUCCESS","command":{"name":"credits","data":{"remaining_credits":12}}}'
  exit 0
fi
REM=$(cat ` + remFile + `)
cat << EOF
{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":$REM,"reset_time":"2026-11-30T10:00:00Z"},{"window":"weekly","remaining_fraction":0.5,"reset_time":"2026-12-05T00:00:00Z"}]}]}}}
EOF
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}

	r := New(context.Background(), script, dir, dir)
	defer r.Close()
	r.SetUsageCacheTTL(5 * time.Second)

	var events []string
	var payloads []json.RawMessage
	emit := func(method string, params json.RawMessage) {
		events = append(events, method)
		payloads = append(payloads, params)
	}

	// First push emits account/rateLimits/updated.
	r.emitQuotaUpdate(dir, "gemini-4-neon-high", emit)
	// Identical response is deduplicated.
	r.emitQuotaUpdate(dir, "gemini-4-neon-high", emit)
	if len(events) != 1 || events[0] != "account/rateLimits/updated" {
		t.Fatalf("expected 1 rateLimits event after duplicate, got %v", events)
	}

	// Changed remaining fraction emits a fresh update.
	if err := os.WriteFile(remFile, []byte("0.60"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.emitQuotaUpdate(dir, "gemini-4-neon-high", emit)
	if len(events) != 2 {
		t.Fatalf("expected 2 events after quota change, got %v", events)
	}
	var parsed struct {
		RateLimits struct {
			LimitID string `json:"limitId"`
			Primary struct {
				UsedPercent float64 `json:"usedPercent"`
			} `json:"primary"`
		} `json:"rateLimits"`
	}
	if err := json.Unmarshal(payloads[1], &parsed); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if parsed.RateLimits.LimitID != "antigravity" || parsed.RateLimits.Primary.UsedPercent != 40.0 {
		t.Fatalf("unexpected rateLimits payload: %+v", parsed)
	}
}

func TestReadUsageQuotaStaleWhileRevalidateIsNonBlocking(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	remFile := filepath.Join(dir, "rem")
	if err := os.WriteFile(remFile, []byte("0.90"), 0o600); err != nil {
		t.Fatal(err)
	}
	slowFlag := filepath.Join(dir, "slow")
	script := filepath.Join(dir, "fake-agy")
	body := `#!/bin/sh
if [ -f ` + slowFlag + ` ]; then
  sleep 0.35
fi
if [ "$2" = "/credits" ]; then
  echo '{"status":"SUCCESS","command":{"name":"credits","data":{"remaining_credits":10}}}'
  exit 0
fi
REM=$(cat ` + remFile + `)
cat << EOF
{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":$REM,"reset_time":"2026-11-30T10:00:00Z"}]}]}}}
EOF
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), script, dir, dir)
	defer r.Close()
	r.SetUsageCacheTTL(40 * time.Millisecond)

	pushed := make(chan json.RawMessage, 2)
	r.mu.Lock()
	r.quotaEmit = func(method string, params json.RawMessage) {
		if method == "account/rateLimits/updated" {
			pushed <- params
		}
	}
	r.mu.Unlock()

	// Cold fetch populates cache.
	first := r.readUsageQuota(context.Background(), dir, "gemini-4-neon", false)
	if first == nil || *first.Primary.Used != 10.0 {
		t.Fatalf("unexpected cold quota: %+v", first)
	}
	// Make refresh slow and wait for TTL to expire.
	_ = os.WriteFile(slowFlag, []byte("1"), 0o600)
	_ = os.WriteFile(remFile, []byte("0.70"), 0o600)
	time.Sleep(60 * time.Millisecond)

	// Stale read must return cached data immediately without waiting 350ms.
	start := time.Now()
	stale := r.readUsageQuota(context.Background(), dir, "gemini-4-neon", false)
	elapsed := time.Since(start)
	if stale == nil || *stale.Primary.Used != 10.0 {
		t.Fatalf("expected stale cached quota, got %+v", stale)
	}
	if elapsed > 100*time.Millisecond {
		t.Fatalf("stale-while-revalidate blocked for %v", elapsed)
	}

	// Background refresh completes and pushes the updated quota.
	select {
	case raw := <-pushed:
		if !json.Valid(raw) {
			t.Fatalf("invalid pushed json: %s", raw)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected background refresh to push account/rateLimits/updated")
	}
	updated := r.readUsageQuota(context.Background(), dir, "gemini-4-neon", false)
	if updated == nil || *updated.Primary.Used != 30.0 {
		t.Fatalf("expected refreshed quota 30.0, got %+v", updated)
	}
}

func TestQuotaResetRefreshEmitsEvenWhenPriorEmittedJSONMatchedResetValue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	remFile := filepath.Join(dir, "rem")
	creditsCounter := filepath.Join(dir, "credits_count")
	if err := os.WriteFile(remFile, []byte("1.0"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "fake-agy")
	body := `#!/bin/sh
if [ "$2" = "/credits" ]; then
  echo x >> ` + creditsCounter + `
  echo '{"status":"SUCCESS","command":{"name":"credits","data":{"remaining_credits":10}}}'
  exit 0
fi
REM=$(cat ` + remFile + `)
cat << EOF
{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":$REM,"reset_time":"2026-12-08T10:00:00Z"}]}]}}}
EOF
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), script, dir, dir)
	defer r.Close()
	r.SetUsageCacheTTL(30 * time.Millisecond)

	pushed := make(chan json.RawMessage, 4)
	r.mu.Lock()
	r.quotaEmit = func(method string, params json.RawMessage) {
		if method == "account/rateLimits/updated" {
			pushed <- params
		}
	}
	r.mu.Unlock()

	// 1. Earlier turn completion emitted 100% remaining (usedPercent=0), populating lastQuotaJSON.
	r.emitQuotaUpdate(dir, "gemini-4-neon", r.quotaEmit)
	select {
	case <-pushed:
	case <-time.After(time.Second):
		t.Fatal("expected initial 100% emit")
	}

	// 2. Synchronous force read observes 84% remaining (usedPercent=16); must sync lastQuotaJSON!
	if err := os.WriteFile(remFile, []byte("0.84"), 0o600); err != nil {
		t.Fatal(err)
	}
	mid := r.readUsageQuota(context.Background(), dir, "gemini-4-neon", true)
	if mid == nil || mid.Primary == nil || *mid.Primary.Used != 16.0 {
		t.Fatalf("expected forced 84%% remaining (16%% used), got %+v", mid)
	}

	// 3. Quota resets back to 100% (identical to step 1!) and TTL expires.
	if err := os.WriteFile(remFile, []byte("1.0"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)

	// Stale read returns 84% immediately and triggers background refresh, which MUST emit 100%!
	stale := r.readUsageQuota(context.Background(), dir, "gemini-4-neon", false)
	if stale == nil || *stale.Primary.Used != 16.0 {
		t.Fatalf("expected stale 16%% used, got %+v", stale)
	}
	select {
	case raw := <-pushed:
		var parsed struct {
			RateLimits struct {
				Primary struct {
					UsedPercent float64 `json:"usedPercent"`
				} `json:"primary"`
			} `json:"rateLimits"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed.RateLimits.Primary.UsedPercent != 0.0 {
			t.Fatalf("expected pushed reset usedPercent=0, got %+v", parsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("background refresh silently dropped 84% -> 100% reset event")
	}

	// Background refresh within creditsCacheTTL must NOT re-spawn /credits (only initial + forced = 2 calls).
	rawCount, err := os.ReadFile(creditsCounter)
	if err != nil {
		t.Fatal(err)
	}
	if len(rawCount) != 4 { // two "x\n" lines: initial emit + force read
		t.Fatalf("expected 2 /credits calls (skipped on background refresh), got %q", string(rawCount))
	}
}

func TestQuotaWindowCrossedResetTriggersEarlyRefreshWithoutSpinLoop(t *testing.T) {
	used := 16.0
	resetSec := int64(1_800_000_000)
	groups := []quotaGroup{{
		Name:    "Gemini Models",
		Primary: &rateWindow{Used: &used, Resets: &resetSec},
	}}

	// Before reset: not crossed.
	if quotaWindowCrossedReset(groups, time.Unix(resetSec-60, 0), time.Unix(resetSec-1, 0)) {
		t.Fatal("should not report crossed before resetsAt")
	}
	// Cached before reset, now at/after reset: crossed!
	if !quotaWindowCrossedReset(groups, time.Unix(resetSec-60, 0), time.Unix(resetSec, 0)) {
		t.Fatal("expected crossed once now >= resetsAt after caching prior to reset")
	}
	// Cached AFTER reset (e.g., upstream lagging with stale reset_time): must NOT spin-loop!
	if quotaWindowCrossedReset(groups, time.Unix(resetSec+2, 0), time.Unix(resetSec+10, 0)) {
		t.Fatal("should not report crossed again when cachedAt is already >= resetsAt")
	}
	// Already 100% remaining (used == 0): no early reset refresh needed.
	zero := 0.0
	groupsZero := []quotaGroup{{
		Name:    "Gemini Models",
		Primary: &rateWindow{Used: &zero, Resets: &resetSec},
	}}
	if quotaWindowCrossedReset(groupsZero, time.Unix(resetSec-60, 0), time.Unix(resetSec+5, 0)) {
		t.Fatal("should not report crossed when usedPercent is 0")
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for marker file %s", path)
}

func TestColdCacheReadUsageQuotaCoalescesWithInFlightWarmup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	usageCount := filepath.Join(dir, "usage_count")
	started := filepath.Join(dir, "started")
	release := filepath.Join(dir, "release")
	script := filepath.Join(dir, "fake-agy")
	body := `#!/bin/sh
if [ "$2" = "/credits" ]; then
  echo '{"status":"SUCCESS","command":{"name":"credits","data":{"remaining_credits":9}}}'
  exit 0
fi
echo x >> ` + usageCount + `
touch ` + started + `
i=0
while [ ! -f ` + release + ` ] && [ "$i" -lt 300 ]; do
  sleep 0.01
  i=$((i+1))
done
echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.75,"reset_time":"2026-12-08T10:00:00Z"}]}]}}}'
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), script, dir, dir)
	defer r.Close()
	r.SetUsageCacheTTL(time.Minute)

	pushed := make(chan json.RawMessage, 2)
	emit := func(method string, params json.RawMessage) {
		if method == "account/rateLimits/updated" {
			pushed <- params
		}
	}

	r.triggerUsageRefreshIfStale(dir, "gemini-4-neon", emit)
	waitForFile(t, started)

	gotCh := make(chan *rateLimits, 1)
	go func() {
		gotCh <- r.readUsageQuota(context.Background(), dir, "gemini-4-neon", false)
	}()
	time.Sleep(40 * time.Millisecond)
	if err := os.WriteFile(release, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-gotCh:
		if got == nil || got.Primary == nil || *got.Primary.Used != 25.0 {
			t.Fatalf("expected coalesced quota 25%% used, got %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for coalesced readUsageQuota")
	}
	r.quotaWG.Wait()

	rawCount, err := os.ReadFile(usageCount)
	if err != nil {
		t.Fatal(err)
	}
	if len(rawCount) != 2 { // single "x\n"
		t.Fatalf("expected 1 coalesced /usage subprocess, got counter %q", string(rawCount))
	}
}

func TestStaleBackgroundQuotaProbeDoesNotOverwriteNewerForceRefresh(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	slowGate := filepath.Join(dir, "slow_gate")
	slowStarted := filepath.Join(dir, "slow_started")
	slowRelease := filepath.Join(dir, "slow_release")
	if err := os.WriteFile(slowGate, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "fake-agy")
	body := `#!/bin/sh
if [ "$2" = "/credits" ]; then
  echo '{"status":"SUCCESS","command":{"name":"credits","data":{"remaining_credits":10}}}'
  exit 0
fi
if mv ` + slowGate + ` ` + slowGate + `.taken 2>/dev/null; then
  touch ` + slowStarted + `
  i=0
  while [ ! -f ` + slowRelease + ` ] && [ "$i" -lt 300 ]; do
    sleep 0.01
    i=$((i+1))
  done
  echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.20,"reset_time":"2026-12-08T10:00:00Z"}]}]}}}'
  exit 0
fi
echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.95,"reset_time":"2026-12-08T10:00:00Z"}]}]}}}'
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), script, dir, dir)
	defer r.Close()
	r.SetUsageCacheTTL(time.Minute)

	var (
		mu     sync.Mutex
		events []json.RawMessage
	)
	emit := func(method string, params json.RawMessage) {
		if method == "account/rateLimits/updated" {
			mu.Lock()
			events = append(events, params)
			mu.Unlock()
		}
	}

	var bg sync.WaitGroup
	bg.Add(1)
	go func() {
		defer bg.Done()
		r.emitQuotaUpdate(dir, "gemini-4-neon", emit)
	}()
	waitForFile(t, slowStarted)

	forced := r.readUsageQuota(context.Background(), dir, "gemini-4-neon", true)
	if forced == nil || forced.Primary == nil || *forced.Primary.Used != 5.0 {
		t.Fatalf("expected forced fresh quota 5%% used, got %+v", forced)
	}
	if err := os.WriteFile(slowRelease, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	bg.Wait()

	cached := r.readUsageQuota(context.Background(), dir, "gemini-4-neon", false)
	if cached == nil || cached.Primary == nil || *cached.Primary.Used != 5.0 {
		t.Fatalf("stale probe overwrote newer forced quota: got %+v", cached)
	}
	mu.Lock()
	eventCount := len(events)
	mu.Unlock()
	if eventCount != 0 {
		t.Fatalf("expected stale probe to suppress regressive emit, got %d event(s)", eventCount)
	}
}

func TestEmitQuotaUpdateProjectsActiveModelAfterChatSwitch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	release := filepath.Join(dir, "release")
	script := filepath.Join(dir, "fake-agy")
	body := `#!/bin/sh
if [ "$2" = "/credits" ]; then
  echo '{"status":"SUCCESS","command":{"name":"credits","data":{"remaining_credits":7}}}'
  exit 0
fi
touch ` + started + `
i=0
while [ ! -f ` + release + ` ] && [ "$i" -lt 300 ]; do
  sleep 0.01
  i=$((i+1))
done
echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.70,"reset_time":"2026-12-08T10:00:00Z"}]},{"name":"Claude and GPT models","buckets":[{"window":"5h","remaining_fraction":0.85,"reset_time":"2026-12-08T11:00:00Z"}]}]}}}'
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), script, dir, dir)
	defer r.Close()
	r.SetUsageCacheTTL(time.Minute)

	pushed := make(chan json.RawMessage, 2)
	emit := func(method string, params json.RawMessage) {
		if method == "account/rateLimits/updated" {
			pushed <- params
		}
	}

	r.triggerUsageRefreshIfStale(dir, "gemini-4-neon-high", emit)
	waitForFile(t, started)
	r.setActiveQuotaModel("claude-sonnet-5-5-high")
	if err := os.WriteFile(release, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	select {
	case raw := <-pushed:
		var parsed struct {
			RateLimits struct {
				LimitName string `json:"limitName"`
				Primary   struct {
					UsedPercent float64 `json:"usedPercent"`
				} `json:"primary"`
			} `json:"rateLimits"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed.RateLimits.LimitName != "Claude and GPT models" || parsed.RateLimits.Primary.UsedPercent != 15.0 {
			t.Fatalf("expected active Claude projection (15%% used), got %+v", parsed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected account/rateLimits/updated event")
	}
	r.quotaWG.Wait()
}

func TestFailedCreditsAppliesOneMinuteCooldownWhileForceRetries(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	creditsCount := filepath.Join(dir, "credits_count")
	script := filepath.Join(dir, "fake-agy")
	body := `#!/bin/sh
if [ "$2" = "/credits" ]; then
  echo x >> ` + creditsCount + `
  exit 1
fi
echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.80,"reset_time":"2026-12-08T10:00:00Z"}]}]}}}'
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), script, dir, dir)
	defer r.Close()
	r.SetUsageCacheTTL(20 * time.Millisecond)

	first := r.readUsageQuota(context.Background(), dir, "gemini-4-neon", false)
	if first == nil || first.Primary == nil || *first.Primary.Used != 20.0 {
		t.Fatalf("unexpected quota: %+v", first)
	}
	time.Sleep(35 * time.Millisecond)

	// Non-forced refresh inside 1-minute failure cooldown must NOT re-spawn /credits.
	r.emitQuotaUpdate(dir, "gemini-4-neon", func(string, json.RawMessage) {})
	rawCount, err := os.ReadFile(creditsCount)
	if err != nil {
		t.Fatal(err)
	}
	if len(rawCount) != 2 {
		t.Fatalf("expected 1 /credits call during failure cooldown, got %q", string(rawCount))
	}

	// Explicit force refresh retries /credits immediately.
	_ = r.readUsageQuota(context.Background(), dir, "gemini-4-neon", true)
	rawCount, err = os.ReadFile(creditsCount)
	if err != nil {
		t.Fatal(err)
	}
	if len(rawCount) != 4 {
		t.Fatalf("expected force refresh to retry /credits immediately (2 calls), got %q", string(rawCount))
	}
}

func TestParseUsageGroupsSkipsOmittedRemainingFractionAndPrefersUsageSubcommand(t *testing.T) {
	// agy 1.5.28+ omits remaining_fraction when a quota bucket's data is unavailable.
	raw := []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
		{"name":"Gemini Models","buckets":[
			{"id":"gemini-weekly","window":"weekly","reset_time":"2026-12-20T00:00:00Z"},
			{"id":"gemini-5h","window":"5h","remaining_fraction":0.9,"reset_time":"2026-12-13T14:00:00Z"}
		]},
		{"name":"Empty Unavailable","buckets":[
			{"id":"unavail","window":"weekly"}
		]}
	]}}}`)
	groups := parseUsageGroups(raw)
	if len(groups) != 1 || groups[0].Primary == nil || *groups[0].Primary.Used != 10.0 || groups[0].Secondary != nil {
		t.Fatalf("expected omitted remaining_fraction bucket to be skipped (not 100%% used), got %+v", groups)
	}
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}

	dir := t.TempDir()
	callsLog := filepath.Join(dir, "usage_calls")
	script := filepath.Join(dir, "fake-agy")
	body := `#!/bin/sh
echo "$*" >> ` + callsLog + `
if [ "$1" = "usage" ] && [ "$2" = "--json" ]; then
  if [ -f ` + filepath.Join(dir, "fail_subcmd") + ` ]; then
    exit 1
  fi
  echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.6}]}]}}}'
  exit 0
fi
if [ "$1" = "-p" ] && [ "$2" = "/usage" ]; then
  echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.4}]}]}}}'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), script, dir, dir)
	defer r.Close()
	lim := r.readUsageQuota(context.Background(), dir, "gemini-4-neon", true)
	if lim == nil || lim.Primary == nil || *lim.Primary.Used != 40.0 {
		t.Fatalf("expected usage --json (60%% remaining -> 40%% used), got %+v", lim)
	}
	// Trigger failure of `agy usage --json` so fallback `-p /usage --output-format json` runs.
	if err := os.WriteFile(filepath.Join(dir, "fail_subcmd"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	lim2 := r.readUsageQuota(context.Background(), dir, "gemini-4-neon", true)
	if lim2 == nil || lim2.Primary == nil || *lim2.Primary.Used != 60.0 {
		t.Fatalf("expected -p /usage fallback (40%% remaining -> 60%% used), got %+v", lim2)
	}
}
