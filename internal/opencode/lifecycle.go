package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func validSessionName(raw json.RawMessage) (string, error) {
	var name string
	if json.Unmarshal(raw, &name) != nil {
		return "", errors.New("name must be a non-empty single-line string up to 256 bytes")
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 256 || !utf8.ValidString(name) {
		return "", errors.New("name must be a non-empty single-line string up to 256 bytes")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", errors.New("name must be a non-empty single-line string up to 256 bytes")
		}
	}
	return name, nil
}

func registeredThreadMap(v registeredChat) map[string]any {
	m := map[string]any{
		"id":     v.ID,
		"cwd":    v.Workspace,
		"agent":  "opencode",
		"status": map[string]any{"type": "idle"},
	}
	if v.Name != "" {
		m["name"] = v.Name
	}
	if v.Project != "" {
		m["projectId"] = v.Project
	}
	if v.Projectless {
		m["projectless"] = true
	}
	return m
}

func (r *Router) handleArchive(chat registeredChat, method string) (any, bool, error) {
	r.mu.Lock()
	w := r.activeWorkspaceLocked(chat.Source, chat.Workspace)
	r.mu.Unlock()
	if method == "threads/archive" {
		if chat.Goal != nil && chat.Goal.Status == "active" {
			return nil, true, errors.New("session busy")
		}
		if w != nil {
			if w.synth != nil {
				if _, active := w.synth.ActiveTurn(chat.Native); active || w.synth.IsStarting(chat.Native) {
					return nil, true, errors.New("session busy")
				}
			}
			if w.decisions != nil && w.decisions.HasPending(chat.Native) {
				return nil, true, errors.New("session busy")
			}
		}
	}
	archived := method == "threads/archive"
	updated, err := r.registry.setArchived(chat.ID, archived)
	if err != nil {
		return nil, true, err
	}
	if archived {
		return map[string]any{}, true, nil
	}
	return map[string]any{"thread": registeredThreadMap(updated)}, true, nil
}

func (r *Router) handleLifecycle(ctx context.Context, w *managedWorkspace, chat registeredChat, method string, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	switch method {
	case "threads/rename":
		name, err := validSessionName(p["name"])
		if err != nil {
			return nil, true, err
		}
		if err := w.client.UpdateSessionTitle(ctx, chat.Native, name); err != nil {
			return nil, true, err
		}
		updated, err := r.registry.setName(chat.ID, name)
		if err != nil {
			return nil, true, err
		}
		if payload, err := json.Marshal(map[string]any{"threadId": chat.ID, "threadName": name}); err == nil {
			if emit != nil {
				emit("thread/name/updated", payload)
			}
		}
		return map[string]any{"thread": registeredThreadMap(updated)}, true, nil

	case "threads/delete":
		var confirm bool
		if json.Unmarshal(p["confirm"], &confirm) != nil || !confirm {
			return nil, true, errors.New("delete requires explicit confirmation")
		}
		if w.synth != nil {
			if _, active := w.synth.ActiveTurn(chat.Native); active || w.synth.IsStarting(chat.Native) {
				return nil, true, errors.New("session busy")
			}
		}
		if w.decisions != nil && w.decisions.HasPending(chat.Native) {
			return nil, true, errors.New("session busy")
		}
		if err := w.client.DeleteSession(ctx, chat.Native); err != nil && !isSessionNotFoundError(err) {
			return nil, true, err
		}
		if err := r.registry.remove(chat.ID); err != nil {
			return nil, true, err
		}
		r.pruneSubagentsForParent(chat.ID)
		if w.stream != nil {
			w.stream.UnwatchParentSubagents(chat.Native)
			w.stream.UnwatchNative(chat.Native)
		}
		return map[string]any{}, true, nil

	case "threads/fork":
		if chat.Archived {
			return nil, true, errors.New("archived conversation cannot be forked")
		}
		if chat.Goal != nil && chat.Goal.Status == "active" {
			return nil, true, errors.New("source thread is active; refresh before forking")
		}
		if _, active := w.synth.ActiveTurn(chat.Native); active {
			return nil, true, errors.New("source thread is active; refresh before forking")
		}
		forked, err := w.client.ForkSession(ctx, chat.Native)
		if err != nil {
			return nil, true, err
		}
		created, err := r.registry.addWithSource(forked.ID, chat.Workspace, chat.Project, chat.Projectless, chat.Source)
		if err != nil {
			return nil, true, err
		}
		r.registry.touch(created.ID, time.Now().UnixMilli())
		name := strings.TrimSpace(forked.Title)
		if name == "" {
			name = chat.Name
		}
		if name != "" {
			if updated, err := r.registry.setName(created.ID, name); err == nil {
				created = updated
			}
		}
		return map[string]any{"thread": registeredThreadMap(created), "model": ""}, true, nil
	}
	return nil, false, nil
}

func isSessionNotFoundError(err error) bool {
	return errors.Is(err, errRequestFailed) && strings.Contains(err.Error(), "(status 404)")
}

func (r *Router) handleOfflineExternalDelete(chat registeredChat, p map[string]json.RawMessage) (any, bool, error) {
	var confirm bool
	if json.Unmarshal(p["confirm"], &confirm) != nil || !confirm {
		return nil, true, errors.New("delete requires explicit confirmation")
	}
	r.mu.Lock()
	w := r.activeWorkspaceLocked(chat.Source, chat.Workspace)
	r.mu.Unlock()
	if w != nil {
		if w.synth != nil {
			if _, active := w.synth.ActiveTurn(chat.Native); active || w.synth.IsStarting(chat.Native) {
				return nil, true, errors.New("session busy")
			}
		}
		if w.decisions != nil && w.decisions.HasPending(chat.Native) {
			return nil, true, errors.New("session busy")
		}
	}
	if err := r.registry.dismiss(chat.ID); err != nil {
		return nil, true, err
	}
	r.pruneSubagentsForParent(chat.ID)
	if w != nil && w.stream != nil {
		w.stream.UnwatchParentSubagents(chat.Native)
		w.stream.UnwatchNative(chat.Native)
	}
	return map[string]any{}, true, nil
}
