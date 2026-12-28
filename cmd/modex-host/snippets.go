package main

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/clientconfig"
)

type snippetsDeps struct {
	ConfigDir string
}

type snippetsUpsertParams struct {
	Name        string   `json:"name"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Body        string   `json:"body"`
	Tags        []string `json:"tags,omitempty"`
}

type snippetsDeleteParams struct {
	Name string `json:"name"`
}

var (
	snippetsStoresMu sync.Mutex
	snippetsStores   = make(map[string]*clientconfig.Store)
)

func nonNilSnippets(in []clientconfig.Snippet) []clientconfig.Snippet {
	if in == nil {
		return []clientconfig.Snippet{}
	}
	return in
}

func getSnippetsStore(deps snippetsDeps) *clientconfig.Store {
	dir := strings.TrimSpace(deps.ConfigDir)
	if dir == "" {
		dir = clientconfig.DefaultDir()
	}
	if dir == "" {
		return clientconfig.NewStore("")
	}
	clean := filepath.Clean(dir)
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	snippetsStoresMu.Lock()
	defer snippetsStoresMu.Unlock()
	if existing, ok := snippetsStores[clean]; ok {
		return existing
	}
	store := clientconfig.NewStore(clean)
	snippetsStores[clean] = store
	return store
}

func handleSnippetsCommand(cmd bridge.Command, deps snippetsDeps) (any, error) {
	store := getSnippetsStore(deps)
	switch cmd.Method {
	case "snippets/list":
		var p struct{}
		if err := decodeStrictJSONObject(cmd.Params, &p, "snippets/list"); err != nil {
			return nil, err
		}
		if store.Dir() == "" {
			return nil, errors.New("config directory is unavailable")
		}
		f, err := store.LoadSnippetsStrict()
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"version":  f.Version,
			"snippets": nonNilSnippets(f.Snippets),
		}, nil

	case "snippets/upsert":
		var p snippetsUpsertParams
		if err := decodeStrictJSONObject(cmd.Params, &p, "snippets/upsert"); err != nil {
			return nil, err
		}
		if store.Dir() == "" {
			return nil, errors.New("config directory is unavailable")
		}
		saved, next, err := store.UpsertSnippet(clientconfig.Snippet{
			Name:        p.Name,
			Title:       p.Title,
			Description: p.Description,
			Body:        p.Body,
			Tags:        p.Tags,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"snippet":  saved,
			"snippets": nonNilSnippets(next.Snippets),
		}, nil

	case "snippets/delete":
		var p snippetsDeleteParams
		if err := decodeStrictJSONObject(cmd.Params, &p, "snippets/delete"); err != nil {
			return nil, err
		}
		if store.Dir() == "" {
			return nil, errors.New("config directory is unavailable")
		}
		deleted, next, err := store.DeleteSnippet(p.Name)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"deleted":  deleted,
			"snippets": nonNilSnippets(next.Snippets),
		}, nil

	default:
		return nil, errors.New("unsupported snippets command")
	}
}
