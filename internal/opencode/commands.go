package opencode

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxCommandsCatalog     = 512
	maxCommandCatalogBytes = 120 * 1024
	maxCommandNameBytes    = 128
	maxCommandDescBytes    = 4096
	commandCatalogTTL      = 15 * time.Second
	commandColdStartTries  = 3
	commandColdStartDelay  = 200 * time.Millisecond
	commandCorrelateWait   = 350 * time.Millisecond
	commandCorrelatePoll   = 75 * time.Millisecond
	commandRejectedPrefix  = "opencode_command_rejected: "
)

type nativeCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type nativeSkill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
}

type commandEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind"`
	Builtin     bool   `json:"builtin"`
}

type commandRunResult struct {
	TurnID         string
	UserMessageID  string
	Status         string
	AnchorBeforeID string
}

func validNativeCommandName(name string) bool {
	if name == "" || len(name) > maxCommandNameBytes || strings.ContainsRune(name, '/') || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func sanitizeCommandDescription(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxCommandDescBytes))
	for _, r := range raw {
		if r == utf8.RuneError || r == 0 {
			continue
		}
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > maxCommandDescBytes {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func sanitizeCommandErrorMessage(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r == utf8.RuneError || r == 0 {
			continue
		}
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		if b.Len() >= 200 {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// parseLeadingSlash extracts a slash command or skill token at the start of a
// prompt (e.g. "/review HEAD~1" -> token="review", args="HEAD~1"). Unix paths
// containing another "/" inside the first token (e.g. "/etc/hosts") are ignored
// so ordinary prompts pass through untouched.
func parseLeadingSlash(text string) (token, args string, ok bool) {
	if !strings.HasPrefix(text, "/") {
		return "", "", false
	}
	rest := text[1:]
	end := strings.IndexFunc(rest, unicode.IsSpace)
	if end < 0 {
		token = rest
		args = ""
	} else {
		token = rest[:end]
		args = strings.TrimSpace(rest[end:])
	}
	if strings.ContainsRune(token, '/') || !validNativeCommandName(token) {
		return "", "", false
	}
	return token, args, true
}

func projectCommandsCatalog(commands []nativeCommand, commandsOK bool, skills []nativeSkill, skillsOK bool) ([]commandEntry, bool) {
	if !commandsOK && !skillsOK {
		return []commandEntry{}, false
	}
	out := make([]commandEntry, 0, min(len(commands)+len(skills), maxCommandsCatalog))
	seen := make(map[string]bool, len(commands)+len(skills))
	usedBytes := 128 // envelope overhead

	appendEntry := func(entry commandEntry) bool {
		if len(out) >= maxCommandsCatalog || seen[entry.Name] {
			return false
		}
		encoded, err := json.Marshal(entry)
		if err != nil || usedBytes+len(encoded)+2 > maxCommandCatalogBytes {
			return false
		}
		seen[entry.Name] = true
		usedBytes += len(encoded) + 2
		out = append(out, entry)
		return true
	}

	if commandsOK {
		for _, cmd := range commands {
			name := strings.TrimPrefix(strings.TrimSpace(cmd.Name), "/")
			if !validNativeCommandName(name) {
				continue
			}
			appendEntry(commandEntry{
				Name:        name,
				Description: sanitizeCommandDescription(cmd.Description),
				Kind:        "command",
				Builtin:     false,
			})
		}
	}

	if skillsOK {
		for _, skill := range skills {
			name := strings.TrimPrefix(strings.TrimSpace(skill.ID), "/")
			if !validNativeCommandName(name) {
				continue
			}
			desc := sanitizeCommandDescription(skill.Description)
			if desc == "" && strings.TrimSpace(skill.Name) != "" && strings.TrimSpace(skill.Name) != name {
				desc = sanitizeCommandDescription(skill.Name)
			}
			appendEntry(commandEntry{
				Name:        name,
				Description: desc,
				Kind:        "skill",
				Builtin:     strings.HasPrefix(skill.Path, "skill://"),
			})
		}
	}

	return out, true
}

func randomCommandTurnID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "oc-cmd:" + hex.EncodeToString(b[:])
}

// InvalidateCommandCatalog drops cached workspace commands and skills so the
// next lookup fetches fresh definitions from OpenCode.
func (c *Client) InvalidateCommandCatalog() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.commandsGen++
	c.skillsGen++
	c.commandsCachedAt = time.Time{}
	c.skillsCachedAt = time.Time{}
	c.mu.Unlock()
}

// SetInboxWaiter connects the HTTP client to Synthesizer SSE inbox notifications
// so POST /api/session/{id}/command resolves its real user message id immediately.
func (c *Client) SetInboxWaiter(fn func(sessionID string) (<-chan string, func())) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.waitInbox = fn
	c.mu.Unlock()
}

func (c *Client) ListCommands(ctx context.Context) ([]nativeCommand, error) {
	return c.ListCommandsCached(ctx, true)
}

func (c *Client) ListCommandsCached(ctx context.Context, force bool) ([]nativeCommand, error) {
	c.mu.Lock()
	if !force && !c.commandsCachedAt.IsZero() && time.Since(c.commandsCachedAt) < commandCatalogTTL {
		cached := append([]nativeCommand(nil), c.cachedCommands...)
		c.mu.Unlock()
		return cached, nil
	}
	gen := c.commandsGen
	tries := commandColdStartTries
	if c.commandsWarmed {
		tries = 1
	}
	c.mu.Unlock()
	// OpenCode initializes workspace command catalogs lazily on first query;
	// retry briefly when empty so cold sessions surface built-in and project commands.
	var commands []nativeCommand
	delay := c.coldStartDelay()
	for attempt := 0; attempt < tries; attempt++ {
		var response struct {
			Data []nativeCommand `json:"data"`
		}
		if err := c.request(ctx, http.MethodGet, "/api/command", c.locationQuery(), nil, &response); err != nil {
			return nil, err
		}
		commands = response.Data
		if len(commands) > 0 || attempt == tries-1 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, errRequestFailed
		case <-time.After(delay):
		}
	}
	c.mu.Lock()
	if c.commandsGen == gen {
		c.cachedCommands = append([]nativeCommand(nil), commands...)
		c.commandsCachedAt = time.Now()
		c.commandsWarmed = true
	}
	c.mu.Unlock()
	return commands, nil
}

func (c *Client) ListSkills(ctx context.Context) ([]nativeSkill, error) {
	return c.ListSkillsCached(ctx, true)
}

func (c *Client) ListSkillsCached(ctx context.Context, force bool) ([]nativeSkill, error) {
	c.mu.Lock()
	if !force && !c.skillsCachedAt.IsZero() && time.Since(c.skillsCachedAt) < commandCatalogTTL {
		cached := append([]nativeSkill(nil), c.cachedSkills...)
		c.mu.Unlock()
		return cached, nil
	}
	gen := c.skillsGen
	tries := commandColdStartTries
	if c.skillsWarmed {
		tries = 1
	}
	c.mu.Unlock()
	var skills []nativeSkill
	delay := c.coldStartDelay()
	for attempt := 0; attempt < tries; attempt++ {
		var response struct {
			Data []nativeSkill `json:"data"`
		}
		if err := c.request(ctx, http.MethodGet, "/api/skill", c.locationQuery(), nil, &response); err != nil {
			return nil, err
		}
		skills = response.Data
		if len(skills) > 0 || attempt == tries-1 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, errRequestFailed
		case <-time.After(delay):
		}
	}
	c.mu.Lock()
	if c.skillsGen == gen {
		c.cachedSkills = append([]nativeSkill(nil), skills...)
		c.skillsCachedAt = time.Now()
		c.skillsWarmed = true
	}
	c.mu.Unlock()
	return skills, nil
}

func (c *Client) coldStartDelay() time.Duration {
	if c != nil && c.commandColdDelay > 0 {
		return c.commandColdDelay
	}
	return commandColdStartDelay
}

func (c *Client) correlateTimings() (wait, poll time.Duration) {
	wait = commandCorrelateWait
	poll = commandCorrelatePoll
	if c != nil && c.commandWait > 0 {
		wait = c.commandWait
	}
	if c != nil && c.commandPoll > 0 {
		poll = c.commandPoll
	}
	return wait, poll
}

func (c *Client) runCommand(ctx context.Context, sessionID, name, text string, files []promptFile, model *modelRef, agent, expectedTurn string) (commandRunResult, error) {
	if !validNativeCommandName(name) {
		return commandRunResult{}, errors.New("invalid OpenCode command name")
	}
	path := "/api/session/" + url.PathEscape(sessionID)
	if model != nil && model.ProviderID != "" && model.ModelID != "" {
		modelBody := map[string]string{"id": model.ModelID, "providerID": model.ProviderID}
		if model.Variant != "" {
			modelBody["variant"] = model.Variant
		}
		if err := c.request(ctx, http.MethodPost, path+"/model", nil, map[string]any{"model": modelBody}, nil); err != nil {
			return commandRunResult{}, err
		}
		c.RememberSessionModel(sessionID, model.ProviderID, model.ModelID)
	}
	if agent != "" {
		if err := c.request(ctx, http.MethodPost, path+"/agent", nil, map[string]string{"agent": agent}, nil); err != nil {
			return commandRunResult{}, err
		}
	}

	beforeMsgs, err := c.ListMessages(ctx, sessionID, 1, "desc")
	if err != nil {
		return commandRunResult{}, errors.New("cannot inspect OpenCode session before running command")
	}
	beforeID := ""
	if len(beforeMsgs) > 0 {
		if beforeMsgs[0].ID == "" {
			return commandRunResult{}, errInvalidResponse
		}
		beforeID = beforeMsgs[0].ID
	}

	c.mu.Lock()
	waitFn := c.waitInbox
	c.mu.Unlock()
	var inboxCh <-chan string
	var cancelWait func()
	if waitFn != nil {
		inboxCh, cancelWait = waitFn(sessionID)
		defer cancelWait()
	}

	body := map[string]any{
		"name": name,
		"text": text,
	}
	if expectedTurn != "" {
		body["delivery"] = "steer"
	}
	if len(files) > 0 {
		body["files"] = files
	}
	if err := c.postSessionCommand(ctx, path+"/command", body); err != nil {
		return commandRunResult{}, err
	}

	// Correlate the 204 No Content command with either a real inbox/user/synthetic message,
	// active execution, or synchronous completion (e.g. /goal clear or /goal pause).
	waitBudget, pollEvery := c.correlateTimings()
	deadline := time.NewTimer(waitBudget)
	defer deadline.Stop()
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()

	checkOnce := func() (msgID string, busy bool) {
		if msgs, err := c.ListMessages(ctx, sessionID, 5, "desc"); err == nil {
			for _, m := range msgs {
				if m.ID == beforeID {
					break
				}
				if (m.Type == "user" || m.Type == "synthetic") && m.ID != "" {
					return m.ID, true
				}
			}
		}
		if sess, err := c.ReadSession(ctx, sessionID); err == nil && sessionExternallyBusy(sess) {
			return "", true
		}
		return "", false
	}

	// Fast-check non-blocking inbox channel first, then poll / listen until deadline.
	sawBusy := false
	for {
		select {
		case inboxID := <-inboxCh:
			if inboxID != "" {
				turnID := inboxID
				if expectedTurn != "" {
					turnID = expectedTurn
				}
				return commandRunResult{TurnID: turnID, UserMessageID: inboxID, Status: "inProgress"}, nil
			}
		default:
		}
		if msgID, busy := checkOnce(); msgID != "" {
			turnID := msgID
			if expectedTurn != "" {
				turnID = expectedTurn
			}
			return commandRunResult{TurnID: turnID, UserMessageID: msgID, Status: "inProgress"}, nil
		} else if busy {
			sawBusy = true
		}
		select {
		case <-ctx.Done():
			return commandRunResult{}, errRequestFailed
		case inboxID := <-inboxCh:
			if inboxID != "" {
				turnID := inboxID
				if expectedTurn != "" {
					turnID = expectedTurn
				}
				return commandRunResult{TurnID: turnID, UserMessageID: inboxID, Status: "inProgress"}, nil
			}
		case <-deadline.C:
			userMsgID := randomCommandTurnID()
			if sawBusy {
				turnID := userMsgID
				if expectedTurn != "" {
					turnID = expectedTurn
				}
				return commandRunResult{TurnID: turnID, UserMessageID: userMsgID, Status: "inProgress", AnchorBeforeID: beforeID}, nil
			}
			if expectedTurn != "" {
				return commandRunResult{TurnID: expectedTurn, UserMessageID: userMsgID, Status: "completed"}, nil
			}
			return commandRunResult{TurnID: userMsgID, UserMessageID: userMsgID, Status: "completed"}, nil
		case <-ticker.C:
		}
	}
}

func (c *Client) postSessionCommand(ctx context.Context, path string, body map[string]any) error {
	reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	rawBody, err := json.Marshal(body)
	if err != nil {
		return errInvalidResponse
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.baseURL+path, bytes.NewReader(rawBody))
	if err != nil {
		return errRequestFailed
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return errRequestFailed
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponse))
		return nil
	}
	errRaw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var parsed struct {
		Tag     string `json:"_tag"`
		Message string `json:"message"`
	}
	if json.Unmarshal(errRaw, &parsed) == nil && (parsed.Tag == "CommandExecutionError" || parsed.Tag == "CommandNotFoundError") {
		if parsed.Tag == "CommandNotFoundError" {
			c.InvalidateCommandCatalog()
		}
		if msg := sanitizeCommandErrorMessage(parsed.Message); msg != "" {
			return errors.New(commandRejectedPrefix + msg)
		}
	}
	return fmt.Errorf("%w (status %d)", errRequestFailed, resp.StatusCode)
}
