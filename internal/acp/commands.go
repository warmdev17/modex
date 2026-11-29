package acp

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Command struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type commandCatalog struct {
	commands  []Command
	available bool
}

func parseCommands(raw json.RawMessage) commandCatalog {
	if len(raw) > 128*1024 || !utf8.Valid(raw) || len(raw) == 0 || raw[0] != '[' {
		return commandCatalog{}
	}
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) != nil || len(rows) > 512 {
		return commandCatalog{}
	}
	result := commandCatalog{commands: make([]Command, 0, len(rows)), available: true}
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		var fields map[string]json.RawMessage
		var cmd Command
		if json.Unmarshal(row, &fields) != nil || json.Unmarshal(fields["name"], &cmd.Name) != nil || json.Unmarshal(fields["description"], &cmd.Description) != nil || string(fields["description"]) == "null" || !validCommandName(cmd.Name) || len(cmd.Description) > 4096 || strings.ContainsRune(cmd.Description, 0) || seen[cmd.Name] {
			return commandCatalog{}
		}
		seen[cmd.Name] = true
		result.commands = append(result.commands, cmd)
	}
	return result
}

func validCommandName(name string) bool {
	return name != "" && len(name) <= 128 && !strings.HasPrefix(name, "/") && utf8.ValidString(name) && !strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// Commands returns the current connection's authoritative per-session snapshot.
func (c *Client) Commands(id string) ([]Command, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[id]
	if c.closed || s == nil || !s.loaded || !s.commands.available {
		return []Command{}, false
	}
	return append([]Command{}, s.commands.commands...), true
}

func (c *Client) updateCommands(id string, raw json.RawMessage) {
	catalog := parseCommands(raw)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if s := c.sessions[id]; s != nil && (s.loaded || s.loading) {
		s.commands = catalog
		return
	}
	// Native catalogs can precede session/new's response. Adopt only its returned ID.
	_, staged := c.stagedCommands[id]
	if c.creating > 0 && validID(id) && (len(c.stagedCommands) < 16 || staged) {
		if c.stagedCommands == nil {
			c.stagedCommands = make(map[string]commandCatalog)
		}
		c.stagedCommands[id] = catalog
	}
}
