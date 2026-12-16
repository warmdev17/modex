package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/ptybroker"
)

func decodeStrictParams(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("unexpected trailing JSON input")
	}
	return nil
}

func handleTermCommand(defaultCwd string, broker *ptybroker.Broker, cmd bridge.Command) (any, error) {
	if broker == nil {
		return nil, errors.New("terminal broker unavailable")
	}
	switch cmd.Method {
	case "term/create":
		var p struct {
			Cwd     string            `json:"cwd"`
			Title   string            `json:"title"`
			Shell   string            `json:"shell"`
			Command []string          `json:"command"`
			Cols    int               `json:"cols"`
			Rows    int               `json:"rows"`
			Env     map[string]string `json:"env"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid term/create params")
		}
		cwd := strings.TrimSpace(p.Cwd)
		if cwd == "" {
			cwd = defaultCwd
		}
		info, err := broker.Create(ptybroker.CreateRequest{
			Cwd:     cwd,
			Title:   p.Title,
			Shell:   p.Shell,
			Command: p.Command,
			Cols:    p.Cols,
			Rows:    p.Rows,
			Env:     p.Env,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"term": info}, nil

	case "term/list":
		var p struct {
			Workspace string `json:"workspace"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid term/list params")
		}
		return map[string]any{"terms": broker.List(p.Workspace)}, nil

	case "term/read":
		var p struct {
			TermID string `json:"term_id"`
			Offset uint64 `json:"offset"`
			Limit  int    `json:"limit"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid term/read params")
		}
		return broker.Read(p.TermID, p.Offset, p.Limit)

	case "term/write":
		var p struct {
			TermID  string  `json:"term_id"`
			Data    *string `json:"data"`
			DataB64 *string `json:"data_b64"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid term/write params")
		}
		if (p.Data == nil && p.DataB64 == nil) || (p.Data != nil && p.DataB64 != nil) {
			return nil, errors.New("provide exactly one of data or data_b64")
		}
		var raw []byte
		if p.Data != nil {
			if len(*p.Data) > ptybroker.MaxWriteBytes {
				return nil, errors.New("write exceeds maximum size")
			}
			raw = []byte(*p.Data)
		} else {
			decoded, err := base64.StdEncoding.DecodeString(*p.DataB64)
			if err != nil {
				return nil, errors.New("invalid base64 payload")
			}
			raw = decoded
		}
		written, err := broker.Write(p.TermID, raw)
		if err != nil {
			return nil, err
		}
		return map[string]any{"term_id": p.TermID, "written": written}, nil

	case "term/resize":
		var p struct {
			TermID string `json:"term_id"`
			Cols   int    `json:"cols"`
			Rows   int    `json:"rows"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid term/resize params")
		}
		info, err := broker.Resize(p.TermID, p.Cols, p.Rows)
		if err != nil {
			return nil, err
		}
		return map[string]any{"term_id": info.TermID, "cols": info.Cols, "rows": info.Rows}, nil

	case "term/signal":
		var p struct {
			TermID string `json:"term_id"`
			Signal string `json:"signal"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid term/signal params")
		}
		if err := broker.Signal(p.TermID, p.Signal); err != nil {
			return nil, err
		}
		sig, _ := ptybroker.ValidSignal(p.Signal)
		return map[string]any{"term_id": p.TermID, "signal": sig}, nil

	case "term/close":
		var p struct {
			TermID string `json:"term_id"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid term/close params")
		}
		if err := broker.Close(p.TermID); err != nil {
			return nil, err
		}
		return map[string]any{"term_id": p.TermID, "closed": true}, nil

	default:
		return nil, errors.New("unsupported terminal command")
	}
}
