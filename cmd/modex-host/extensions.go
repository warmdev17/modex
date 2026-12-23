package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/extensions"
)

type extensionsDeps struct {
	HomeDir string
}

type extensionsListParams struct {
	Workspace string `json:"workspace,omitempty"`
}

type extensionsToggleParams struct {
	ID        string `json:"id"`
	Enabled   *bool  `json:"enabled"`
	Workspace string `json:"workspace,omitempty"`
}

func decodeStrictJSONObject(raw json.RawMessage, dst any, label string) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] != '{' {
		return errors.New(label + " params must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid " + label + " parameters")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("unexpected trailing data in " + label + " parameters")
	}
	return nil
}

func resolveExtensionsWorkspace(paramWs, defaultWs string) (string, error) {
	ws := strings.TrimSpace(paramWs)
	if ws == "" {
		ws = strings.TrimSpace(defaultWs)
	}
	if ws == "" {
		return "", nil
	}
	if strings.ContainsRune(ws, 0) || !filepath.IsAbs(ws) {
		return "", errors.New("workspace must be an absolute path")
	}
	return filepath.Clean(ws), nil
}

func handleExtensionsCommand(defaultWorkspace string, cmd bridge.Command, deps extensionsDeps) (any, error) {
	switch cmd.Method {
	case "extensions/list":
		var p extensionsListParams
		if err := decodeStrictJSONObject(cmd.Params, &p, "extensions/list"); err != nil {
			return nil, err
		}
		ws, err := resolveExtensionsWorkspace(p.Workspace, defaultWorkspace)
		if err != nil {
			return nil, err
		}
		return extensions.List(extensions.Options{HomeDir: deps.HomeDir, Workspace: ws}), nil

	case "extensions/mcp/toggle":
		var p extensionsToggleParams
		if err := decodeStrictJSONObject(cmd.Params, &p, "extensions/mcp/toggle"); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.ID) == "" || p.Enabled == nil {
			return nil, errors.New("id and enabled are required")
		}
		ws, err := resolveExtensionsWorkspace(p.Workspace, defaultWorkspace)
		if err != nil {
			return nil, err
		}
		return extensions.ToggleMCP(extensions.Options{HomeDir: deps.HomeDir, Workspace: ws}, p.ID, *p.Enabled)

	case "extensions/skill/toggle":
		var p extensionsToggleParams
		if err := decodeStrictJSONObject(cmd.Params, &p, "extensions/skill/toggle"); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.ID) == "" || p.Enabled == nil {
			return nil, errors.New("id and enabled are required")
		}
		ws, err := resolveExtensionsWorkspace(p.Workspace, defaultWorkspace)
		if err != nil {
			return nil, err
		}
		return extensions.ToggleSkill(extensions.Options{HomeDir: deps.HomeDir, Workspace: ws}, p.ID, *p.Enabled)

	default:
		return nil, errors.New("unsupported extensions command")
	}
}
