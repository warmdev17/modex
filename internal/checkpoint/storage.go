package checkpoint

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	defaultOrphanMinAge   = 5 * time.Minute
	cleanupGCTimeout      = 15 * time.Second
	maxRetentionAgeDays   = 3650
	maxRetentionKeepCount = 1000
)

var shadowRepoDirRe = regexp.MustCompile(`^[0-9a-f]{24}\.git$`)

// StorageStats summarizes disk consumption and orphaned artifacts inside GitStore.
type StorageStats struct {
	Bytes                 int64 `json:"bytes"`
	CheckpointCount       int   `json:"checkpoint_count"`
	WorkspaceCount        int   `json:"workspace_count"`
	OrphanRepoCount       int   `json:"orphan_repo_count"`
	OrphanRepoBytes       int64 `json:"orphan_repo_bytes"`
	MissingWorkspaceCount int   `json:"missing_workspace_count"`
	MissingWorkspaceBytes int64 `json:"missing_workspace_bytes"`
}

// CleanupOptions configures dry-run or destructive retention cleanup on GitStore.
type CleanupOptions struct {
	DryRun           bool
	PruneOrphans     bool
	MaxAgeDays       int           // -1 = skip age pruning; >0 = prune snapshots older than N*24h
	KeepPerWorkspace int           // -1 = skip count cap; >=0 = retain newest N snapshots per non-busy workspace
	RunGC            bool          // run bounded `git gc --prune=now` on retained pruned shadow repos
	OrphanMinAge     time.Duration // 0 = default 5m grace; <0 = no minimum age grace (for tests)
}

// CleanupResult reports removed checkpoint items, reclaimed disk bytes, and busy skips.
type CleanupResult struct {
	CheckpointsRemoved       int   `json:"checkpoints_removed"`
	OrphanReposRemoved       int   `json:"orphan_repos_removed"`
	MissingWorkspacesRemoved int   `json:"missing_workspaces_removed"`
	BytesFreed               int64 `json:"bytes_freed"`
	GCReposRun               int   `json:"gc_repos_run"`
	SkippedBusyWorkspaces    int   `json:"skipped_busy_workspaces"`
	GCNotesEstimated         bool  `json:"gc_notes_estimated,omitempty"`
}

// StorageStats inspects indexed checkpoints, missing workspaces, and unreferenced shadow repos.
func (s *GitStore) StorageStats() (StorageStats, error) {
	if s == nil {
		return StorageStats{}, nil
	}
	s.indexMu.Lock()
	cps := append([]Checkpoint(nil), s.checkpoints...)
	s.indexMu.Unlock()

	wsSeen := make(map[string]struct{}, len(cps))
	referencedRepos := make(map[string]struct{}, len(cps))
	missingRepos := make(map[string]struct{})
	for _, cp := range cps {
		ws := strings.TrimSpace(cp.Workspace)
		if ws == "" {
			continue
		}
		repoBase := filepath.Base(s.shadowRepoPath(ws))
		referencedRepos[repoBase] = struct{}{}
		if _, seen := wsSeen[ws]; seen {
			continue
		}
		wsSeen[ws] = struct{}{}
		if _, err := os.Stat(ws); err != nil && os.IsNotExist(err) {
			missingRepos[repoBase] = struct{}{}
		}
	}

	var totalBytes int64
	if info, err := os.Lstat(s.indexPath); err == nil && info.Mode().IsRegular() {
		totalBytes += info.Size()
	}

	entries, err := os.ReadDir(s.reposDir)
	if err != nil && !os.IsNotExist(err) {
		return StorageStats{}, err
	}

	stats := StorageStats{
		CheckpointCount:       len(cps),
		WorkspaceCount:        len(wsSeen),
		MissingWorkspaceCount: len(missingRepos),
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		full := filepath.Join(s.reposDir, entry.Name())
		sz := dirSizeNoFollow(full)
		totalBytes += sz
		if !shadowRepoDirRe.MatchString(entry.Name()) {
			continue
		}
		if _, ref := referencedRepos[entry.Name()]; !ref {
			stats.OrphanRepoCount++
			stats.OrphanRepoBytes += sz
		} else if _, missing := missingRepos[entry.Name()]; missing {
			stats.MissingWorkspaceBytes += sz
		}
	}
	stats.Bytes = totalBytes
	return stats, nil
}

// Cleanup previews or applies checkpoint retention, deleted-workspace cleanup,
// orphan shadow repo removal, and optional shadow-Git compaction while skipping
// any workspace reported busy.
//
// Lock ordering is strictly wsLock -> indexMu (never indexMu -> wsLock) to match
// CaptureBefore/CaptureAfter/Restore and prevent deadlocks.
func (s *GitStore) Cleanup(ctx context.Context, opts CleanupOptions, isWorkspaceBusy func(canonWS string) bool) (CleanupResult, error) {
	if s == nil {
		return CleanupResult{}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var beforeStats StorageStats
	if !opts.DryRun {
		st, err := s.StorageStats()
		if err != nil {
			return CleanupResult{}, err
		}
		beforeStats = st
	}

	now := s.now()
	var ageCutoff time.Time
	hasAgeCutoff := opts.MaxAgeDays > 0
	if hasAgeCutoff {
		days := opts.MaxAgeDays
		if days > maxRetentionAgeDays {
			days = maxRetentionAgeDays
		}
		ageCutoff = now.Add(-time.Duration(days) * 24 * time.Hour)
	}
	hasKeepCap := opts.KeepPerWorkspace >= 0
	keepCap := opts.KeepPerWorkspace
	if keepCap > maxRetentionKeepCount {
		keepCap = maxRetentionKeepCount
	}

	orphanMinAge := opts.OrphanMinAge
	if orphanMinAge == 0 {
		orphanMinAge = defaultOrphanMinAge
	}

	// Snapshot distinct workspaces under indexMu, then release immediately before
	// acquiring any per-workspace lock.
	s.indexMu.Lock()
	wsSet := make(map[string]struct{})
	workspaces := make([]string, 0)
	for _, cp := range s.checkpoints {
		ws := strings.TrimSpace(cp.Workspace)
		if ws == "" {
			continue
		}
		if _, ok := wsSet[ws]; !ok {
			wsSet[ws] = struct{}{}
			workspaces = append(workspaces, ws)
		}
	}
	s.indexMu.Unlock()
	sort.Strings(workspaces)

	busyCheck := func(ws string) bool {
		if isWorkspaceBusy != nil && isWorkspaceBusy(ws) {
			return true
		}
		return s.hasPendingTurnInWorkspace(ws)
	}

	var res CleanupResult
	var estimatedBytes int64
	busySkipped := make(map[string]bool)

	for _, ws := range workspaces {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if busyCheck(ws) {
			busySkipped[ws] = true
			res.SkippedBusyWorkspaces++
			continue
		}

		wsLock := s.workspaceLock(ws)
		wsLock.Lock()

		// Re-check busy status under wsLock before inspecting/mutating index or refs.
		if busyCheck(ws) {
			wsLock.Unlock()
			busySkipped[ws] = true
			res.SkippedBusyWorkspaces++
			continue
		}

		wsMissing := false
		if _, statErr := os.Stat(ws); statErr != nil && os.IsNotExist(statErr) {
			wsMissing = true
		}

		shadowRepo := s.shadowRepoPath(ws)
		removeEntireMissingWS := opts.PruneOrphans && wsMissing

		type cpRef struct {
			idx int
			cp  Checkpoint
		}

		s.indexMu.Lock()
		var wsEntries []cpRef
		for i, cp := range s.checkpoints {
			if cp.Workspace == ws {
				wsEntries = append(wsEntries, cpRef{idx: i, cp: cp})
			}
		}

		dropIdx := make(map[int]bool)
		if removeEntireMissingWS {
			for _, e := range wsEntries {
				dropIdx[e.idx] = true
			}
		} else if len(wsEntries) > 0 && (hasAgeCutoff || hasKeepCap) {
			if hasAgeCutoff {
				for _, e := range wsEntries {
					if !e.cp.CreatedAt.IsZero() && e.cp.CreatedAt.Before(ageCutoff) {
						dropIdx[e.idx] = true
					}
				}
			}
			if hasKeepCap {
				var survivors []cpRef
				for _, e := range wsEntries {
					if !dropIdx[e.idx] {
						survivors = append(survivors, e)
					}
				}
				if len(survivors) > keepCap {
					sort.SliceStable(survivors, func(i, j int) bool {
						if !survivors[i].cp.CreatedAt.Equal(survivors[j].cp.CreatedAt) {
							return survivors[i].cp.CreatedAt.Before(survivors[j].cp.CreatedAt)
						}
						return survivors[i].idx < survivors[j].idx
					})
					excess := len(survivors) - keepCap
					for i := 0; i < excess; i++ {
						dropIdx[survivors[i].idx] = true
					}
				}
			}
		}

		droppedCount := len(dropIdx)
		remainingCount := len(wsEntries) - droppedCount
		var dropped []Checkpoint
		if droppedCount > 0 {
			for _, e := range wsEntries {
				if dropIdx[e.idx] {
					dropped = append(dropped, e.cp)
				}
			}
			if !opts.DryRun {
				prev := append([]Checkpoint(nil), s.checkpoints...)
				kept := make([]Checkpoint, 0, len(s.checkpoints)-droppedCount)
				for i, cp := range s.checkpoints {
					if !dropIdx[i] {
						kept = append(kept, cp)
					}
				}
				s.checkpoints = kept
				if err := s.saveIndexLocked(); err != nil {
					s.checkpoints = prev
					s.indexMu.Unlock()
					wsLock.Unlock()
					return res, err
				}
			}
		}
		s.indexMu.Unlock()

		if removeEntireMissingWS && droppedCount > 0 {
			res.MissingWorkspacesRemoved++
		}
		res.CheckpointsRemoved += droppedCount

		repoExists := false
		if info, err := os.Lstat(shadowRepo); err == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
			repoExists = true
		}

		if opts.DryRun {
			if droppedCount > 0 {
				if remainingCount == 0 && repoExists {
					estimatedBytes += dirSizeNoFollow(shadowRepo)
				} else if repoExists {
					res.GCNotesEstimated = true
				}
			} else if opts.RunGC && len(wsEntries) > 0 && repoExists {
				res.GCNotesEstimated = true
			}
			wsLock.Unlock()
			continue
		}

		// Apply destructive shadow repo changes outside indexMu while still under wsLock.
		if remainingCount == 0 && droppedCount > 0 {
			if repoExists {
				_ = os.RemoveAll(shadowRepo)
			}
			wsLock.Unlock()
			continue
		}

		if droppedCount > 0 && repoExists {
			for _, old := range dropped {
				_, _ = s.runGit(ctx, shadowRepo, "", "", shadowRepo, nil, "update-ref", "-d", "refs/modex/chk/"+old.ID)
				_ = os.Remove(s.skippedSidecarPath(shadowRepo, old.ID))
			}
		}

		if opts.RunGC && (droppedCount > 0 || remainingCount > 0) && repoExists {
			gcCtx, cancel := context.WithTimeout(ctx, cleanupGCTimeout)
			_, gcErr := s.runGit(gcCtx, shadowRepo, "", "", shadowRepo, nil, "gc", "--prune=now")
			cancel()
			if gcErr == nil {
				res.GCReposRun++
			} else if ctx.Err() != nil {
				wsLock.Unlock()
				return res, ctx.Err()
			}
		}

		wsLock.Unlock()
	}

	// Scan unreferenced [0-9a-f]{24}.git directories under reposDir when PruneOrphans is enabled.
	if opts.PruneOrphans {
		if entries, err := os.ReadDir(s.reposDir); err == nil {
			referenced := s.activeRepoBaseSet(busySkipped)
			for _, entry := range entries {
				if ctx.Err() != nil {
					return res, ctx.Err()
				}
				if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() || !shadowRepoDirRe.MatchString(entry.Name()) {
					continue
				}
				if referenced[entry.Name()] {
					continue
				}
				full := filepath.Join(s.reposDir, entry.Name())
				info, lerr := os.Lstat(full)
				if lerr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
					continue
				}
				if orphanMinAge > 0 && now.Sub(info.ModTime()) < orphanMinAge {
					continue
				}
				res.OrphanReposRemoved++
				if opts.DryRun {
					estimatedBytes += dirSizeNoFollow(full)
				} else {
					_ = os.RemoveAll(full)
				}
			}
		}
	}

	if opts.DryRun {
		res.BytesFreed = estimatedBytes
		return res, nil
	}

	if afterStats, err := s.StorageStats(); err == nil && beforeStats.Bytes > afterStats.Bytes {
		res.BytesFreed = beforeStats.Bytes - afterStats.Bytes
	}
	return res, nil
}

func (s *GitStore) hasPendingTurnInWorkspace(canonWS string) bool {
	if s == nil || canonWS == "" {
		return false
	}
	suffix := "\x00" + canonWS
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	for k := range s.pendingTurns {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}

func (s *GitStore) activeRepoBaseSet(extraWorkspaces map[string]bool) map[string]bool {
	out := make(map[string]bool)
	s.indexMu.Lock()
	for _, cp := range s.checkpoints {
		if ws := strings.TrimSpace(cp.Workspace); ws != "" {
			out[filepath.Base(s.shadowRepoPath(ws))] = true
		}
	}
	s.indexMu.Unlock()

	s.wsMuLock.Lock()
	for ws := range s.wsMu {
		if ws := strings.TrimSpace(ws); ws != "" {
			out[filepath.Base(s.shadowRepoPath(ws))] = true
		}
	}
	s.wsMuLock.Unlock()

	s.pendingMu.Lock()
	for k := range s.pendingTurns {
		if idx := strings.LastIndexByte(k, '\x00'); idx >= 0 && idx+1 < len(k) {
			out[filepath.Base(s.shadowRepoPath(k[idx+1:]))] = true
		}
	}
	s.pendingMu.Unlock()

	for ws := range extraWorkspaces {
		if ws := strings.TrimSpace(ws); ws != "" {
			out[filepath.Base(s.shadowRepoPath(ws))] = true
		}
	}
	return out
}

func dirSizeNoFollow(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			return nil
		}
		total += info.Size()
		return nil
	})
	return total
}
