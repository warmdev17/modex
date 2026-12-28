package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type WorkspaceFileEntry struct {
	Path         string `json:"path"`
	RelativePath string `json:"relative_path"`
	Name         string `json:"name"`
	Size         int64  `json:"size"`
}

type workspaceFilesSnapshot struct {
	files     []WorkspaceFileEntry
	truncated bool
	at        time.Time
}

var (
	workspaceFilesMu    sync.Mutex
	workspaceFilesCache = map[string]workspaceFilesSnapshot{}
)

const (
	workspaceFilesMaxIndex = 4000
	workspaceFilesCacheTTL = 30 * time.Second
)

var skippedWorkspaceDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"build":        true,
	".gradle":      true,
	".modex":       true,
	"target":       true,
	"dist":         true,
	".venv":        true,
	"__pycache__":  true,
}

func ListWorkspaceFiles(ctx context.Context, cwd string, rawParams json.RawMessage) (any, error) {
	p := map[string]json.RawMessage{}
	if len(rawParams) > 0 && string(rawParams) != "null" {
		if json.Unmarshal(rawParams, &p) != nil || p == nil {
			return nil, errors.New("params must be an object")
		}
	}
	for k := range p {
		if k != "workspace" && k != "query" && k != "limit" {
			return nil, errors.New("unknown parameter")
		}
	}
	if raw, ok := p["workspace"]; ok {
		var ws string
		if json.Unmarshal(raw, &ws) != nil || !filepath.IsAbs(ws) || strings.ContainsAny(ws, "\r\n\x00") || len(ws) > 32768 {
			return nil, errors.New("workspace must be an absolute path")
		}
		cwd = ws
	}
	query := ""
	if raw, ok := p["query"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &query) != nil || len(query) > 256 || strings.ContainsAny(query, "\r\n\x00") {
			return nil, errors.New("invalid query")
		}
	}
	limit := 100
	if raw, ok := p["limit"]; ok {
		if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 200 {
			return nil, errors.New("limit must be 1..200")
		}
	}
	canonicalRoot, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, errors.New("workspace is unavailable")
	}
	info, err := os.Stat(canonicalRoot)
	if err != nil || !info.IsDir() {
		return nil, errors.New("workspace is unavailable")
	}

	snap := loadWorkspaceFilesSnapshot(ctx, canonicalRoot)
	q := strings.ToLower(strings.TrimSpace(query))
	matches := make([]WorkspaceFileEntry, 0, min(limit, len(snap.files)))
	secondary := make([]WorkspaceFileEntry, 0)
	for _, entry := range snap.files {
		if q == "" {
			matches = append(matches, entry)
			if len(matches) >= limit {
				break
			}
			continue
		}
		lowerName := strings.ToLower(entry.Name)
		lowerRel := strings.ToLower(entry.RelativePath)
		if strings.Contains(lowerName, q) {
			matches = append(matches, entry)
		} else if strings.Contains(lowerRel, q) {
			secondary = append(secondary, entry)
		}
	}
	if q != "" {
		matches = append(matches, secondary...)
		if len(matches) > limit {
			matches = matches[:limit]
		}
	}
	return map[string]any{
		"workspace": canonicalRoot,
		"files":     matches,
		"truncated": snap.truncated || (q == "" && len(snap.files) > limit),
	}, nil
}

func loadWorkspaceFilesSnapshot(ctx context.Context, root string) workspaceFilesSnapshot {
	workspaceFilesMu.Lock()
	if snap, ok := workspaceFilesCache[root]; ok && time.Since(snap.at) < workspaceFilesCacheTTL {
		workspaceFilesMu.Unlock()
		return snap
	}
	workspaceFilesMu.Unlock()

	files, truncated, ok := indexWorkspaceViaGit(ctx, root)
	if !ok {
		files, truncated = indexWorkspaceViaWalk(ctx, root)
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].RelativePath < files[j].RelativePath
	})
	snap := workspaceFilesSnapshot{files: files, truncated: truncated, at: time.Now()}
	workspaceFilesMu.Lock()
	if len(workspaceFilesCache) >= 32 {
		clear(workspaceFilesCache)
	}
	workspaceFilesCache[root] = snap
	workspaceFilesMu.Unlock()
	return snap
}

func cleanIndexGitEnv() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "GIT_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "GIT_TERMINAL_PROMPT=0")
}

func indexWorkspaceViaGit(ctx context.Context, root string) ([]WorkspaceFileEntry, bool, bool) {
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return nil, false, false
	}
	gitCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(gitCtx, "git", "-c", "core.fsmonitor=false", "-C", root, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	cmd.Env = cleanIndexGitEnv()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, false
	}
	if err := cmd.Start(); err != nil {
		return nil, false, false
	}
	const maxIndexStdoutBytes = 8 * 1024 * 1024
	out, readErr := io.ReadAll(io.LimitReader(stdout, maxIndexStdoutBytes+1))
	hitByteLimit := int64(len(out)) > maxIndexStdoutBytes
	if hitByteLimit {
		out = out[:maxIndexStdoutBytes]
		cancel()
	}
	_ = stdout.Close()
	waitErr := cmd.Wait()
	if readErr != nil || (waitErr != nil && !hitByteLimit) {
		return nil, false, false
	}
	parts := bytes.Split(out, []byte{0})
	entries := make([]WorkspaceFileEntry, 0, min(len(parts), workspaceFilesMaxIndex))
	truncated := hitByteLimit
	for _, raw := range parts {
		if len(raw) == 0 {
			continue
		}
		rel := filepath.ToSlash(string(raw))
		if strings.ContainsAny(rel, "\r\n\x00") || strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
			continue
		}
		abs := filepath.Join(root, filepath.FromSlash(rel))
		st, err := os.Lstat(abs)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		if len(entries) >= workspaceFilesMaxIndex {
			truncated = true
			break
		}
		entries = append(entries, WorkspaceFileEntry{
			Path:         abs,
			RelativePath: rel,
			Name:         filepath.Base(rel),
			Size:         st.Size(),
		})
	}
	return entries, truncated, true
}

func indexWorkspaceViaWalk(ctx context.Context, root string) ([]WorkspaceFileEntry, bool) {
	entries := make([]WorkspaceFileEntry, 0, 256)
	truncated := false
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if path == root {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if skippedWorkspaceDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if strings.ContainsAny(rel, "\r\n\x00") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if len(entries) >= workspaceFilesMaxIndex {
			truncated = true
			return fs.SkipAll
		}
		entries = append(entries, WorkspaceFileEntry{
			Path:         path,
			RelativePath: rel,
			Name:         name,
			Size:         info.Size(),
		})
		return nil
	})
	return entries, truncated
}
