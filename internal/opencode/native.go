package opencode

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
)

// NativeCLI returns credentials only to the host's authenticated local CLI
// handoff. Its result must never be journaled or sent to a remote client.
func (r *Router) NativeCLI(ctx context.Context, workspace, threadID string) (map[string]string, error) {
	if r.loadErr != nil {
		return nil, r.loadErr
	}
	if r.registry == nil {
		return nil, errors.New("OpenCode session not found")
	}
	chat, ok := r.registry.get(threadID)
	if !ok {
		return nil, errors.New("OpenCode session not found")
	}
	path, err := canonicalWorkspace(workspace)
	if err != nil || path != chat.Workspace {
		return nil, errors.New("thread outside workspace")
	}
	binary, err := exec.LookPath(r.binary)
	if err != nil {
		return nil, errors.New("OpenCode executable is unavailable")
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return nil, errors.New("OpenCode executable is unavailable")
	}
	for attempt := 0; attempt < 2; attempt++ {
		w, err := r.workspaceFor(chat.Source, path)
		if err != nil {
			return nil, err
		}
		res, retry, err := func() (map[string]string, bool, error) {
			opMu := w.stream.nativeSessionLock(chat.Native)
			opMu.Lock()
			defer opMu.Unlock()
			reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
			defer cancel()
			session, err := w.client.ReadSession(reqCtx, chat.Native)
			if err != nil {
				return nil, false, err
			}
			if session.ID != chat.Native || !sameWorkspaceDir(session.Location.Directory, path) {
				return nil, false, errors.New("thread outside workspace")
			}
			if _, active := w.synth.ActiveTurn(chat.Native); active || sessionExternallyBusy(session) {
				return nil, false, errors.New("OpenCode session is busy")
			}
			w.stream.nativeMu.Lock()
			hasWatch := w.stream.native[chat.Native] != nil
			watchCount := len(w.stream.native)
			w.stream.nativeMu.Unlock()
			var (
				newWatch bool
				anchor   string
			)
			if !hasWatch {
				if watchCount >= 16 {
					return nil, false, errors.New("too many native OpenCode sessions")
				}
				page, err := w.client.ListMessagesPage(reqCtx, chat.Native, 1, "desc", "")
				if err != nil {
					return nil, false, err
				}
				if w.decisions != nil {
					permissions, err := w.client.ListPermissions(reqCtx, chat.Native)
					if err != nil {
						return nil, false, errors.New("cannot verify pending OpenCode requests")
					}
					forms, err := w.client.listForms(reqCtx, chat.Native)
					if err != nil {
						return nil, false, errors.New("cannot verify pending OpenCode requests")
					}
					if err := w.decisions.excludeExisting(chat.Native, permissions, forms); err != nil {
						return nil, false, err
					}
				}
				if len(page.Data) > 0 {
					anchor = page.Data[0].ID
					if anchor == "" {
						return nil, false, errors.New("invalid OpenCode history")
					}
				}
				newWatch = true
			}
			r.mu.Lock()
			if chat.Source == sourceExternal && r.externalWorkspaces[path] != w {
				r.mu.Unlock()
				return nil, true, nil
			}
			var serverURL, serverPassword string
			if chat.Source == sourceExternal {
				serverURL = r.externalBaseURL
				serverPassword = r.externalPassword
			} else if r.process != nil {
				serverURL = r.process.baseURL
				serverPassword = r.process.password
			}
			r.mu.Unlock()
			if serverURL == "" || serverPassword == "" {
				return nil, false, errors.New("OpenCode runtime is unavailable")
			}
			w.stream.nativeMu.Lock()
			watch := w.stream.native[chat.Native]
			if watch == nil {
				if newWatch {
					if len(w.stream.native) >= 16 {
						w.stream.nativeMu.Unlock()
						return nil, false, errors.New("too many native OpenCode sessions")
					}
					watch = &nativeWatch{anchor: anchor}
				} else {
					watch = &nativeWatch{}
				}
				if w.stream.native == nil {
					w.stream.native = map[string]*nativeWatch{}
				}
				w.stream.native[chat.Native] = watch
			}
			watch.refs++
			w.stream.nativeMu.Unlock()
			return map[string]string{"binary": binary, "workspace": path, "session_id": chat.Native, "server": serverURL, "password": serverPassword}, false, nil
		}()
		if retry {
			continue
		}
		return res, err
	}
	return nil, errors.New("OpenCode runtime rotated during attach; retry")
}

// ReleaseNativeCLI stops adopting new native turns once the last TUI exits.
// An accepted running turn still uses the normal active-turn reconciler.
func (r *Router) ReleaseNativeCLI(threadID string) {
	if r.registry == nil {
		return
	}
	chat, ok := r.registry.get(threadID)
	if !ok {
		return
	}
	r.mu.Lock()
	w := r.activeWorkspaceLocked(chat.Source, chat.Workspace)
	r.mu.Unlock()
	if w == nil || w.stream == nil {
		return
	}
	w.stream.nativeMu.Lock()
	defer w.stream.nativeMu.Unlock()
	if watch := w.stream.native[chat.Native]; watch != nil {
		watch.refs--
		if watch.refs <= 0 {
			delete(w.stream.native, chat.Native)
		}
	}
}

// ReleaseNativeCLIs drops watches when the authenticated local CLI lease ends.
// Accepted turns remain owned by the normal active-turn reconciler.
func (r *Router) ReleaseNativeCLIs() {
	r.mu.Lock()
	workspaces := make([]*managedWorkspace, 0, len(r.workspaces)+len(r.externalWorkspaces))
	for _, w := range r.workspaces {
		workspaces = append(workspaces, w)
	}
	for _, w := range r.externalWorkspaces {
		workspaces = append(workspaces, w)
	}
	r.mu.Unlock()
	for _, w := range workspaces {
		if w.stream == nil {
			continue
		}
		w.stream.nativeMu.Lock()
		w.stream.native = nil
		w.stream.nativeMu.Unlock()
	}
}

type nativeWatch struct {
	anchor string
	refs   int
}

// reconcileNative adopts only messages added after an explicit local handoff.
// Serializing per-session operations prevents adopting a Modex prompt before its
// normal acknowledgement has established its turn without blocking unrelated sessions.
func (s *Stream) reconcileNative(ctx context.Context, sessionID string) {
	opMu := s.nativeSessionLock(sessionID)
	opMu.Lock()
	defer opMu.Unlock()
	_ = s.reconcileNativeLocked(ctx, sessionID)
}

func (s *Stream) reconcileNativeLocked(ctx context.Context, sessionID string) error {
	s.nativeMu.Lock()
	watch := s.native[sessionID]
	if watch == nil {
		s.nativeMu.Unlock()
		return nil
	}
	anchor := watch.anchor
	s.nativeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	session, err := s.client.ReadSession(ctx, sessionID)
	if err != nil || session.ID != sessionID || !sameWorkspaceDir(session.Location.Directory, s.client.cwd) {
		return errors.New("cannot verify pending native OpenCode messages")
	}
	messages, ok := s.nativeMessages(ctx, sessionID, anchor)
	if !ok {
		return errors.New("cannot verify pending native OpenCode messages")
	}
	first := 0
	if anchor != "" {
		for i, m := range messages {
			if m.ID == anchor {
				first = i + 1
				break
			}
		}
	}
	for i := first; i < len(messages); i++ {
		m := messages[i]
		if m.Type != "user" || m.ID == "" {
			continue
		}
		s.synth.Reconcile(session, messages[:i])
		turnID, active := s.synth.ActiveTurn(sessionID)
		adopted := false
		if !active && turnID != m.ID && m.Metadata.TurnID == "" {
			s.synth.StartTurn(sessionID, m.ID, session.Location.Directory)
			turnID, active, adopted = m.ID, true, true
		}
		// Modex already emits its confirmed user item. Steers carry its turn id.
		if active && m.Metadata.TurnID == "" && (adopted || turnID != m.ID) {
			content := []map[string]string{{"type": "text", "text": messageText(m)}}
			item := map[string]any{"id": m.ID, "type": "userMessage", "content": content}
			if attachments := projectAttachments(m.Files); len(attachments) > 0 {
				item["attachments"] = attachments
			}
			s.synth.emitEvent("item/completed", map[string]any{"threadId": sessionID, "turnId": turnID, "item": item})
		}
	}
	s.synth.Reconcile(session, messages)
	if len(messages) > 0 {
		s.nativeMu.Lock()
		if cur := s.native[sessionID]; cur != nil {
			cur.anchor = messages[len(messages)-1].ID
		}
		s.nativeMu.Unlock()
	}
	if _, active := s.synth.ActiveTurn(sessionID); active {
		s.reconcile(ctx, sessionID, true)
	}
	return nil
}

func (s *Stream) nativeMessages(ctx context.Context, sessionID, anchor string) ([]message, bool) {
	var messages []message
	cursor := ""
	seen := map[string]bool{}
	// shortcut: a native watch recovers at most 100 messages per poll; widen
	// this window before supporting larger disconnected TUI bursts.
	for len(messages) < 100 {
		page, err := s.client.ListMessagesPage(ctx, sessionID, min(pollMessages, 100-len(messages)), "desc", cursor)
		if err != nil {
			return nil, false
		}
		messages = append(messages, page.Data...)
		found := false
		for _, m := range page.Data {
			if m.ID == anchor && anchor != "" {
				found = true
				break
			}
		}
		exhausted := len(page.Data) == 0 || page.Cursor.Next == nil || *page.Cursor.Next == ""
		if found || exhausted {
			if !found && anchor != "" {
				return nil, false
			}
			reverseMessages(messages)
			return messages, true
		}
		cursor = *page.Cursor.Next
		if seen[cursor] {
			return nil, false
		}
		seen[cursor] = true
	}
	return nil, false
}
