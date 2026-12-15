package main

import (
	"testing"
	"time"

	"github.com/warmdev/modex/internal/cloud"
)

func TestEnvHelpersAndLimitMapping(t *testing.T) {
	t.Setenv("MODEX_TEST_BOOL", "true")
	if !envBool("MODEX_TEST_BOOL", false) {
		t.Fatal("expected envBool true")
	}
	t.Setenv("MODEX_TEST_BOOL", "garbage")
	if !envBool("MODEX_TEST_BOOL", true) {
		t.Fatal("expected envBool fallback true")
	}

	t.Setenv("MODEX_TEST_INT", "64")
	if got := envInt("MODEX_TEST_INT", 10); got != 64 {
		t.Fatalf("expected 64, got %d", got)
	}
	t.Setenv("MODEX_TEST_INT", "nope")
	if got := envInt("MODEX_TEST_INT", 10); got != 10 {
		t.Fatalf("expected fallback 10, got %d", got)
	}

	t.Setenv("MODEX_TEST_DUR", "20m")
	if got := envDuration("MODEX_TEST_DUR", 5*time.Minute); got != 20*time.Minute {
		t.Fatalf("expected 20m, got %v", got)
	}
	t.Setenv("MODEX_TEST_DUR", "0")
	if got := envDuration("MODEX_TEST_DUR", 5*time.Minute); got != 0 {
		t.Fatalf("expected 0, got %v", got)
	}
	t.Setenv("MODEX_TEST_DUR", "invalid")
	if got := envDuration("MODEX_TEST_DUR", 5*time.Minute); got != 5*time.Minute {
		t.Fatalf("expected fallback 5m, got %v", got)
	}

	if got := cfgLimit(0); got != -1 {
		t.Fatalf("expected cfgLimit(0) == -1 (unlimited), got %d", got)
	}
	if got := cfgLimit(32); got != 32 {
		t.Fatalf("expected cfgLimit(32) == 32, got %d", got)
	}
	if got := cfgDuration(0); got != -1 {
		t.Fatalf("expected cfgDuration(0) == -1 (disabled), got %v", got)
	}
	if got := cfgDuration(15 * time.Minute); got != 15*time.Minute {
		t.Fatalf("expected cfgDuration(15m) == 15m, got %v", got)
	}
}

func TestParseServeFlagsMapsUnlimitedAndHardeningDefaults(t *testing.T) {
	opts, err := parseServeFlags([]string{
		"--max-streams-per-owner=0",
		"--client-idle-timeout=0s",
		"--stream-backpressure-timeout=0",
		"--max-web-sessions-per-owner=6",
		"--require-verified-oauth-email",
		"--trust-cf-connecting-ip",
	})
	if err != nil {
		t.Fatalf("parseServeFlags: %v", err)
	}
	lim := opts.storeLimits()
	if lim.MaxWebSessionsPerOwner != 6 {
		t.Fatalf("expected MaxWebSessionsPerOwner=6, got %+v", lim)
	}
	cfg := opts.serverConfig("", "", "", "", nil, nil, cloud.OAuthProviderConfig{}, cloud.OAuthProviderConfig{})
	if cfg.MaxStreamsPerHost != 16 || cfg.MaxTotalStreams != 512 || cfg.MaxPushSubsPerOwner != 8 {
		t.Fatalf("expected positive defaults preserved: %+v", cfg)
	}
	if cfg.MaxStreamsPerOwner != -1 || cfg.ClientIdleTimeout != -1 || cfg.StreamBackpressureTimeout != -1 {
		t.Fatalf("expected zero CLI limits to map to -1 (unlimited/disabled), got %+v", cfg)
	}
	if !cfg.Auth.RequireVerifiedOAuthEmail || !cfg.Auth.TrustCFConnectingIP {
		t.Fatalf("expected OAuth/proxy flags set in AuthConfig: %+v", cfg.Auth)
	}
}
