package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/hoststate"
)

const (
	// InFlightUploadGrace protects recent incomplete SFTP .upload directories
	// so cleanup never disrupts active mobile transfers.
	InFlightUploadGrace = 1 * time.Hour

	// MaxRetentionDays bounds age retention sliders and CLI/JSON parameters.
	MaxRetentionDays = 3650

	// MaxKeepPerWorkspace bounds per-workspace checkpoint count caps.
	MaxKeepPerWorkspace = 1000
)

// AttachmentsStats summarizes stored phone uploads inside <stateDir>/attachments.
type AttachmentsStats struct {
	Bytes             int64 `json:"bytes"`
	Count             int   `json:"count"`
	InFlightCount     int   `json:"in_flight_count"`
	StalePartialCount int   `json:"stale_partial_count"`
	OldestAgeDays     int   `json:"oldest_age_days"`
}

// CheckpointsStats summarizes shadow Git checkpoints inside <stateDir>/agent-chats/checkpoints.
type CheckpointsStats struct {
	Available             bool  `json:"available"`
	Bytes                 int64 `json:"bytes"`
	CheckpointCount       int   `json:"checkpoint_count"`
	WorkspaceCount        int   `json:"workspace_count"`
	OrphanRepoCount       int   `json:"orphan_repo_count"`
	OrphanRepoBytes       int64 `json:"orphan_repo_bytes"`
	MissingWorkspaceCount int   `json:"missing_workspace_count"`
	MissingWorkspaceBytes int64 `json:"missing_workspace_bytes"`
}

// StatusReport breaks down disk usage inside a host supervisor state directory.
type StatusReport struct {
	StateDir      string           `json:"state_dir"`
	TotalBytes    int64            `json:"total_bytes"`
	Attachments   AttachmentsStats `json:"attachments"`
	Checkpoints   CheckpointsStats `json:"checkpoints"`
	OpenCodeBytes int64            `json:"opencode_bytes"`
	OtherBytes    int64            `json:"other_bytes"`
	CollectedAt   time.Time        `json:"collected_at"`
}

// CleanupRequest selects dry-run or destructive cleanup rules across attachments and checkpoints.
type CleanupRequest struct {
	DryRun                      *bool `json:"dry_run,omitempty"`
	AttachmentsMaxAgeDays       *int  `json:"attachments_max_age_days,omitempty"`
	PruneOrphanCheckpoints      bool  `json:"prune_orphan_checkpoints,omitempty"`
	CheckpointsMaxAgeDays       *int  `json:"checkpoints_max_age_days,omitempty"`
	CheckpointsKeepPerWorkspace *int  `json:"checkpoints_keep_per_workspace,omitempty"`
	RunCheckpointGC             bool  `json:"run_checkpoint_gc,omitempty"`
}

// NormalizedCleanup holds validated defaults ready for execution.
type NormalizedCleanup struct {
	DryRun                      bool
	AttachmentsMaxAgeDays       int // -1 = skip, 0 = all completed/stale, >0 = older than N days
	PruneOrphanCheckpoints      bool
	CheckpointsMaxAgeDays       int // -1 = skip, >0 = older than N days
	CheckpointsKeepPerWorkspace int // -1 = skip, >=0 = keep latest N snapshots
	RunCheckpointGC             bool
}

// CleanupReport summarizes the dry-run preview or applied disk cleanup result.
type CleanupReport struct {
	DryRun                     bool          `json:"dry_run"`
	AttachmentsRemoved         int           `json:"attachments_removed"`
	AttachmentsBytesFreed      int64         `json:"attachments_bytes_freed"`
	AttachmentsSkippedInFlight int           `json:"attachments_skipped_in_flight"`
	CheckpointsRemoved         int           `json:"checkpoints_removed"`
	OrphanReposRemoved         int           `json:"orphan_repos_removed"`
	MissingWorkspacesRemoved   int           `json:"missing_workspaces_removed"`
	CheckpointsBytesFreed      int64         `json:"checkpoints_bytes_freed"`
	GCReposRun                 int           `json:"gc_repos_run"`
	SkippedBusyWorkspaces      int           `json:"skipped_busy_workspaces"`
	TotalBytesFreed            int64         `json:"total_bytes_freed"`
	GCNotesEstimated           bool          `json:"gc_notes_estimated,omitempty"`
	After                      *StatusReport `json:"after,omitempty"`
}

// DecodeCleanupRequestJSON strictly parses and validates wire/CLI JSON parameters.
func DecodeCleanupRequestJSON(raw json.RawMessage) (CleanupRequest, error) {
	var req CleanupRequest
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return req, nil
	}
	if trimmed[0] != '{' {
		return req, errors.New("cleanup params must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, fmt.Errorf("invalid cleanup parameters: %w", err)
	}
	if dec.More() {
		return req, errors.New("unexpected trailing tokens in cleanup parameters")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return req, errors.New("unexpected trailing data in cleanup parameters")
	}
	if _, err := req.Normalize(); err != nil {
		return req, err
	}
	return req, nil
}

// Normalize validates CleanupRequest ranges and applies fail-safe defaults.
func (r CleanupRequest) Normalize() (NormalizedCleanup, error) {
	out := NormalizedCleanup{
		DryRun:                      true,
		AttachmentsMaxAgeDays:       -1,
		PruneOrphanCheckpoints:      r.PruneOrphanCheckpoints,
		CheckpointsMaxAgeDays:       -1,
		CheckpointsKeepPerWorkspace: -1,
		RunCheckpointGC:             r.RunCheckpointGC,
	}
	if r.DryRun != nil {
		out.DryRun = *r.DryRun
	}
	if r.AttachmentsMaxAgeDays != nil {
		v := *r.AttachmentsMaxAgeDays
		if v < -1 || v > MaxRetentionDays {
			return out, fmt.Errorf("attachments_max_age_days must be -1 or between 0 and %d", MaxRetentionDays)
		}
		out.AttachmentsMaxAgeDays = v
	}
	if r.CheckpointsMaxAgeDays != nil {
		v := *r.CheckpointsMaxAgeDays
		if v != -1 && (v < 1 || v > MaxRetentionDays) {
			return out, fmt.Errorf("checkpoints_max_age_days must be -1 or between 1 and %d", MaxRetentionDays)
		}
		out.CheckpointsMaxAgeDays = v
	}
	if r.CheckpointsKeepPerWorkspace != nil {
		v := *r.CheckpointsKeepPerWorkspace
		if v < -1 || v > MaxKeepPerWorkspace {
			return out, fmt.Errorf("checkpoints_keep_per_workspace must be -1 or between 0 and %d", MaxKeepPerWorkspace)
		}
		out.CheckpointsKeepPerWorkspace = v
	}
	return out, nil
}

func validateExistingStateDir(stateDir string) (bool, error) {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return false, errors.New("state directory is required")
	}
	if !filepath.IsAbs(stateDir) {
		return false, errors.New("state directory must be an absolute path")
	}
	if _, err := os.Lstat(stateDir); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if err := hoststate.ValidatePrivateDir(stateDir, "state directory"); err != nil {
		return false, err
	}
	return true, nil
}

func validateSubdirNoSymlink(path, label string) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("%s must not be a symlink", label)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%s must be a directory", label)
	}
	return true, nil
}

type attachmentEntry struct {
	path         string
	bytes        int64
	mtime        time.Time
	inFlight     bool
	stalePartial bool
}

func scanAttachments(ctx context.Context, attachmentsDir string, now time.Time) (AttachmentsStats, []attachmentEntry, error) {
	if ctx != nil && ctx.Err() != nil {
		return AttachmentsStats{}, nil, ctx.Err()
	}
	exists, err := validateSubdirNoSymlink(attachmentsDir, "attachments directory")
	if err != nil || !exists {
		return AttachmentsStats{}, nil, err
	}
	entries, err := os.ReadDir(attachmentsDir)
	if err != nil {
		return AttachmentsStats{}, nil, err
	}
	var stats AttachmentsStats
	var out []attachmentEntry
	var oldestTime time.Time

	for _, entry := range entries {
		if ctx != nil && ctx.Err() != nil {
			return AttachmentsStats{}, nil, ctx.Err()
		}
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		full := filepath.Join(attachmentsDir, entry.Name())
		dirInfo, lerr := os.Lstat(full)
		if lerr != nil || dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
			continue
		}

		item := attachmentEntry{path: full, mtime: dirInfo.ModTime()}
		var fileMTime time.Time
		if children, rerr := os.ReadDir(full); rerr == nil {
			for _, child := range children {
				if child.Type()&os.ModeSymlink != 0 {
					continue
				}
				childPath := filepath.Join(full, child.Name())
				cinfo, cerr := os.Lstat(childPath)
				if cerr != nil || cinfo.Mode()&os.ModeSymlink != 0 {
					continue
				}
				if cinfo.IsDir() {
					item.bytes += dirSizeNoFollow(childPath)
					continue
				}
				if !cinfo.Mode().IsRegular() {
					continue
				}
				item.bytes += cinfo.Size()
				if child.Name() == ".upload" {
					age := now.Sub(cinfo.ModTime())
					if age < InFlightUploadGrace {
						item.inFlight = true
					} else {
						item.stalePartial = true
					}
				}
				if cinfo.ModTime().After(fileMTime) {
					fileMTime = cinfo.ModTime()
				}
			}
		}
		if !fileMTime.IsZero() {
			item.mtime = fileMTime
		}

		stats.Count++
		stats.Bytes += item.bytes
		if item.inFlight {
			stats.InFlightCount++
		} else if item.stalePartial {
			stats.StalePartialCount++
		}
		if oldestTime.IsZero() || item.mtime.Before(oldestTime) {
			oldestTime = item.mtime
		}
		out = append(out, item)
	}

	if stats.Count > 0 && !oldestTime.IsZero() && now.After(oldestTime) {
		stats.OldestAgeDays = int(now.Sub(oldestTime) / (24 * time.Hour))
	}
	return stats, out, nil
}

// Inspect measures host disk usage inside stateDir without modifying files or exposing secrets.
func Inspect(ctx context.Context, stateDir string, cpStore *checkpoint.GitStore, nowFn func() time.Time) (StatusReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return StatusReport{}, ctx.Err()
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	stateDir = filepath.Clean(strings.TrimSpace(stateDir))
	exists, err := validateExistingStateDir(stateDir)
	if err != nil {
		return StatusReport{}, err
	}

	report := StatusReport{
		StateDir:    stateDir,
		CollectedAt: now,
	}
	if cpStore != nil {
		if ctx.Err() != nil {
			return StatusReport{}, ctx.Err()
		}
		report.Checkpoints.Available = true
		st, err := cpStore.StorageStats()
		if err != nil {
			return StatusReport{}, err
		}
		report.Checkpoints.Bytes = st.Bytes
		report.Checkpoints.CheckpointCount = st.CheckpointCount
		report.Checkpoints.WorkspaceCount = st.WorkspaceCount
		report.Checkpoints.OrphanRepoCount = st.OrphanRepoCount
		report.Checkpoints.OrphanRepoBytes = st.OrphanRepoBytes
		report.Checkpoints.MissingWorkspaceCount = st.MissingWorkspaceCount
		report.Checkpoints.MissingWorkspaceBytes = st.MissingWorkspaceBytes
	}

	if !exists {
		report.TotalBytes = report.Checkpoints.Bytes
		return report, nil
	}

	attStats, _, err := scanAttachments(ctx, filepath.Join(stateDir, "attachments"), now)
	if err != nil {
		return StatusReport{}, err
	}
	report.Attachments = attStats

	if ctx.Err() != nil {
		return StatusReport{}, ctx.Err()
	}
	topEntries, err := os.ReadDir(stateDir)
	if err != nil {
		return StatusReport{}, err
	}
	for _, entry := range topEntries {
		if ctx.Err() != nil {
			return StatusReport{}, ctx.Err()
		}
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := entry.Name()
		full := filepath.Join(stateDir, name)
		switch name {
		case "attachments":
			continue
		case "agent-chats":
			if !entry.IsDir() {
				if info, ierr := os.Lstat(full); ierr == nil && info.Mode().IsRegular() {
					report.OtherBytes += info.Size()
				}
				continue
			}
			agentEntries, rerr := os.ReadDir(full)
			if rerr != nil {
				continue
			}
			for _, ae := range agentEntries {
				if ae.Type()&os.ModeSymlink != 0 {
					continue
				}
				afull := filepath.Join(full, ae.Name())
				switch ae.Name() {
				case "checkpoints":
					if cpStore == nil {
						report.Checkpoints.Bytes = entrySizeNoFollow(afull)
					}
				case "opencode":
					report.OpenCodeBytes = entrySizeNoFollow(afull)
				default:
					report.OtherBytes += entrySizeNoFollow(afull)
				}
			}
		default:
			report.OtherBytes += entrySizeNoFollow(full)
		}
	}

	report.TotalBytes = report.Attachments.Bytes + report.Checkpoints.Bytes + report.OpenCodeBytes + report.OtherBytes
	return report, nil
}

// Cleanup previews (dry_run=true by default) or executes bounded host retention across
// attachments and shadow Git checkpoints while skipping active uploads (<1h) and busy workspaces.
func Cleanup(
	ctx context.Context,
	stateDir string,
	cpStore *checkpoint.GitStore,
	req CleanupRequest,
	isWorkspaceBusy func(string) bool,
	nowFn func() time.Time,
) (CleanupReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()

	norm, err := req.Normalize()
	if err != nil {
		return CleanupReport{}, err
	}

	stateDir = filepath.Clean(strings.TrimSpace(stateDir))
	exists, err := validateExistingStateDir(stateDir)
	if err != nil {
		return CleanupReport{}, err
	}

	report := CleanupReport{DryRun: norm.DryRun}

	if exists && norm.AttachmentsMaxAgeDays >= 0 {
		attachmentsDir := filepath.Clean(filepath.Join(stateDir, "attachments"))
		_, items, err := scanAttachments(ctx, attachmentsDir, now)
		if err != nil {
			return CleanupReport{}, err
		}
		cutoff := now.Add(-time.Duration(norm.AttachmentsMaxAgeDays) * 24 * time.Hour)
		for _, item := range items {
			if ctx.Err() != nil {
				return report, ctx.Err()
			}
			if item.inFlight {
				report.AttachmentsSkippedInFlight++
				continue
			}
			if norm.AttachmentsMaxAgeDays > 0 && !item.mtime.Before(cutoff) {
				continue
			}
			if norm.DryRun {
				report.AttachmentsRemoved++
				report.AttachmentsBytesFreed += item.bytes
				continue
			}
			// Re-verify parent confinement, non-symlink dir, and no brand-new .upload before unlinking.
			if filepath.Dir(item.path) != attachmentsDir {
				continue
			}
			linfo, lerr := os.Lstat(item.path)
			if lerr != nil || linfo.Mode()&os.ModeSymlink != 0 || !linfo.IsDir() {
				continue
			}
			if uinfo, uerr := os.Lstat(filepath.Join(item.path, ".upload")); uerr == nil && uinfo.Mode()&os.ModeSymlink == 0 && uinfo.Mode().IsRegular() && now.Sub(uinfo.ModTime()) < InFlightUploadGrace {
				report.AttachmentsSkippedInFlight++
				continue
			}
			if removeErr := os.RemoveAll(item.path); removeErr == nil {
				report.AttachmentsRemoved++
				report.AttachmentsBytesFreed += item.bytes
			}
		}
	}

	wantCPCleanup := norm.PruneOrphanCheckpoints ||
		norm.CheckpointsMaxAgeDays > 0 ||
		norm.CheckpointsKeepPerWorkspace >= 0 ||
		norm.RunCheckpointGC

	if cpStore != nil && wantCPCleanup {
		cpRes, err := cpStore.Cleanup(ctx, checkpoint.CleanupOptions{
			DryRun:           norm.DryRun,
			PruneOrphans:     norm.PruneOrphanCheckpoints,
			MaxAgeDays:       norm.CheckpointsMaxAgeDays,
			KeepPerWorkspace: norm.CheckpointsKeepPerWorkspace,
			RunGC:            norm.RunCheckpointGC,
		}, isWorkspaceBusy)
		if err != nil {
			return report, err
		}
		report.CheckpointsRemoved = cpRes.CheckpointsRemoved
		report.OrphanReposRemoved = cpRes.OrphanReposRemoved
		report.MissingWorkspacesRemoved = cpRes.MissingWorkspacesRemoved
		report.CheckpointsBytesFreed = cpRes.BytesFreed
		report.GCReposRun = cpRes.GCReposRun
		report.SkippedBusyWorkspaces = cpRes.SkippedBusyWorkspaces
		report.GCNotesEstimated = cpRes.GCNotesEstimated
	}

	report.TotalBytesFreed = report.AttachmentsBytesFreed + report.CheckpointsBytesFreed

	if !norm.DryRun {
		after, aerr := Inspect(ctx, stateDir, cpStore, nowFn)
		if aerr == nil {
			report.After = &after
		}
	}
	return report, nil
}

// FormatBytes formats non-negative byte counts in human-readable binary/SI-friendly units.
func FormatBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	val := float64(n)
	idx := 0
	for val >= 1024 && idx < len(units)-1 {
		val /= 1024
		idx++
	}
	if idx == 0 {
		return fmt.Sprintf("%d B", n)
	}
	rounded := math.Round(val*10) / 10
	return fmt.Sprintf("%.1f %s", rounded, units[idx])
}

// FormatStatusText writes a concise, readable summary of host disk usage.
func FormatStatusText(w io.Writer, s StatusReport) {
	fmt.Fprintf(w, "Modex host storage (%s)\n", s.StateDir)
	fmt.Fprintf(w, "  Total:       %s\n", FormatBytes(s.TotalBytes))
	attMeta := fmt.Sprintf("%d items", s.Attachments.Count)
	if s.Attachments.InFlightCount > 0 {
		attMeta += fmt.Sprintf(", %d active upload(s)", s.Attachments.InFlightCount)
	}
	if s.Attachments.StalePartialCount > 0 {
		attMeta += fmt.Sprintf(", %d stale partial", s.Attachments.StalePartialCount)
	}
	if s.Attachments.OldestAgeDays > 0 {
		attMeta += fmt.Sprintf(", oldest %dd", s.Attachments.OldestAgeDays)
	}
	fmt.Fprintf(w, "  Attachments: %s (%s)\n", FormatBytes(s.Attachments.Bytes), attMeta)

	if s.Checkpoints.Available {
		cpMeta := fmt.Sprintf("%d snapshots across %d workspace(s)", s.Checkpoints.CheckpointCount, s.Checkpoints.WorkspaceCount)
		if s.Checkpoints.OrphanRepoCount > 0 {
			cpMeta += fmt.Sprintf(", %d orphan repo(s) [%s]", s.Checkpoints.OrphanRepoCount, FormatBytes(s.Checkpoints.OrphanRepoBytes))
		}
		if s.Checkpoints.MissingWorkspaceCount > 0 {
			cpMeta += fmt.Sprintf(", %d missing workspace(s) [%s]", s.Checkpoints.MissingWorkspaceCount, FormatBytes(s.Checkpoints.MissingWorkspaceBytes))
		}
		fmt.Fprintf(w, "  Checkpoints: %s (%s)\n", FormatBytes(s.Checkpoints.Bytes), cpMeta)
	} else {
		fmt.Fprintf(w, "  Checkpoints: %s (index unavailable)\n", FormatBytes(s.Checkpoints.Bytes))
	}
	if s.OpenCodeBytes > 0 {
		fmt.Fprintf(w, "  OpenCode:    %s (read-only)\n", FormatBytes(s.OpenCodeBytes))
	}
	fmt.Fprintf(w, "  Other state: %s\n", FormatBytes(s.OtherBytes))
}

// FormatCleanupText writes a readable summary of dry-run or applied storage cleanup.
func FormatCleanupText(w io.Writer, r CleanupReport) {
	mode := "Applied"
	verb := "Freed"
	if r.DryRun {
		mode = "Dry run (no files modified; pass --apply to delete)"
		verb = "Would free"
	}
	fmt.Fprintf(w, "Modex cleanup: %s\n", mode)
	estNote := ""
	if r.DryRun && r.GCNotesEstimated {
		estNote = " (+ additional git gc savings)"
	}
	fmt.Fprintf(w, "  %s:       %s%s\n", verb, FormatBytes(r.TotalBytesFreed), estNote)
	fmt.Fprintf(w, "  Attachments: %d removed (%s)", r.AttachmentsRemoved, FormatBytes(r.AttachmentsBytesFreed))
	if r.AttachmentsSkippedInFlight > 0 {
		fmt.Fprintf(w, ", %d active upload(s) kept", r.AttachmentsSkippedInFlight)
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  Checkpoints: %d snapshots, %d orphan repo(s), %d missing workspace(s) (%s)",
		r.CheckpointsRemoved, r.OrphanReposRemoved, r.MissingWorkspacesRemoved, FormatBytes(r.CheckpointsBytesFreed))
	if r.GCReposRun > 0 {
		fmt.Fprintf(w, ", gc ran on %d repo(s)", r.GCReposRun)
	}
	if r.SkippedBusyWorkspaces > 0 {
		fmt.Fprintf(w, ", skipped %d busy workspace(s)", r.SkippedBusyWorkspaces)
	}
	fmt.Fprintln(w)
	if r.After != nil {
		fmt.Fprintf(w, "  Remaining:   %s total\n", FormatBytes(r.After.TotalBytes))
	}
}

func entrySizeNoFollow(path string) int64 {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return 0
	}
	if info.IsDir() {
		return dirSizeNoFollow(path)
	}
	if info.Mode().IsRegular() {
		return info.Size()
	}
	return 0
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
