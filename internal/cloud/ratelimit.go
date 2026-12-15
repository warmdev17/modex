package cloud

import (
	"sync"
	"time"
)

const defaultMaxRateLimiterBuckets = 8192

type rateBucket struct {
	times     []time.Time
	expiresAt time.Time
}

type rateLimiter struct {
	mu         sync.Mutex
	maxBuckets int
	buckets    map[string]rateBucket
}

func newRateLimiter() *rateLimiter {
	return newRateLimiterWithCap(defaultMaxRateLimiterBuckets)
}

func newRateLimiterWithCap(maxBuckets int) *rateLimiter {
	if maxBuckets <= 0 {
		maxBuckets = defaultMaxRateLimiterBuckets
	}
	return &rateLimiter{
		maxBuckets: maxBuckets,
		buckets:    make(map[string]rateBucket),
	}
}

func pruneBucket(times []time.Time, cutoff time.Time) []time.Time {
	kept := times[:0]
	for _, ts := range times {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	return kept
}

func (rl *rateLimiter) sweepLocked(now time.Time) {
	for k, b := range rl.buckets {
		if len(b.times) == 0 || !b.expiresAt.After(now) {
			delete(rl.buckets, k)
		}
	}
}

// Sweep removes expired buckets whose newest entry falls outside their window.
func (rl *rateLimiter) Sweep(now time.Time) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.sweepLocked(now)
}

func (rl *rateLimiter) ensureCapacityLocked(now time.Time, key string) {
	if _, exists := rl.buckets[key]; exists || rl.maxBuckets <= 0 || len(rl.buckets) < rl.maxBuckets {
		return
	}
	rl.sweepLocked(now)
	if len(rl.buckets) < rl.maxBuckets {
		return
	}
	oldestKey := ""
	var oldestExp time.Time
	for k, b := range rl.buckets {
		if oldestKey == "" || b.expiresAt.Before(oldestExp) {
			oldestKey = k
			oldestExp = b.expiresAt
		}
	}
	if oldestKey != "" {
		delete(rl.buckets, oldestKey)
	}
}

// Allow reports whether key may perform an action within limit per window and records the attempt if allowed.
func (rl *rateLimiter) Allow(key string, limit int, window time.Duration) bool {
	return rl.AllowAt(time.Now(), key, limit, window)
}

// AllowAt is the deterministic clock variant of Allow.
func (rl *rateLimiter) AllowAt(now time.Time, key string, limit int, window time.Duration) bool {
	if limit <= 0 || window <= 0 {
		return true
	}
	cutoff := now.Add(-window)
	rl.mu.Lock()
	defer rl.mu.Unlock()

	b, exists := rl.buckets[key]
	kept := pruneBucket(b.times, cutoff)
	if len(kept) >= limit {
		rl.buckets[key] = rateBucket{
			times:     kept,
			expiresAt: kept[len(kept)-1].Add(window),
		}
		return false
	}
	if !exists {
		rl.ensureCapacityLocked(now, key)
	}
	kept = append(kept, now)
	rl.buckets[key] = rateBucket{
		times:     kept,
		expiresAt: now.Add(window),
	}
	return true
}

// Check reports whether key currently has fewer than limit recorded attempts within window without mutating count.
func (rl *rateLimiter) Check(key string, limit int, window time.Duration) bool {
	return rl.CheckAt(time.Now(), key, limit, window)
}

// CheckAt is the deterministic clock variant of Check.
func (rl *rateLimiter) CheckAt(now time.Time, key string, limit int, window time.Duration) bool {
	if limit <= 0 || window <= 0 {
		return true
	}
	cutoff := now.Add(-window)
	rl.mu.Lock()
	defer rl.mu.Unlock()

	b, exists := rl.buckets[key]
	if !exists {
		return true
	}
	kept := pruneBucket(b.times, cutoff)
	if len(kept) == 0 {
		delete(rl.buckets, key)
		return true
	}
	rl.buckets[key] = rateBucket{
		times:     kept,
		expiresAt: kept[len(kept)-1].Add(window),
	}
	return len(kept) < limit
}

// Record appends a single event timestamp for key (e.g. failed bearer authentication).
func (rl *rateLimiter) Record(key string, window time.Duration) {
	rl.RecordAt(time.Now(), key, window)
}

// RecordAt is the deterministic clock variant of Record.
func (rl *rateLimiter) RecordAt(now time.Time, key string, window time.Duration) {
	if window <= 0 {
		return
	}
	cutoff := now.Add(-window)
	rl.mu.Lock()
	defer rl.mu.Unlock()

	b, exists := rl.buckets[key]
	kept := pruneBucket(b.times, cutoff)
	if !exists {
		rl.ensureCapacityLocked(now, key)
	}
	kept = append(kept, now)
	rl.buckets[key] = rateBucket{
		times:     kept,
		expiresAt: now.Add(window),
	}
}
