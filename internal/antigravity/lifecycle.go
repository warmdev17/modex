package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/acp"
)

const maxForkContextBytes = 24 * 1024

func validRename(raw json.RawMessage) (string, error) {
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

func buildForkContext(messages []message) string {
	var parts []string
	for _, m := range messages {
		text := strings.TrimSpace(m.Text)
		if text == "" || (m.Role != "user" && m.Role != "assistant") {
			continue
		}
		label := "User"
		if m.Role == "assistant" {
			label = "Assistant"
		}
		parts = append(parts, label+": "+text)
	}
	if len(parts) == 0 {
		return ""
	}
	const header = "Forked conversation context from the prior session (continue from here):\n\n"
	body := strings.Join(parts, "\n\n")
	if len(header)+len(body) > maxForkContextBytes {
		keep := maxForkContextBytes - len(header) - 32
		if keep < 0 {
			keep = 0
		}
		body = "...[earlier turns omitted]...\n" + trimUTF8Prefix(body, keep)
	}
	return header + body
}

func trimUTF8Prefix(s string, maxTail int) string {
	if len(s) <= maxTail {
		return s
	}
	start := len(s) - maxTail
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

func (r *Router) hasPendingDecisionsLocked(threadID string) bool {
	for _, p := range r.pending {
		if p.thread == threadID {
			return true
		}
	}
	return false
}

func (r *Router) handleLifecycle(ctx context.Context, c *chat, method string, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	switch method {
	case "threads/rename":
		name, err := validRename(p["name"])
		if err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
		}
		oldName, oldCustom := c.Name, c.CustomName
		c.Name = name
		c.CustomName = true
		if err := r.saveLocked(); err != nil {
			c.Name, c.CustomName = oldName, oldCustom
			r.mu.Unlock()
			return nil, true, err
		}
		res := map[string]any{"thread": thread(c)}
		emitEvent(c.emit, "thread/name/updated", map[string]any{"threadId": c.ID, "threadName": name})
		r.mu.Unlock()
		return res, true, nil

	case "threads/archive":
		r.mu.Lock()
		if c.active != "" || c.setting || c.nativeTerminal || (c.Goal != nil && c.Goal.Status == "active") {
			r.mu.Unlock()
			return nil, true, errors.New("session busy")
		}
		prev := c.Archived
		c.Archived = true
		if err := r.saveLocked(); err != nil {
			c.Archived = prev
			r.mu.Unlock()
			return nil, true, err
		}
		var closeClient *acp.Client
		var closeNative string
		if c.loaded && r.clients[c.Workspace] != nil {
			closeClient = r.clients[c.Workspace]
			closeNative = c.Native
			c.loaded = false
		}
		r.mu.Unlock()
		if closeClient != nil && valid(closeNative) {
			closeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			_ = closeClient.CloseSession(closeCtx, closeNative)
			cancel()
		}
		return map[string]any{}, true, nil

	case "threads/unarchive":
		r.mu.Lock()
		prev := c.Archived
		c.Archived = false
		if err := r.saveLocked(); err != nil {
			c.Archived = prev
			r.mu.Unlock()
			return nil, true, err
		}
		res := map[string]any{"thread": thread(c)}
		r.mu.Unlock()
		return res, true, nil

	case "threads/delete":
		var confirm bool
		if json.Unmarshal(p["confirm"], &confirm) != nil || !confirm {
			return nil, true, errors.New("delete requires explicit confirmation")
		}
		r.mu.Lock()
		if c.active != "" || c.setting || c.nativeTerminal {
			r.mu.Unlock()
			return nil, true, errors.New("session busy")
		}
		prevDeleted, prevArchived, prevFork, prevGoal := c.Deleted, c.Archived, c.ForkContext, c.Goal
		c.Deleted = true
		c.Archived = false
		c.ForkContext = ""
		if c.Goal != nil {
			c.Goal.Gen++
		}
		c.Goal = nil
		if err := r.saveLocked(); err != nil {
			c.Deleted, c.Archived, c.ForkContext, c.Goal = prevDeleted, prevArchived, prevFork, prevGoal
			r.mu.Unlock()
			return nil, true, err
		}
		closeClient := r.clients[c.Workspace]
		c.loaded = false
		c.messages = nil
		c.usage = nil
		c.usageModel = ""
		for id, pend := range r.pending {
			if pend.thread == c.ID {
				r.resolveDecisionLocked(id, pend)
			}
		}
		nativeID := c.Native
		workspace := c.Workspace
		binary := r.binary
		env := r.childEnvironment()
		r.mu.Unlock()

		if closeClient != nil && valid(nativeID) {
			closeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			_ = closeClient.CloseSession(closeCtx, nativeID)
			cancel()
		}

		// Best-effort cleanup of the native Antigravity conversation on disk; tombstone already prevents re-adoption.
		if path, err := exec.LookPath(binary); err == nil && valid(nativeID) {
			cleanCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			cmd := exec.CommandContext(cleanCtx, path, "conversations", "clean", "--yes", nativeID)
			if info, statErr := os.Stat(workspace); statErr == nil && info.IsDir() {
				cmd.Dir = workspace
			}
			cmd.Env = env
			_ = cmd.Run()
			cancel()
		}
		return map[string]any{}, true, nil

	case "threads/fork":
		var messageID string
		if rawMsgID, ok := p["message_id"]; ok && string(rawMsgID) != "null" {
			if json.Unmarshal(rawMsgID, &messageID) != nil {
				return nil, true, errors.New("invalid fork message_id")
			}
			messageID = strings.TrimSpace(messageID)
			if messageID != "" && !acp.ValidForkMessageID(messageID) {
				return nil, true, errors.New("invalid fork message_id")
			}
		}

		r.mu.Lock()
		if c.active != "" || c.setting || c.nativeTerminal || c.Archived || r.hasPendingDecisionsLocked(c.ID) || (c.Goal != nil && c.Goal.Status == "active") {
			r.mu.Unlock()
			return nil, true, errors.New("source thread is active or unavailable for forking")
		}
		r.mu.Unlock()

		client, err := r.load(ctx, c)
		if err != nil {
			return nil, true, err
		}

		r.mu.Lock()
		if c.active != "" || c.setting || c.nativeTerminal || c.Archived || r.hasPendingDecisionsLocked(c.ID) || (c.Goal != nil && c.Goal.Status == "active") {
			r.mu.Unlock()
			return nil, true, errors.New("source thread is active or unavailable for forking")
		}
		srcRecord := c.record
		srcMessages := cloneMessages(c.messages)
		r.mu.Unlock()

		if !client.Info().ForkSession && messageID != "" {
			return nil, true, errors.New("per-turn fork requires Antigravity CLI 1.5.28 or newer")
		}

		if err := r.lockRegistration(ctx); err != nil {
			return nil, true, err
		}
		var native string
		var forkContext string
		if client.Info().ForkSession {
			native, err = client.Fork(ctx, srcRecord.Native, messageID)
			<-r.registration
			if err != nil {
				if !errors.Is(err, acp.ErrRequestRejected) && !errors.Is(err, acp.ErrAuthenticationRequired) {
					r.retire(srcRecord.Workspace, client)
				}
				return nil, true, err
			}
		} else {
			native, err = client.NewSession(ctx)
			<-r.registration
			if err != nil {
				r.retire(srcRecord.Workspace, client)
				return nil, true, err
			}
			forkContext = buildForkContext(srcMessages)
		}

		forkMessages := srcMessages
		if messageID != "" {
			for i := len(srcMessages) - 1; i >= 0; i-- {
				if srcMessages[i].NativeMessageID == messageID {
					forkMessages = cloneMessages(srcMessages[:i+1])
					break
				}
			}
		}

		// Copy saved model, effort, and mode best-effort onto the forked native session when not already inherited.
		forkRec := record{
			Native:      native,
			Workspace:   srcRecord.Workspace,
			Project:     srcRecord.Project,
			Projectless: srcRecord.Projectless,
			Model:       srcRecord.Model,
			Thinking:    srcRecord.Thinking,
			Mode:        srcRecord.Mode,
			Name:        srcRecord.Name,
			CustomName:  srcRecord.CustomName,
			ForkContext: forkContext,
		}
		_ = restoreOptions(ctx, client, forkRec)
		if forkRec.Mode != "" {
			if opt, offered := offeredMode(client.Options(native), forkRec.Mode); offered && opt.CurrentValue != forkRec.Mode {
				_ = client.SetOption(ctx, native, modeOption, forkRec.Mode)
			}
		}
		for _, opt := range client.Options(native) {
			switch opt.ID {
			case modelOption:
				if opt.CurrentValue != "" {
					forkRec.Model = opt.CurrentValue
				}
			case thinkingOption:
				if opt.CurrentValue != "" {
					forkRec.Thinking = opt.CurrentValue
				}
			case modeOption:
				if opt.CurrentValue != "" {
					forkRec.Mode = opt.CurrentValue
				}
			}
		}

		newID, err := uid()
		if err != nil {
			return nil, true, err
		}
		forkRec.ID = prefix + newID
		forkChat := &chat{
			record:     forkRec,
			usageModel: forkRec.Model,
			loaded:     true,
			messages:   forkMessages,
			emit:       emit,
		}
		r.mu.Lock()
		r.chats[forkChat.ID] = forkChat
		if err := r.saveLocked(); err != nil {
			delete(r.chats, forkChat.ID)
			r.mu.Unlock()
			return nil, true, err
		}
		r.recordTranscriptStatLocked(forkChat, false)
		res := session(forkChat)
		r.mu.Unlock()
		return res, true, nil
	}
	return nil, false, nil
}
