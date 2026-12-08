package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func cliSafeText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

type cliDecision struct {
	ID      string `json:"decision_id"`
	Method  string `json:"method"`
	Thread  string `json:"thread_id"`
	Context struct {
		Reason    string        `json:"reason"`
		Command   string        `json:"command"`
		Choices   []string      `json:"availableDecisions"`
		Questions []cliQuestion `json:"questions"`
	} `json:"context"`
}

type cliQuestion struct {
	ID         string `json:"id"`
	Question   string `json:"question"`
	OtherID    string `json:"otherId"`
	AllowOther *bool  `json:"allowOther"`
	Options    []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
		Value       string `json:"value"`
	} `json:"options"`
}

func (d cliDecision) nativeQuestion(agent string) bool {
	return catalogHasCapability(agent, "queued_questions") && d.Method == "item/tool/requestUserInput" && len(d.Context.Questions) > 0 && slices.Contains(d.Context.Choices, "cancel")
}

func (q cliQuestion) hasOther() bool {
	return q.OtherID != "" && (q.AllowOther == nil || *q.AllowOther)
}

func (q cliQuestion) nativeAnswer(input string) (string, string) {
	text, writeIn := input, false
	if len(q.Options) > 0 {
		text, writeIn = strings.CutPrefix(input, "/other ")
	}
	if len(q.Options) == 0 || writeIn && q.hasOther() {
		if strings.TrimSpace(text) == "" || len(text) > 4096 || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
			return "", ""
		}
		if len(q.Options) == 0 {
			return q.ID, text
		}
		return q.OtherID, text
	}
	n, err := strconv.Atoi(input)
	if err != nil || n < 1 || n > len(q.Options) || q.Options[n-1].Value == "" {
		return "", ""
	}
	return q.ID, q.Options[n-1].Value
}

func (q cliQuestion) nativeLines() []string {
	lines := []string{cliSafeText(q.Question)}
	for i, option := range q.Options {
		lines = append(lines, fmt.Sprintf("  %d. %s", i+1, cliSafeText(option.Label)))
	}
	if q.hasOther() {
		lines = append(lines, "Type /other followed by your answer to write in a choice.")
	}
	return lines
}

func cliDecisionExtra(raw json.RawMessage) []string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	var keys []string
	for key := range fields {
		switch key {
		case "command", "reason", "availableDecisions", "questions":
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var lines []string
	for _, key := range keys {
		var value string
		if json.Unmarshal(fields[key], &value) != nil {
			value = string(fields[key])
		}
		lines = append(lines, cliSafeText(key+": "+value))
	}
	return lines
}

type cliChatReply struct {
	kind string
	data json.RawMessage
	err  error
}
type cliChatLine struct {
	text string
	err  error
}

type cliChatEntry struct {
	label string
	text  string
}

type cliChatOutput struct {
	start func()
	line  func(cliChatEntry)
	delta func(text string, begin bool)
}

func cliChatFooter(agentID string) string {
	parts := []string{"Live", "/status"}
	if catalogHasCapability(agentID, "slash_commands") {
		parts = append(parts, "/skills")
	}
	if catalogHasCapability(agentID, "session_options") || catalogHasCapability(agentID, "plan_mode") {
		parts = append(parts, "/mode")
	}
	parts = append(parts, "/stop", "/quit")
	return strings.Join(parts, " · ")
}

func runAgentCLIChat(ctx context.Context, input *bufio.Reader, out io.Writer, client *localCLIClient, agentID, agentLabel, workspace, threadID string) error {
	return runAgentCLIChatWithOutput(ctx, input, client, agentID, workspace, threadID, cliChatOutput{
		start: func() {
			cliRenderFrame(out, cliSafeText(agentLabel), cliSafeText(workspace), nil, cliChatFooter(agentID))
		},
		line: func(entry cliChatEntry) {
			if entry.label != "" {
				fmt.Fprintln(out, entry.label+": "+entry.text)
			} else {
				fmt.Fprintln(out, entry.text)
			}
		},
		delta: func(text string, begin bool) {
			if begin {
				fmt.Fprint(out, "assistant: ")
			}
			fmt.Fprint(out, text)
		},
	})
}

func runAgentCLIChatWithOutput(ctx context.Context, input *bufio.Reader, client *localCLIClient, agentID, workspace, threadID string, out cliChatOutput) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	client.watchEvents()
	params := map[string]any{"workspace": workspace}
	method := "threads/resume"
	if threadID == "" {
		method = "threads/start"
		params["agent"] = agentID
	} else {
		params["thread_id"] = threadID
	}
	result, err := client.Call(ctx, method, params)
	if err != nil {
		return err
	}
	var initial struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal(result, &initial) != nil || initial.Thread.ID == "" {
		return errors.New("invalid thread response")
	}
	threadID = initial.Thread.ID
	result, err = client.Call(ctx, "threads/read", map[string]any{"thread_id": threadID, "workspace": workspace, "include_turns": true, "limit": 30})
	if err != nil {
		return err
	}
	historySequence := client.historySequence()
	var history struct {
		Messages []struct {
			ID   string `json:"id"`
			Role string `json:"role"`
			Text string `json:"text"`
		} `json:"messages"`
		Active   bool    `json:"active_turn"`
		ActiveID string  `json:"active_turn_id"`
		Next     *string `json:"next_cursor"`
	}
	if json.Unmarshal(result, &history) != nil {
		return errors.New("invalid history response")
	}
	var lines []cliChatEntry
	addLine := func(text string) { lines = append(lines, cliChatEntry{text: text}) }
	addMessage := func(label, text string) { lines = append(lines, cliChatEntry{label, cliSafeText(text)}) }
	historyUsers := map[string]bool{}
	historyAssistant := map[string]string{}
	for _, m := range history.Messages {
		if m.ID != "" {
			if m.Role == "user" {
				historyUsers[m.ID] = true
			}
			if m.Role == "assistant" {
				historyAssistant[m.ID] = m.Text
			}
		}
		if (m.Role == "user" || m.Role == "assistant") && m.Text != "" {
			addMessage(m.Role, m.Text)
		}
	}
	if history.Next != nil && *history.Next != "" {
		addLine("Use /older to load earlier messages.")
	}
	busy := history.ActiveID
	activeUnknown := history.Active && busy == ""
	completedSinceStart := false
	if history.Active && busy == "" {
		addLine("A turn is active; wait for its status.")
	}
	out.start()
	streamOpen := false
	draw := func() {
		if len(lines) != 0 && streamOpen {
			out.line(cliChatEntry{})
			streamOpen = false
		}
		for _, line := range lines {
			out.line(line)
		}
		clear(lines)
		lines = lines[:0]
	}
	writeDelta := func(text string) {
		out.delta(cliSafeText(text), !streamOpen)
		streamOpen = true
	}
	draw()
	inputs := make(chan cliChatLine)
	ack := make(chan struct{})
	go func() {
		for {
			line, e := input.ReadString('\n')
			select {
			case inputs <- cliChatLine{strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), e}:
			case <-ctx.Done():
				return
			}
			if e != nil {
				return
			}
			select {
			case <-ack:
			case <-ctx.Done():
				return
			}
		}
	}()
	replies := make(chan cliChatReply, 8)
	call := func(kind, method string, p any) {
		go func() {
			data, e := client.Call(ctx, method, p)
			select {
			case replies <- cliChatReply{kind, data, e}:
			case <-ctx.Done():
			}
		}()
	}
	answers := map[string]any{}
	question := 0
	var decision *cliDecision
	var queue []*cliDecision
	contexts := map[string]json.RawMessage{}
	known := map[string]bool{}
	showQuestion := func() {
		for _, line := range decision.Context.Questions[question].nativeLines() {
			addLine(line)
		}
	}
	showNext := func() {
		if decision != nil || len(queue) == 0 {
			return
		}
		decision = queue[0]
		queue = queue[1:]
		d := decision
		question = 0
		answers = map[string]any{}
		addLine("Permission/input required: " + cliSafeText(d.Context.Reason))
		if d.Context.Command != "" {
			addLine(cliSafeText(d.Context.Command))
		}
		for _, line := range cliDecisionExtra(contexts[d.ID]) {
			addLine(line)
		}
		if d.Method == "item/fileChange/requestApproval" && len(d.Context.Choices) == 0 {
			d.Context.Choices = []string{"decline", "cancel"}
		}
		if d.nativeQuestion(agentID) {
			addLine("Use /cancel to dismiss the form.")
			showQuestion()
		} else if len(d.Context.Questions) > 0 {
			addLine(cliSafeText(d.Context.Questions[0].Question))
			for _, o := range d.Context.Questions[0].Options {
				addLine(cliSafeText("  " + o.Label + " " + o.Description))
			}
		} else {
			var choices []string
			for _, choice := range d.Context.Choices {
				if choice == "accept" || choice == "decline" || choice == "cancel" {
					choices = append(choices, choice)
				}
			}
			addLine("Choose: " + cliSafeText(strings.Join(choices, ", ")))
		}
	}
	responding := ""
	closeDecision := func(id string) {
		decision = nil
		delete(known, id)
		delete(contexts, id)
		showNext()
		draw()
	}
	respond := func(d *cliDecision, result map[string]any) {
		kind := "decision"
		if d.nativeQuestion(agentID) {
			responding = d.ID
			kind = "question"
		} else {
			closeDecision(d.ID)
		}
		call(kind, "decision/respond", map[string]any{"decision_id": d.ID, "result": result})
	}
	pending := false
	olderCursor := ""
	streamed := map[string]*strings.Builder{}
	for id, value := range historyAssistant {
		streamed[id] = new(strings.Builder)
		streamed[id].WriteString(value)
	}
	overlap := map[string]int{}
	needAck := false
	for {
		if needAck {
			select {
			case ack <- struct{}{}:
			case <-ctx.Done():
				return ctx.Err()
			}
			needAck = false
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-client.done:
			return errors.New("supervisor disconnected; reconnect to refresh history")
		case r := <-replies:
			if r.kind == "turn" {
				pending = false
			}
			if r.kind == "question" {
				if decision != nil && decision.ID == responding {
					if r.err == nil {
						closeDecision(responding)
					} else {
						question = 0
						answers = map[string]any{}
						showQuestion()
					}
				}
				responding = ""
			}
			if r.err != nil {
				if r.kind == "history" && olderCursor != "" {
					history.Next = &olderCursor
				}
				addLine("Error: " + cliSafeText(r.err.Error()))
				draw()
				continue
			}
			if r.kind == "history" {
				var page struct {
					Messages []struct {
						Role string `json:"role"`
						Text string `json:"text"`
					} `json:"messages"`
					Next *string `json:"next_cursor"`
				}
				if json.Unmarshal(r.data, &page) != nil {
					addLine("Invalid history response.")
				} else {
					history.Next = page.Next
					olderCursor = ""
					addLine("Earlier messages:")
					for _, m := range page.Messages {
						if (m.Role == "user" || m.Role == "assistant") && m.Text != "" {
							addMessage(m.Role, m.Text)
						}
					}
				}
				draw()
				continue
			}
			if r.kind == "status" {
				for _, line := range formatCLIStatus(r.data) {
					addLine(line)
				}
				draw()
				continue
			}
			if r.kind == "skills" {
				for _, line := range formatCLISkills(r.data) {
					addLine(line)
				}
				draw()
				continue
			}
			if r.kind == "mode_list" || r.kind == "mode_set" {
				for _, line := range formatCLIModeOptions(r.data, r.kind == "mode_set") {
					addLine(line)
				}
				draw()
				continue
			}
			if r.kind == "plan_mode_set" {
				var sess struct {
					Mode string `json:"mode"`
				}
				if json.Unmarshal(r.data, &sess) == nil && sess.Mode != "" {
					addLine("Mode set to " + cliSafeText(sess.Mode) + ".")
				} else {
					addLine("Mode updated.")
				}
				draw()
				continue
			}
			if r.kind == "turn" {
				var v struct {
					Turn struct {
						ID string `json:"id"`
					} `json:"turn"`
				}
				if json.Unmarshal(r.data, &v) == nil && busy == "" && !completedSinceStart {
					busy = v.Turn.ID
				}
			}
		case ev := <-client.events:
			var p struct {
				ThreadID string `json:"threadId"`
				Thread   string `json:"thread_id"`
				TurnID   string `json:"turnId"`
				ItemID   string `json:"itemId"`
				Delta    string `json:"delta"`
				Turn     struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"turn"`
				Item struct {
					ID       string `json:"id"`
					Text     string `json:"text"`
					Type     string `json:"type"`
					Command  string `json:"command"`
					ExitCode *int   `json:"exitCode"`
					Changes  []struct {
						Path string `json:"path"`
					} `json:"changes"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"item"`
				DecisionID string `json:"decision_id"`
			}
			if json.Unmarshal(ev.Params, &p) != nil {
				continue
			}
			tid := p.ThreadID
			if tid == "" {
				tid = p.Thread
			}
			if ev.Event != "decision/resolved" && ev.Event != "decision/reset" && tid != threadID {
				continue
			}
			switch ev.Event {
			case "turn/started":
				activeUnknown = false
				completedSinceStart = false
				busy = p.Turn.ID
				if busy == "" {
					busy = p.TurnID
				}
				addLine("Turn started. Use /stop to interrupt.")
			case "turn/completed":
				activeUnknown = false
				completedSinceStart = true
				busy = ""
				pending = false
				status := p.Turn.Status
				switch status {
				case "failed":
					addLine("Turn failed.")
				case "interrupted":
					addLine("Turn interrupted.")
				default:
					addLine("Turn completed.")
				}
				clear(streamed)
			case "item/agentMessage/delta":
				delta := p.Delta
				if ev.seq <= historySequence && p.ItemID != "" {
					historyText := historyAssistant[p.ItemID]
					used := overlap[p.ItemID]
					if used < len(historyText) && strings.HasPrefix(historyText[used:], delta) {
						overlap[p.ItemID] += len(delta)
						delta = ""
					} else if used < len(historyText) && strings.HasPrefix(delta, historyText[used:]) {
						delta = delta[len(historyText)-used:]
						overlap[p.ItemID] = len(historyText)
					} else {
						overlap[p.ItemID] = len(historyText)
					}
				}
				if delta != "" {
					writeDelta(delta)
					if streamed[p.ItemID] == nil {
						streamed[p.ItemID] = new(strings.Builder)
					}
					streamed[p.ItemID].WriteString(delta)
				}

			case "item/started":
				switch p.Item.Type {
				case "commandExecution":
					if cmdText := strings.TrimSpace(p.Item.Command); cmdText != "" {
						addLine("[cmd] " + cliSafeText(cmdText))
					}
				case "fileChange":
					paths := make([]string, 0, len(p.Item.Changes))
					for _, ch := range p.Item.Changes {
						if ch.Path != "" {
							paths = append(paths, ch.Path)
						}
					}
					if len(paths) > 0 {
						addLine("[file] " + cliSafeText(strings.Join(paths, ", ")))
					}
				}
			case "item/completed":
				if p.Item.Type == "commandExecution" && p.Item.ExitCode != nil && *p.Item.ExitCode != 0 {
					addLine(fmt.Sprintf("[cmd exit %d]", *p.Item.ExitCode))
				}
				if p.Item.Type == "agentMessage" && p.Item.Text != "" {
					previous := ""
					if b := streamed[p.Item.ID]; b != nil {
						previous = b.String()
					}
					if strings.HasPrefix(p.Item.Text, previous) {
						suffix := p.Item.Text[len(previous):]
						if suffix != "" {
							writeDelta(suffix)
						}
					} else {
						addMessage("assistant (updated)", p.Item.Text)
					}
				}
				if p.Item.Type == "userMessage" && !(ev.seq <= historySequence && p.Item.ID != "" && historyUsers[p.Item.ID]) {
					for _, v := range p.Item.Content {
						if v.Text != "" {
							addMessage("user", v.Text)
						}
					}
				}
			case "decision/required":
				var d cliDecision
				if json.Unmarshal(ev.Params, &d) != nil || d.ID == "" || known[d.ID] {
					continue
				}
				known[d.ID] = true
				var raw struct {
					Context json.RawMessage `json:"context"`
				}
				_ = json.Unmarshal(ev.Params, &raw)
				contexts[d.ID] = raw.Context
				queue = append(queue, &d)
				showNext()
			case "decision/resolved":
				delete(known, p.DecisionID)
				delete(contexts, p.DecisionID)
				if decision != nil && decision.ID == p.DecisionID {
					decision = nil
					addLine("Decision resolved.")
				}
				for i := 0; i < len(queue); i++ {
					if queue[i].ID == p.DecisionID {
						queue = append(queue[:i], queue[i+1:]...)
						break
					}
				}
				showNext()
			case "decision/reset":
				decision = nil
				queue = nil
				clear(known)
				clear(contexts)
				addLine("Pending decisions cleared.")

			case "error":
				addLine("Agent reported an error; check the session history.")
			default:
				continue
			}
			draw()
		case line := <-inputs:
			text := line.text
			needAck = line.err == nil
			if text == "" && line.err != nil {
				if line.err == io.EOF {
					return nil
				}
				return fmt.Errorf("terminal input: %w", line.err)
			}
			if text == "/quit" {
				return nil
			}
			if text == "/older" {
				if history.Next == nil || *history.Next == "" {
					addLine("No earlier messages.")
					draw()
				} else {
					cursor := *history.Next
					olderCursor = cursor
					history.Next = nil
					call("history", "threads/read", map[string]any{"thread_id": threadID, "workspace": workspace, "include_turns": true, "limit": 30, "cursor": cursor})
				}
				continue
			}
			if text == "/stop" {
				if busy != "" {
					call("stop", "turn/interrupt", map[string]any{"thread_id": threadID, "turn_id": busy, "workspace": workspace})
				} else {
					addLine("No active turn to stop.")
					draw()
				}
				continue
			}
			if text == "/status" || text == "/usage" {
				params := map[string]any{"thread_id": threadID, "workspace": workspace}
				if catalogHasCapability(agentID, "session_options") || agentID == "claude" {
					params["force_reload"] = true
				}
				call("status", "threads/status", params)
				continue
			}
			if text == "/skills" || text == "/commands" {
				if !catalogHasCapability(agentID, "slash_commands") {
					addLine("/skills is unavailable for this runtime.")
					draw()
					continue
				}
				call("skills", "threads/commands", map[string]any{"thread_id": threadID, "workspace": workspace})
				continue
			}
			if text == "/mode" || strings.HasPrefix(text, "/mode ") {
				arg := strings.TrimSpace(strings.TrimPrefix(text, "/mode"))
				if catalogHasCapability(agentID, "session_options") {
					if arg == "" {
						call("mode_list", "threads/options", map[string]any{"thread_id": threadID, "workspace": workspace})
					} else {
						call("mode_set", "threads/options/set", map[string]any{"thread_id": threadID, "workspace": workspace, "option_id": "mode", "value": arg})
					}
					continue
				}
				if catalogHasCapability(agentID, "plan_mode") {
					if arg == "" {
						addLine("Modes: default, plan (use /mode default or /mode plan)")
						draw()
					} else if arg != "default" && arg != "plan" {
						addLine("Unsupported mode. Use /mode default or /mode plan.")
						draw()
					} else {
						call("plan_mode_set", "threads/mode", map[string]any{"thread_id": threadID, "workspace": workspace, "mode": arg})
					}
					continue
				}
				addLine("/mode is unavailable for this runtime.")
				draw()
				continue
			}
			if decision != nil && text != "" {
				d := decision
				if d.nativeQuestion(agentID) {
					if responding != "" {
						addLine("Waiting for the question response.")
						draw()
						continue
					}
					if text == "/cancel" {
						respond(d, map[string]any{"decision": "cancel"})
						continue
					}
					key, value := d.Context.Questions[question].nativeAnswer(text)
					if key == "" {
						addLine("Enter an offered choice number or a valid text answer.")
						draw()
						continue
					}
					answers[key] = map[string]any{"answers": []string{value}}
					if question+1 < len(d.Context.Questions) {
						question++
						showQuestion()
						draw()
					} else {
						respond(d, map[string]any{"answers": answers})
					}
				} else if len(d.Context.Questions) > 0 {
					q := d.Context.Questions[question]
					answers[q.ID] = map[string]any{"answers": []string{text}}
					question++
					if question < len(d.Context.Questions) {
						addLine(cliSafeText(d.Context.Questions[question].Question))
						draw()
						continue
					}
					respond(d, map[string]any{"answers": answers})
				} else {
					valid := false
					for _, choice := range d.Context.Choices {
						if text == choice && (choice == "accept" || choice == "decline" || choice == "cancel") {
							valid = true
						}
					}
					if !valid {
						addLine("Choose one of the offered decisions.")
						draw()
						continue
					}
					respond(d, map[string]any{"decision": text})
				}
				continue
			}
			if text != "" {
				if busy != "" && !pending && !activeUnknown && catalogHasCapability(agentID, "steer") {
					call("steer", "turn/steer", map[string]any{"thread_id": threadID, "turn_id": busy, "workspace": workspace, "text": text})
				} else if busy != "" || pending || activeUnknown {
					addLine("Wait for the active turn or use /stop.")
					draw()
				} else {
					pending = true
					completedSinceStart = false
					call("turn", "turn/start", map[string]any{"thread_id": threadID, "workspace": workspace, "text": text})
				}
			}
			if line.err != nil {
				if line.err == io.EOF {
					return nil
				}
				return fmt.Errorf("terminal input: %w", line.err)
			}
		}
	}
}

func formatCLIStatus(raw json.RawMessage) []string {
	var payload struct {
		TokenUsage *struct {
			Last *struct {
				TotalTokens int64 `json:"totalTokens"`
			} `json:"last"`
			ModelContextWindow int64 `json:"modelContextWindow"`
		} `json:"token_usage"`
		RateLimits *struct {
			LimitName string `json:"limitName"`
			PlanType  string `json:"planType"`
			Primary   *struct {
				UsedPercent *float64 `json:"usedPercent"`
				ResetsAt    *int64   `json:"resetsAt"`
			} `json:"primary"`
			Secondary *struct {
				UsedPercent *float64 `json:"usedPercent"`
				ResetsAt    *int64   `json:"resetsAt"`
			} `json:"secondary"`
			Groups []struct {
				Name    string `json:"name"`
				Primary *struct {
					UsedPercent *float64 `json:"usedPercent"`
					ResetsAt    *int64   `json:"resetsAt"`
				} `json:"primary"`
				Secondary *struct {
					UsedPercent *float64 `json:"usedPercent"`
					ResetsAt    *int64   `json:"resetsAt"`
				} `json:"secondary"`
			} `json:"groups"`
			Credits *struct {
				Remaining float64 `json:"remaining"`
			} `json:"credits"`
		} `json:"rate_limits"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return []string{"Status unavailable."}
	}
	var lines []string
	if payload.TokenUsage != nil && payload.TokenUsage.Last != nil && payload.TokenUsage.ModelContextWindow > 0 {
		used := payload.TokenUsage.Last.TotalTokens
		win := payload.TokenUsage.ModelContextWindow
		pct := int(math.Round(float64(used) / float64(win) * 100))
		lines = append(lines, fmt.Sprintf("Context: %d%% used (%d / %d tokens)", pct, used, win))
	} else {
		lines = append(lines, "Context: unavailable")
	}
	formatWin := func(label string, used *float64, resets *int64) string {
		if used == nil {
			return label + ": unavailable"
		}
		rem := int(math.Round(100.0 - math.Max(0, math.Min(100, *used))))
		s := fmt.Sprintf("%s: %d%% left", label, rem)
		if resets != nil && *resets > 0 {
			s += " (resets " + time.Unix(*resets, 0).Local().Format("Jan 02 15:04") + ")"
		}
		return s
	}
	if payload.RateLimits != nil && len(payload.RateLimits.Groups) > 0 {
		for _, g := range payload.RateLimits.Groups {
			parts := []string{}
			if g.Primary != nil {
				parts = append(parts, formatWin("5h", g.Primary.UsedPercent, g.Primary.ResetsAt))
			}
			if g.Secondary != nil {
				parts = append(parts, formatWin("Weekly", g.Secondary.UsedPercent, g.Secondary.ResetsAt))
			}
			if len(parts) > 0 {
				lines = append(lines, cliSafeText(g.Name)+": "+strings.Join(parts, " · "))
			}
		}
	} else if payload.RateLimits != nil && (payload.RateLimits.Primary != nil || payload.RateLimits.Secondary != nil) {
		parts := []string{}
		if payload.RateLimits.Primary != nil {
			parts = append(parts, formatWin("5h", payload.RateLimits.Primary.UsedPercent, payload.RateLimits.Primary.ResetsAt))
		}
		if payload.RateLimits.Secondary != nil {
			parts = append(parts, formatWin("Weekly", payload.RateLimits.Secondary.UsedPercent, payload.RateLimits.Secondary.ResetsAt))
		}
		label := strings.TrimSpace(payload.RateLimits.LimitName)
		if label == "" {
			label = "Quota"
		}
		if plan := strings.TrimSpace(payload.RateLimits.PlanType); plan != "" {
			label += " (" + plan + ")"
		}
		lines = append(lines, cliSafeText(label)+": "+strings.Join(parts, " · "))
	}
	if payload.RateLimits != nil && payload.RateLimits.Credits != nil {
		lines = append(lines, fmt.Sprintf("AI credits: %.0f remaining", payload.RateLimits.Credits.Remaining))
	}
	return lines
}

func formatCLISkills(raw json.RawMessage) []string {
	var payload struct {
		Available bool `json:"available"`
		Commands  []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Kind        string `json:"kind"`
		} `json:"commands"`
	}
	if json.Unmarshal(raw, &payload) != nil || !payload.Available {
		return []string{"Skills and commands are not available for this chat."}
	}
	if len(payload.Commands) == 0 {
		return []string{"No skills or commands offered."}
	}
	var skills, cmds []string
	for _, c := range payload.Commands {
		if c.Kind == "skill" {
			skills = append(skills, "/"+cliSafeText(c.Name))
		} else {
			cmds = append(cmds, "/"+cliSafeText(c.Name))
		}
	}
	var lines []string
	if len(cmds) > 0 {
		lines = append(lines, fmt.Sprintf("Commands (%d): %s", len(cmds), strings.Join(cmds, " ")))
	}
	if len(skills) > 0 {
		lines = append(lines, fmt.Sprintf("Skills (%d): %s", len(skills), strings.Join(skills, " ")))
	}
	return lines
}

func formatCLIModeOptions(raw json.RawMessage, updated bool) []string {
	var payload struct {
		Options []struct {
			ID           string `json:"id"`
			CurrentValue string `json:"current_value"`
			Values       []struct {
				Value string `json:"value"`
				Name  string `json:"name"`
			} `json:"values"`
		} `json:"options"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return []string{"Mode options unavailable."}
	}
	for _, opt := range payload.Options {
		if opt.ID != "mode" {
			continue
		}
		vals := make([]string, 0, len(opt.Values))
		for _, v := range opt.Values {
			vals = append(vals, v.Value)
		}
		prefix := "Mode: "
		if updated {
			prefix = "Mode updated: "
		}
		if len(vals) > 0 {
			return []string{prefix + cliSafeText(opt.CurrentValue) + " (available: " + cliSafeText(strings.Join(vals, ", ")) + ")"}
		}
		return []string{prefix + cliSafeText(opt.CurrentValue)}
	}
	return []string{"Mode option not advertised."}
}
