package antigravity

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/acp"
)

const defaultBinaryCheckInterval = 5 * time.Second

type binaryIdentity struct {
	path string
	info os.FileInfo
}

func resolveBinaryIdentity(bin string) (binaryIdentity, bool) {
	trimmed := strings.TrimSpace(bin)
	if trimmed == "" {
		return binaryIdentity{}, false
	}
	resolved := trimmed
	if !strings.ContainsRune(trimmed, filepath.Separator) {
		looked, err := exec.LookPath(trimmed)
		if err != nil {
			return binaryIdentity{}, false
		}
		resolved = looked
	} else if _, err := os.Stat(resolved); err != nil {
		if looked, lookErr := exec.LookPath(trimmed); lookErr == nil {
			resolved = looked
		} else {
			return binaryIdentity{}, false
		}
	}
	if target, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = target
	}
	if abs, err := filepath.Abs(resolved); err == nil {
		resolved = abs
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return binaryIdentity{}, false
	}
	return binaryIdentity{path: resolved, info: info}, true
}

func (a binaryIdentity) equal(b binaryIdentity) bool {
	return a.path != "" && a.path == b.path && a.info != nil && b.info != nil &&
		os.SameFile(a.info, b.info) && a.info.Size() == b.info.Size() && a.info.ModTime().Equal(b.info.ModTime())
}

// SetBinaryCheckInterval configures how often checkBinaryUpdated stats the agy binary.
// Passing 0 disables throttling so every entry point checks immediately (useful in tests).
func (r *Router) SetBinaryCheckInterval(d time.Duration) {
	r.mu.Lock()
	if d < 0 {
		d = 0
	}
	r.binaryCheckInterval = d
	r.binaryCheckIntervalSet = true
	r.mu.Unlock()
}

func (r *Router) currentBinaryEpoch() uint64 {
	r.mu.Lock()
	ep := r.binaryEpoch
	r.mu.Unlock()
	return ep
}

// checkBinaryUpdated detects when the on-disk agy executable has been replaced or
// modified (e.g. by upstream auto-update or `agy update`). When a change is detected,
// r.binaryEpoch advances monotonically so all cached catalogs, skills, readiness,
// and discovery entries self-invalidate without blocking on slow subprocess locks,
// and running ACP clients are marked binary-stale so idle workspaces recycle
// automatically without killing active turns.
//
// Lock ordering: binaryCheckMu serializes stat/compare outside r.mu and is never
// acquired while holding r.mu. No cache mutexes (modelsMu, skillsMu, readinessMu)
// are acquired here, preventing head-of-line blocking on turn/interrupt.
func (r *Router) checkBinaryUpdated() bool {
	if r == nil {
		return false
	}
	r.binaryCheckMu.Lock()
	defer r.binaryCheckMu.Unlock()

	r.mu.Lock()
	binary := r.binary
	hasBaseline := r.hasBinaryID
	lastCheck := r.lastBinaryCheck
	interval := defaultBinaryCheckInterval
	if r.binaryCheckIntervalSet {
		interval = r.binaryCheckInterval
	}
	if hasBaseline && interval > 0 && time.Since(lastCheck) < interval {
		r.mu.Unlock()
		return false
	}
	r.mu.Unlock()

	nextID, ok := resolveBinaryIdentity(binary)

	r.mu.Lock()
	if r.binary != binary {
		r.mu.Unlock()
		return false
	}
	r.lastBinaryCheck = time.Now()
	if !ok {
		r.mu.Unlock()
		return false
	}
	if !r.hasBinaryID {
		r.binaryID = nextID
		r.hasBinaryID = true
		r.mu.Unlock()
		return false
	}
	if r.binaryID.equal(nextID) {
		r.mu.Unlock()
		return false
	}
	r.binaryID = nextID
	r.binaryEpoch++
	r.lastModels = nil
	r.lastModelsWS = ""
	r.lastModelsEpoch = 0
	r.discoveryAt = nil
	r.discoveryClientStale = true
	if r.binaryStaleClients == nil {
		r.binaryStaleClients = map[*acp.Client]bool{}
	}
	for _, c := range r.clients {
		if c != nil {
			r.binaryStaleClients[c] = true
		}
	}
	r.mu.Unlock()

	return true
}
