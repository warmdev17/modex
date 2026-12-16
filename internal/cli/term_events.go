package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/supervisor"
)

func runTerm(ctx context.Context, args []string, deps Deps) error {
	if len(args) == 0 {
		return errors.New("usage: modex term <list|create|read|write|resize|signal|close|attach> [flags]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "help", "--help", "-h":
		_, _ = fmt.Fprintln(deps.Stdout, "Usage: modex term <list|create|read|write|resize|signal|close|attach> [flags] [--json]")
		return nil
	case "list":
		fs := flag.NewFlagSet("modex term list", flag.ContinueOnError)
		ws := fs.String("workspace", "", "Filter by workspace prefix")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"json": true}); err != nil {
			return err
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		params := map[string]any{}
		if strings.TrimSpace(*ws) != "" {
			params["workspace"] = strings.TrimSpace(*ws)
		}
		raw, err := hc.Call(ctx, "term/list", params)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		var res struct {
			Terms []ptybroker.SessionInfo `json:"terms"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		rows := make([][]string, 0, len(res.Terms))
		for _, t := range res.Terms {
			rows = append(rows, []string{
				t.TermID,
				firstNonEmpty(t.Title, t.Shell),
				t.Status,
				fmt.Sprintf("%dx%d", t.Cols, t.Rows),
				t.Cwd,
			})
		}
		return writeTable(deps.Stdout, []string{"TERM_ID", "TITLE", "STATUS", "SIZE", "CWD"}, rows)

	case "create":
		fs := flag.NewFlagSet("modex term create", flag.ContinueOnError)
		cwdFlag := fs.String("cwd", "", "Working directory")
		title := fs.String("title", "", "Session title")
		shell := fs.String("shell", "", "Shell binary override")
		cols := fs.Int("cols", 0, "Terminal columns")
		rows := fs.Int("rows", 0, "Terminal rows")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"json": true}); err != nil {
			return err
		}
		cwd, err := resolveWorkspace(*cwdFlag, deps)
		if err != nil {
			return err
		}
		params := map[string]any{"cwd": cwd}
		if strings.TrimSpace(*title) != "" {
			params["title"] = strings.TrimSpace(*title)
		}
		if strings.TrimSpace(*shell) != "" {
			params["shell"] = strings.TrimSpace(*shell)
		}
		if *cols > 0 {
			params["cols"] = *cols
		}
		if *rows > 0 {
			params["rows"] = *rows
		}
		if cmdArgs := fs.Args(); len(cmdArgs) > 0 {
			params["command"] = cmdArgs
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "term/create", params)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		var out struct {
			Term ptybroker.SessionInfo `json:"term"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return err
		}
		_, err = fmt.Fprintf(deps.Stdout, "%s\t%s\t%dx%d\t%s\n",
			hubclient.SanitizeTerminalText(out.Term.TermID),
			hubclient.SanitizeTerminalText(firstNonEmpty(out.Term.Title, out.Term.Shell)),
			out.Term.Cols,
			out.Term.Rows,
			hubclient.SanitizeTerminalText(out.Term.Cwd),
		)
		return err

	case "read":
		fs := flag.NewFlagSet("modex term read", flag.ContinueOnError)
		offset := fs.Uint64("offset", 0, "Start byte offset")
		limit := fs.Int("limit", 0, "Maximum bytes to read")
		rawOut := fs.Bool("raw", false, "Write decoded output bytes verbatim")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"raw": true, "json": true}); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: modex term read <term_id> [--offset N] [--limit N] [--raw] [--json]")
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		params := map[string]any{"term_id": strings.TrimSpace(fs.Arg(0)), "offset": *offset}
		if *limit > 0 {
			params["limit"] = *limit
		}
		raw, err := hc.Call(ctx, "term/read", params)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		var rr ptybroker.ReadResult
		if err := json.Unmarshal(raw, &rr); err != nil {
			return err
		}
		decoded, err := base64.StdEncoding.DecodeString(rr.DataB64)
		if err != nil {
			return err
		}
		if *rawOut {
			_, err = deps.Stdout.Write(decoded)
			return err
		}
		_, err = fmt.Fprint(deps.Stdout, hubclient.SanitizeTerminalText(string(decoded)))
		return err

	case "write":
		fs := flag.NewFlagSet("modex term write", flag.ContinueOnError)
		dataFlag := fs.String("data", "", "Input data to send (or '-' for stdin)")
		newline := fs.Bool("newline", false, "Append trailing newline")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"newline": true, "json": true}); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("usage: modex term write <term_id> [<data>|-] [--data ...] [--newline] [--json]")
		}
		termID := strings.TrimSpace(fs.Arg(0))
		inputSrc := *dataFlag
		if inputSrc == "" && fs.NArg() > 1 {
			inputSrc = strings.Join(fs.Args()[1:], " ")
		}
		var payload []byte
		if inputSrc == "-" {
			rawBytes, err := io.ReadAll(io.LimitReader(deps.Stdin, ptybroker.MaxWriteBytes))
			if err != nil {
				return err
			}
			payload = rawBytes
		} else {
			payload = []byte(inputSrc)
		}
		if *newline {
			payload = append(payload, '\n')
		}
		if len(payload) > ptybroker.MaxWriteBytes {
			return fmt.Errorf("write payload exceeds %d byte limit", ptybroker.MaxWriteBytes)
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "term/write", map[string]any{
			"term_id":  termID,
			"data_b64": base64.StdEncoding.EncodeToString(payload),
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		return nil

	case "resize":
		fs := flag.NewFlagSet("modex term resize", flag.ContinueOnError)
		cols := fs.Int("cols", 0, "Target columns")
		rows := fs.Int("rows", 0, "Target rows")
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"json": true}); err != nil {
			return err
		}
		if fs.NArg() != 1 || *cols <= 0 || *rows <= 0 {
			return errors.New("usage: modex term resize <term_id> --cols N --rows N [--json]")
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "term/resize", map[string]any{
			"term_id": strings.TrimSpace(fs.Arg(0)),
			"cols":    *cols,
			"rows":    *rows,
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		return nil

	case "signal":
		fs := flag.NewFlagSet("modex term signal", flag.ContinueOnError)
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"json": true}); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return errors.New("usage: modex term signal <term_id> <SIGINT|SIGTERM|SIGKILL|SIGHUP|EOF> [--json]")
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "term/signal", map[string]any{
			"term_id": strings.TrimSpace(fs.Arg(0)),
			"signal":  strings.TrimSpace(fs.Arg(1)),
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		return nil

	case "close":
		fs := flag.NewFlagSet("modex term close", flag.ContinueOnError)
		stateDir := fs.String("state-dir", "", "Supervisor state directory")
		jsonOut := fs.Bool("json", false, "Output JSON")
		if err := parseFlags(fs, rest, map[string]bool{"json": true}); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: modex term close <term_id> [--json]")
		}
		hc, _, err := dialHub(ctx, *stateDir, false, deps)
		if err != nil {
			return err
		}
		defer hc.Close()

		raw, err := hc.Call(ctx, "term/close", map[string]any{"term_id": strings.TrimSpace(fs.Arg(0))})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeRawJSON(deps.Stdout, raw)
		}
		return nil

	case "attach":
		return runTermAttach(ctx, rest, deps)

	default:
		return fmt.Errorf("unknown term subcommand %q", sub)
	}
}

func runTermAttach(ctx context.Context, args []string, deps Deps) error {
	fs := flag.NewFlagSet("modex term attach", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "Supervisor state directory")
	if err := parseFlags(fs, args, map[string]bool{}); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: modex term attach <term_id>")
	}
	termID := strings.TrimSpace(fs.Arg(0))
	hc, _, err := dialHub(ctx, *stateDir, true, deps)
	if err != nil {
		return err
	}
	defer hc.Close()

	attachCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Sync initial terminal size when attached to an interactive TTY and restore cleanly on exit.
	if deps.IsTTY(deps.Stdin) {
		if cols, rows, serr := deps.TermSize(deps.Stdout); serr == nil && cols > 0 && rows > 0 {
			_, _ = hc.Call(attachCtx, "term/resize", map[string]any{
				"term_id": termID,
				"cols":    cols,
				"rows":    rows,
			})
		}
		if rawState, rerr := deps.MakeRaw(deps.Stdin); rerr == nil {
			defer func() { _ = deps.RestoreTerm(deps.Stdin, rawState) }()
		}
	}

	rr, err := hubclient.CallJSON[ptybroker.ReadResult](attachCtx, hc, "term/read", map[string]any{
		"term_id": termID,
		"offset":  uint64(0),
	})
	if err != nil {
		return err
	}
	if rr.DataB64 != "" {
		if initial, derr := base64.StdEncoding.DecodeString(rr.DataB64); derr == nil && len(initial) > 0 {
			_, _ = deps.Stdout.Write(initial)
		}
	}
	lastOffset := rr.NextOffset
	if rr.Status == "exited" {
		return nil
	}

	type inputChunk struct {
		data   []byte
		detach bool
		err    error
	}
	inCh := make(chan inputChunk, 8)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, rerr := deps.Stdin.Read(buf)
			if n > 0 {
				var out []byte
				detached := false
				for _, b := range buf[:n] {
					if b == 0x1d { // Ctrl+] detaches cleanly without killing the remote PTY.
						detached = true
						break
					}
					out = append(out, b)
				}
				select {
				case inCh <- inputChunk{data: out, detach: detached}:
				case <-attachCtx.Done():
					return
				}
				if detached {
					return
				}
			}
			if rerr != nil {
				select {
				case inCh <- inputChunk{err: rerr}:
				case <-attachCtx.Done():
				}
				return
			}
		}
	}()

	var resizeCh <-chan [2]int
	if deps.IsTTY(deps.Stdout) {
		resizeCh = watchTermResize(attachCtx, func() (int, int, error) {
			return deps.TermSize(deps.Stdout)
		})
	}

	catchUpFrom := func(from uint64) error {
		cur, cerr := hubclient.CallJSON[ptybroker.ReadResult](attachCtx, hc, "term/read", map[string]any{
			"term_id": termID,
			"offset":  from,
		})
		if cerr != nil {
			return cerr
		}
		if cur.DataB64 != "" {
			if decoded, derr := base64.StdEncoding.DecodeString(cur.DataB64); derr == nil && len(decoded) > 0 {
				_, _ = deps.Stdout.Write(decoded)
			}
		}
		if cur.NextOffset > lastOffset {
			lastOffset = cur.NextOffset
		}
		return nil
	}

	for {
		select {
		case <-attachCtx.Done():
			return nil
		case <-hc.Done():
			return errors.New("supervisor disconnected")
		case sz, ok := <-resizeCh:
			if !ok {
				resizeCh = nil
				continue
			}
			if sz[0] > 0 && sz[1] > 0 {
				_, _ = hc.Call(attachCtx, "term/resize", map[string]any{
					"term_id": termID,
					"cols":    sz[0],
					"rows":    sz[1],
				})
			}
		case chunk := <-inCh:
			if len(chunk.data) > 0 {
				_, werr := hc.Call(attachCtx, "term/write", map[string]any{
					"term_id":  termID,
					"data_b64": base64.StdEncoding.EncodeToString(chunk.data),
				})
				if werr != nil {
					return werr
				}
			}
			if chunk.detach || chunk.err == io.EOF {
				return nil
			}
			if chunk.err != nil {
				return chunk.err
			}
		case ev, ok := <-hc.Events():
			if !ok {
				return nil
			}
			switch ev.Event {
			case "term/output":
				var p struct {
					TermID     string `json:"term_id"`
					Offset     uint64 `json:"offset"`
					NextOffset uint64 `json:"next_offset"`
					DataB64    string `json:"data_b64"`
				}
				if json.Unmarshal(ev.Params, &p) != nil || p.TermID != termID {
					continue
				}
				if p.NextOffset <= lastOffset {
					continue
				}
				if p.Offset > lastOffset {
					if err := catchUpFrom(lastOffset); err != nil {
						return err
					}
					continue
				}
				decoded, derr := base64.StdEncoding.DecodeString(p.DataB64)
				if derr != nil {
					continue
				}
				skip := int(lastOffset - p.Offset)
				if skip < len(decoded) {
					_, _ = deps.Stdout.Write(decoded[skip:])
				}
				lastOffset = p.NextOffset
			case "term/exited":
				var p struct {
					TermID string `json:"term_id"`
				}
				if json.Unmarshal(ev.Params, &p) == nil && p.TermID == termID {
					_ = catchUpFrom(lastOffset)
					return nil
				}
			case "term/closed":
				var p struct {
					TermID string `json:"term_id"`
				}
				if json.Unmarshal(ev.Params, &p) == nil && p.TermID == termID {
					return nil
				}
			}
		}
	}
}

func runEvents(ctx context.Context, args []string, deps Deps) error {
	fs := flag.NewFlagSet("modex events", flag.ContinueOnError)
	since := fs.Uint64("since", 0, "Replay journaled events after cursor sequence")
	filter := fs.String("filter", "", "Event name prefix filter (e.g. worker/ or turn/)")
	ephemeral := fs.Bool("ephemeral", false, "Include ephemeral events (e.g. term/output)")
	stateDir := fs.String("state-dir", "", "Supervisor state directory")
	jsonOut := fs.Bool("json", false, "Output NDJSON frames")
	if err := parseFlags(fs, args, map[string]bool{"ephemeral": true, "json": true}); err != nil {
		return err
	}

	hc, _, err := deps.Dial(ctx, *stateDir, supervisor.HubDialOptions{
		Cursor:       *since,
		ClientKind:   "cli",
		CLI:          true,
		Heartbeat:    true,
		IgnoreEvents: false,
	})
	if err != nil {
		return err
	}
	defer hc.Close()

	prefix := strings.TrimSpace(*filter)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-hc.Done():
			return errors.New("supervisor disconnected")
		case ev, ok := <-hc.Events():
			if !ok {
				return nil
			}
			if !*ephemeral && ev.Ephemeral {
				continue
			}
			if prefix != "" && !strings.HasPrefix(ev.Event, prefix) {
				continue
			}
			if *jsonOut {
				line, merr := json.Marshal(struct {
					Seq       uint64          `json:"seq"`
					Snapshot  bool            `json:"snapshot,omitempty"`
					Ephemeral bool            `json:"ephemeral,omitempty"`
					Event     string          `json:"event"`
					Params    json.RawMessage `json:"params,omitempty"`
				}{
					Seq:       ev.Seq,
					Snapshot:  ev.Snapshot,
					Ephemeral: ev.Ephemeral,
					Event:     ev.Event,
					Params:    ev.Params,
				})
				if merr != nil {
					continue
				}
				_, _ = fmt.Fprintln(deps.Stdout, string(line))
			} else {
				tag := fmt.Sprintf("[%d]", ev.Seq)
				if ev.Ephemeral {
					tag = "[ephemeral]"
				} else if ev.Snapshot {
					tag = "[snapshot]"
				}
				_, _ = fmt.Fprintf(deps.Stdout, "%s %s %s\n",
					tag,
					hubclient.SanitizeTerminalText(ev.Event),
					hubclient.SanitizeTerminalText(string(ev.Params)),
				)
			}
		}
	}
}
