package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/supervisor"
)

func TestNextStreamSliceUnicodeAndConvergence(t *testing.T) {
	// Vietnamese decomposed combining acute + ZWJ family emoji must never tear mid-cluster.
	sample := "ab e\u0301 \U0001F468\u200D\U0001F469\u200D\U0001F467\uFE0F tail words here"
	var rebuilt strings.Builder
	rem := sample
	steps := 0
	for rem != "" && steps < 50 {
		chunk, rest := nextStreamSlice(rem, streamPaceInterval)
		if chunk == "" {
			t.Fatalf("empty chunk at step %d with rem=%q", steps, rem)
		}
		if rest != "" {
			rFirst, _ := utf8.DecodeRuneInString(rest)
			if unicode.Is(unicode.Mn, rFirst) || unicode.Is(unicode.Mc, rFirst) || unicode.Is(unicode.Me, rFirst) || rFirst == '\u200D' || rFirst == '\uFE0F' {
				t.Fatalf("split left orphan mark/joiner at rest head: chunk=%q rest=%q", chunk, rest)
			}
			if strings.HasSuffix(chunk, "\u200D") {
				t.Fatalf("split left trailing ZWJ on chunk: chunk=%q rest=%q", chunk, rest)
			}
		}
		rebuilt.WriteString(chunk)
		rem = rest
		steps++
	}
	if rebuilt.String() != sample {
		t.Fatalf("rebuilt mismatch:\ngot:  %q\nwant: %q", rebuilt.String(), sample)
	}

	// Large 12KB burst converges cleanly across multiple frames without dumping all at once.
	burst := strings.Repeat("token ", 2000)
	rem = burst
	rebuilt.Reset()
	frames := 0
	for rem != "" && frames < 200 {
		chunk, rest := nextStreamSlice(rem, streamPaceInterval)
		if chunk == "" {
			t.Fatalf("zero progress at frame %d", frames)
		}
		rebuilt.WriteString(chunk)
		rem = rest
		frames++
	}
	if rem != "" || rebuilt.String() != burst {
		t.Fatalf("failed to converge on 12KB burst after %d frames", frames)
	}
	if frames < 10 {
		t.Fatalf("expected multi-frame reveal for 12KB burst, finished in %d frames", frames)
	}
}

func TestSplitTerminalMarkdownFencesAndUnbrokenLog(t *testing.T) {
	md := "# Title\n\nParagraph one.\n\n```go\nfunc a() {}\n\nfunc b() {}\n```\n\nActive tail"
	sp, tail := splitTerminalMarkdown(md)
	wantPrefix := "# Title\n\nParagraph one.\n\n```go\nfunc a() {}\n\nfunc b() {}\n```"
	if sp != wantPrefix || tail != "Active tail" {
		t.Fatalf("unexpected fence-preserving split:\nsp=%q\ntail=%q", sp, tail)
	}

	// 4-space indented fence inside a list must NOT split at internal blank lines.
	indentedFence := "- list item\n\n    ```go\n    x := 1\n\n    y := 2\n    ```\n\nAfter list"
	spInd, tailInd := splitTerminalMarkdown(indentedFence)
	if spInd != "- list item\n\n    ```go\n    x := 1\n\n    y := 2\n    ```" || tailInd != "After list" {
		t.Fatalf("unexpected indented fence split:\nsp=%q\ntail=%q", spInd, tailInd)
	}

	tilde := "~~~sh\necho 1\n\necho 2\n~~~\n\nTail"
	spT, tailT := splitTerminalMarkdown(tilde)
	if spT != "~~~sh\necho 1\n\necho 2\n~~~" || tailT != "Tail" {
		t.Fatalf("unexpected tilde fence split: sp=%q tail=%q", spT, tailT)
	}

	var cargoLines []string
	for i := 1; i <= 260; i++ {
		cargoLines = append(cargoLines, "   Compiling example_crate v0.1.0")
	}
	cargo := strings.Join(cargoLines, "\n")
	spC, tailC := splitTerminalMarkdown(cargo)
	if spC == "" || len(tailC) > streamUnbrokenThreshold {
		t.Fatalf("expected unbroken Cargo log split with bounded tail <= %d, got sp=%d tail=%d", streamUnbrokenThreshold, len(spC), len(tailC))
	}
	if spC+"\n"+tailC != cargo {
		t.Fatalf("expected lossless unbroken log split")
	}
}

func TestTUIStreamingPacerBurstTicksFlushesAndCacheReuse(t *testing.T) {
	var clipBuf bytes.Buffer
	m := newReadyTestModel(t, "cx:stream", &clipBuf)
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 1, Event: "turn/started", Params: json.RawMessage(`{"threadId":"cx:stream","turn":{"id":"t1"}}`)}})

	// 1. Small delta <= 40 runes renders immediately with zero buffering delay.
	if cmd := m.handleHubEvent(supervisor.HubEvent{
		Seq:    2,
		Event:  "item/agentMessage/delta",
		Params: json.RawMessage(`{"threadId":"cx:stream","itemId":"a0","delta":"Intro block.\n\n"}`),
	}); cmd != nil {
		t.Fatalf("expected immediate append without timer cmd for small delta")
	}
	if got := m.messages[len(m.messages)-1].Text; got != "Intro block.\n\n" {
		t.Fatalf("unexpected small delta text: %q", got)
	}

	// 2. Large burst reveals an opening slice immediately and schedules streamPaceTickMsg.
	burstTail := strings.Repeat("smooth streaming segment ", 60) // ~1,500 chars
	cmd := m.handleHubEvent(supervisor.HubEvent{
		Seq:    3,
		Event:  "item/agentMessage/delta",
		Params: json.RawMessage(`{"threadId":"cx:stream","itemId":"a0","delta":` + string(mustJSON(t, burstTail)) + `}`),
	})
	if cmd == nil {
		t.Fatalf("expected scheduled pace tick cmd on large burst")
	}
	fullWant := "Intro block.\n\n" + burstTail
	firstVisible := m.messages[len(m.messages)-1].Text
	if len(firstVisible) <= len("Intro block.\n\n") || len(firstVisible) >= len(fullWant) {
		t.Fatalf("expected partial opening slice (got len %d vs full %d)", len(firstVisible), len(fullWant))
	}

	// 3. Drive several deterministic streamPaceTickMsg steps and verify incremental prefix cache hits.
	m.View()
	prevPrefixPtr := &m.txCache.entries[0].mdStableLines[0]
	prevLen := len(firstVisible)
	tickAt := time.Now()
	staleGen := m.streamPaceGen - 1
	for i := 0; i < 4; i++ {
		tickAt = tickAt.Add(streamPaceInterval)
		_, nextCmd := m.Update(streamPaceTickMsg{gen: m.streamPaceGen, at: tickAt})
		if nextCmd == nil {
			t.Fatalf("expected continuing streamPaceTickMsg at step %d", i)
		}
		curLen := len(m.messages[len(m.messages)-1].Text)
		if curLen <= prevLen {
			t.Fatalf("expected reveal progress at step %d: %d -> %d", i, prevLen, curLen)
		}
		prevLen = curLen
		m.View()
		if len(m.txCache.entries[0].mdStableLines) == 0 || &m.txCache.entries[0].mdStableLines[0] != prevPrefixPtr {
			t.Fatalf("expected stable prefix lines slice reused across streaming tail ticks")
		}
	}

	// Stale generation tick must be ignored cleanly without advancing or spawning duplicate loop.
	beforeStaleLen := len(m.messages[len(m.messages)-1].Text)
	if _, staleCmd := m.Update(streamPaceTickMsg{gen: staleGen, at: tickAt.Add(streamPaceInterval)}); staleCmd != nil {
		t.Fatalf("expected stale generation tick to return nil cmd")
	}
	if len(m.messages[len(m.messages)-1].Text) != beforeStaleLen {
		t.Fatalf("expected stale generation tick to leave revealed text unchanged")
	}

	// 4. Copy action flushes queued remainder synchronously so clipboard receives 100% text.
	m.copyLastAssistantReply()
	if m.messages[len(m.messages)-1].Text != fullWant {
		t.Fatalf("expected copyLastAssistantReply to flush full text: got len %d want %d", len(m.messages[len(m.messages)-1].Text), len(fullWant))
	}
	if m.streamPaceOn || m.streamPending != "" {
		t.Fatalf("expected pacer drained after flush")
	}
	if clipBuf.Len() == 0 {
		t.Fatalf("expected OSC 52 output written to clipboard")
	}

	// 5. appendSystemMsg flushes pending text before appending notice so the reply never splits into 2 assistant bubbles.
	sysBurst := strings.Repeat("pre-notice text ", 40)
	genBeforeFlush := m.streamPaceGen
	_ = m.handleHubEvent(supervisor.HubEvent{
		Seq:    4,
		Event:  "item/agentMessage/delta",
		Params: json.RawMessage(`{"threadId":"cx:stream","itemId":"a0","delta":` + string(mustJSON(t, sysBurst)) + `}`),
	})
	if m.streamPending == "" {
		t.Fatalf("expected pending buffer before appendSystemMsg")
	}
	m.appendSystemMsg("Notice during stream", false)
	if m.streamPending != "" || m.streamPaceOn || m.streamPaceGen == genBeforeFlush {
		t.Fatalf("expected appendSystemMsg to flush and bump streamPaceGen")
	}
	if len(m.messages) != 2 || m.messages[0].Role != "assistant" || m.messages[0].Text != fullWant+sysBurst || m.messages[1].Role != "system" {
		t.Fatalf("unexpected message structure after appendSystemMsg flush: %+v", m.messages)
	}

	// 6. Queue another burst and verify turn/completed flushes remaining buffer.
	more := strings.Repeat("more text ", 100)
	_ = m.handleHubEvent(supervisor.HubEvent{
		Seq:    5,
		Event:  "item/agentMessage/delta",
		Params: json.RawMessage(`{"threadId":"cx:stream","itemId":"a-more","delta":` + string(mustJSON(t, more)) + `}`),
	})
	if m.streamPending == "" {
		t.Fatalf("expected queued remainder before turn/completed")
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 6, Event: "turn/completed", Params: json.RawMessage(`{"threadId":"cx:stream","turn":{"id":"t1","status":"completed"}}`)}})
	if m.messages[len(m.messages)-1].Text != more || m.streamPending != "" || m.streamPaceOn {
		t.Fatalf("expected turn/completed to flush 100%% of pending stream")
	}

	// 7. item/completed reconciles cleanly after buffered burst.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 7, Event: "turn/started", Params: json.RawMessage(`{"threadId":"cx:stream","turn":{"id":"t2"}}`)}})
	secondBurst := strings.Repeat("second reply ", 80)
	_ = m.handleHubEvent(supervisor.HubEvent{
		Seq:    8,
		Event:  "item/agentMessage/delta",
		Params: json.RawMessage(`{"threadId":"cx:stream","itemId":"a1","delta":` + string(mustJSON(t, secondBurst)) + `}`),
	})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 9, Event: "item/completed", Params: json.RawMessage(`{"threadId":"cx:stream","item":{"id":"a1","type":"agentMessage","text":` + string(mustJSON(t, secondBurst)) + `}}`)}})
	if m.messages[len(m.messages)-1].Text != secondBurst || m.streamPending != "" {
		t.Fatalf("expected item/completed flush without duplicate text: got len %d want %d", len(m.messages[len(m.messages)-1].Text), len(secondBurst))
	}

	// 8. Switching session / resetting home drops any pending buffer & invalidates old generation ticks cleanly.
	_ = m.handleHubEvent(supervisor.HubEvent{
		Seq:    10,
		Event:  "item/agentMessage/delta",
		Params: json.RawMessage(`{"threadId":"cx:stream","itemId":"a1","delta":` + string(mustJSON(t, strings.Repeat("leak ", 80))) + `}`),
	})
	if m.streamPending == "" {
		t.Fatalf("expected pending buffer before thread switch")
	}
	abandonedGen := m.streamPaceGen
	m.applyOpenedThread(threadOpenedMsg{threadID: "cx:other", agent: "codex", workspace: "/work"})
	if m.streamPending != "" || m.streamPaceOn || m.streamPendingItemID != "" {
		t.Fatalf("expected applyOpenedThread to clear pending pacer state")
	}
	m.Update(streamPaceTickMsg{gen: abandonedGen, at: tickAt.Add(time.Second)})
	if len(m.messages) != 0 {
		t.Fatalf("stale streamPaceTickMsg leaked text into newly opened thread: %+v", m.messages)
	}

	_ = m.enqueueAssistantDelta("x", strings.Repeat("reset ", 80))
	m.resetToHome()
	if m.streamPending != "" || m.streamPaceOn {
		t.Fatalf("expected resetToHome to clear pacer state")
	}
}

func newReadyTestModel(t *testing.T, threadID string, clipOut *bytes.Buffer) *Model {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	fake := newFakeHubTransport("inst-pace")
	t.Cleanup(func() { _ = fake.Close() })
	m := NewModel(ctx, Options{
		Workspace:    "/work",
		AgentID:      "codex",
		ThreadID:     threadID,
		ClipboardOut: clipOut,
	})
	m.hub = fake
	m.connected = true
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}
	m.applyOpenedThread(threadOpenedMsg{threadID: threadID, agent: "codex", workspace: "/work"})
	return m
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return b
}
