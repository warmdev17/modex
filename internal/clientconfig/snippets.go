package clientconfig

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	SnippetsFileName    = "snippets.json"
	MaxSnippets         = 200
	MaxSnippetBodyBytes = 32 * 1024
)

var snippetNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// Snippet represents a reusable prompt template stored in ~/.config/modex/snippets.json.
type Snippet struct {
	Name        string   `json:"name"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Body        string   `json:"body"`
	Tags        []string `json:"tags,omitempty"`
	UpdatedAt   string   `json:"updated_at,omitempty"`
}

// SnippetsFile holds the persistent collection of prompt snippets.
type SnippetsFile struct {
	Version  int       `json:"version"`
	Snippets []Snippet `json:"snippets"`
}

// NormalizeSnippetName canonicalizes and validates a snippet slug.
func NormalizeSnippetName(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	clean = strings.TrimPrefix(clean, "/")
	clean = strings.ToLower(strings.TrimSpace(clean))
	if !snippetNamePattern.MatchString(clean) {
		return "", errors.New("snippet name must match ^[a-z0-9][a-z0-9._-]{0,63}$")
	}
	return clean, nil
}

// NormalizeSnippet validates and sanitizes a single Snippet.
func NormalizeSnippet(s Snippet) (Snippet, error) {
	name, err := NormalizeSnippetName(s.Name)
	if err != nil {
		return Snippet{}, err
	}
	body := strings.ReplaceAll(strings.ReplaceAll(s.Body, "\x00", ""), "\r\n", "\n")
	if strings.TrimSpace(body) == "" {
		return Snippet{}, errors.New("snippet body must not be empty")
	}
	if len(body) > MaxSnippetBodyBytes {
		return Snippet{}, fmt.Errorf("snippet body exceeds %d byte limit", MaxSnippetBodyBytes)
	}
	var tags []string
	if len(s.Tags) > 0 {
		seen := make(map[string]bool, len(s.Tags))
		for _, rawTag := range s.Tags {
			tag := sanitizeSnippetMeta(strings.ToLower(rawTag), 32)
			if tag == "" || seen[tag] {
				continue
			}
			seen[tag] = true
			tags = append(tags, tag)
			if len(tags) >= 8 {
				break
			}
		}
	}
	return Snippet{
		Name:        name,
		Title:       sanitizeSnippetMeta(s.Title, 120),
		Description: sanitizeSnippetMeta(s.Description, 200),
		Body:        body,
		Tags:        tags,
		UpdatedAt:   strings.TrimSpace(s.UpdatedAt),
	}, nil
}

// Normalize deduplicates, sorts, and caps a SnippetsFile cleanly.
func (f SnippetsFile) Normalize() SnippetsFile {
	byName := make(map[string]Snippet, len(f.Snippets))
	for _, raw := range f.Snippets {
		norm, err := NormalizeSnippet(raw)
		if err != nil {
			continue
		}
		byName[norm.Name] = norm
	}
	list := make([]Snippet, 0, len(byName))
	for _, s := range byName {
		list = append(list, s)
	}
	slices.SortFunc(list, func(a, b Snippet) int {
		return cmp.Compare(a.Name, b.Name)
	})
	if len(list) > MaxSnippets {
		list = list[:MaxSnippets]
	}
	return SnippetsFile{
		Version:  1,
		Snippets: list,
	}
}

// ExpandSnippet interpolates optional arguments into {{input}}/{{args}} placeholders
// or appends them cleanly to the snippet body.
func ExpandSnippet(body, arg string) string {
	cleanArg := strings.TrimSpace(arg)
	if strings.Contains(body, "{{input}}") || strings.Contains(body, "{{args}}") {
		out := strings.ReplaceAll(body, "{{input}}", cleanArg)
		out = strings.ReplaceAll(out, "{{args}}", cleanArg)
		return out
	}
	if cleanArg != "" {
		return body + "\n\n" + cleanArg
	}
	return body
}

// LoadSnippets reads snippets.json safely, returning an empty normalized slice on missing or corrupt files.
func (s *Store) LoadSnippets() SnippetsFile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadSnippetsLocked()
}

func (s *Store) loadSnippetsLocked() SnippetsFile {
	empty := SnippetsFile{Version: 1, Snippets: []Snippet{}}
	clean := strings.TrimSpace(s.pathFor(SnippetsFileName))
	if clean == "" {
		return empty
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return empty
	}
	var parsed SnippetsFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return empty
	}
	return parsed.Normalize()
}

// SaveSnippets normalizes and atomically persists snippets.json.
func (s *Store) SaveSnippets(f SnippetsFile) (SnippetsFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	norm := f.Normalize()
	if err := saveJSONAtomic(s.pathFor(SnippetsFileName), norm); err != nil {
		return norm, err
	}
	return norm, nil
}

// UpsertSnippet inserts or updates a snippet atomically under the store lock.
func (s *Store) UpsertSnippet(in Snippet) (Snippet, SnippetsFile, error) {
	norm, err := NormalizeSnippet(in)
	if err != nil {
		return Snippet{}, SnippetsFile{}, err
	}
	norm.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.loadSnippetsLocked()
	updated := false
	for i := range cur.Snippets {
		if cur.Snippets[i].Name == norm.Name {
			cur.Snippets[i] = norm
			updated = true
			break
		}
	}
	if !updated {
		if len(cur.Snippets) >= MaxSnippets {
			return Snippet{}, cur, fmt.Errorf("maximum of %d snippets reached", MaxSnippets)
		}
		cur.Snippets = append(cur.Snippets, norm)
	}
	next := cur.Normalize()
	if err := saveJSONAtomic(s.pathFor(SnippetsFileName), next); err != nil {
		return norm, cur, err
	}
	return norm, next, nil
}

// DeleteSnippet removes a snippet by name atomically, reporting whether it existed.
func (s *Store) DeleteSnippet(name string) (bool, SnippetsFile, error) {
	cleanName, err := NormalizeSnippetName(name)
	if err != nil {
		return false, SnippetsFile{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.loadSnippetsLocked()
	filtered := make([]Snippet, 0, len(cur.Snippets))
	deleted := false
	for _, item := range cur.Snippets {
		if item.Name == cleanName {
			deleted = true
			continue
		}
		filtered = append(filtered, item)
	}
	if !deleted {
		return false, cur, nil
	}
	next := SnippetsFile{Version: 1, Snippets: filtered}.Normalize()
	if err := saveJSONAtomic(s.pathFor(SnippetsFileName), next); err != nil {
		return false, cur, err
	}
	return true, next, nil
}

func sanitizeSnippetMeta(raw string, maxRunes int) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\x00' {
			return -1
		}
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		return r
	}, raw)
	cleaned = strings.TrimSpace(cleaned)
	if maxRunes <= 0 || utf8.RuneCountInString(cleaned) <= maxRunes {
		return cleaned
	}
	var out strings.Builder
	count := 0
	for _, r := range cleaned {
		if count >= maxRunes {
			break
		}
		out.WriteRune(r)
		count++
	}
	return strings.TrimSpace(out.String())
}
