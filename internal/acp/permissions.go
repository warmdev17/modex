package acp

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const incompletePermission = "Antigravity could not provide complete action details. Review this request in the native terminal."

func reviewText(s string, max int, multiline bool) bool {
	return bounded(s, max) && !strings.ContainsFunc(s, func(r rune) bool {
		return (unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t'))) || unicode.Is(unicode.Cf, r)
	})
}

func permissionFieldNames(fields map[string]json.RawMessage, names ...string) bool {
	for key := range fields {
		for _, known := range names {
			if strings.EqualFold(key, known) && key != known {
				return false
			}
		}
	}
	return true
}

func validPermissionEnvelope(raw json.RawMessage) bool {
	if len(raw) > 256*1024 || !utf8.Valid(raw) || uniqueJSON(json.NewDecoder(bytes.NewReader(raw)), 0) != nil {
		return false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil || !permissionFieldNames(fields, "sessionId", "toolCall", "options") {
		return false
	}
	var options []map[string]json.RawMessage
	if json.Unmarshal(fields["options"], &options) != nil || len(options) > 128 {
		return false
	}
	for _, option := range options {
		if !permissionFieldNames(option, "optionId", "kind", "name") {
			return false
		}
	}
	return true
}

// Native command metadata is review text, never a reason to grant permission.
func permissionDetails(raw json.RawMessage, cwd string) (PermissionRequest, bool) {
	invalid := func() (PermissionRequest, bool) { return PermissionRequest{Title: incompletePermission}, false }
	if len(raw) == 0 || string(raw) == "null" {
		return PermissionRequest{}, true
	}
	if len(raw) > 128*1024 || !utf8.Valid(raw) || uniqueJSON(json.NewDecoder(bytes.NewReader(raw)), 0) != nil {
		return invalid()
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return invalid()
	}
	if !permissionFieldNames(fields, "name", "kind", "title", "rawInput", "args") {
		return invalid()
	}
	text := func(values map[string]json.RawMessage, key string) (string, bool) {
		if !permissionFieldNames(values, key) {
			return "", false
		}
		value, found := values[key]
		if !found || string(value) == "null" {
			return "", true
		}
		var result string
		err := json.Unmarshal(value, &result)
		return result, err == nil
	}
	var result PermissionRequest
	name, ok := text(fields, "name")
	if !ok {
		return invalid()
	}
	kind, ok := text(fields, "kind")
	if !ok {
		return invalid()
	}
	result.Title, ok = text(fields, "title")
	if !ok {
		return invalid()
	}
	if !reviewText(result.Title, len(result.Title), true) {
		result.Title = "Antigravity permission request"
	}
	const marker = " [Title truncated]"
	if len(result.Title) > 1024 {
		result.Title = boundedUTF8(result.Title, 1024-len(marker)) + marker
	}
	if slices.Contains([]string{"read", "edit", "delete", "move", "search", "execute", "think", "fetch", "switch_mode", "other"}, kind) {
		result.Kind = kind
	}
	if name != "run_command" {
		return result, true
	}
	var input map[string]json.RawMessage
	if kind != "execute" || json.Unmarshal(fields["rawInput"], &input) != nil || input == nil {
		return invalid()
	}
	// AGY1.5.17 puts directory changes in CommandLine; never guess a future Cwd field.
	for key := range input {
		if strings.EqualFold(key, "Cwd") {
			return invalid()
		}
	}
	command, ok := text(input, "CommandLine")
	if !ok || strings.TrimSpace(command) == "" || !reviewText(command, 16*1024, true) || !filepath.IsAbs(cwd) || !reviewText(cwd, 4096, false) {
		return invalid()
	}
	if args, present := fields["args"]; present && string(args) != "null" {
		var duplicate map[string]json.RawMessage
		if json.Unmarshal(args, &duplicate) != nil || duplicate == nil {
			return invalid()
		}
		for key := range duplicate {
			if strings.EqualFold(key, "Cwd") {
				return invalid()
			}
		}
		other, valid := text(duplicate, "CommandLine")
		if !valid || other != command {
			return invalid()
		}
	}
	result.Command = command
	result.CWD = cwd
	return result, true
}

// PermissionPending binds router metadata to the still-live native request.
func (c *Client) PermissionPending(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.permissions[id]
	return !c.closed && ok && p.turn != nil && !p.turn.stopRequested
}
