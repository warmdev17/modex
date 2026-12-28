package opencode

import (
	"encoding/json"
	"testing"
)

func TestSynthesizerStringBuilderStreamingParity(t *testing.T) {
	collector := &eventCollector{}
	synth := NewSynthesizer("/work", collector.emit)
	synth.StartTurn("ses_sb", "msg_u", "/work")

	synth.Handle("session.execution.started", json.RawMessage(`{"sessionID":"ses_sb"}`))
	synth.Handle("session.reasoning.started", json.RawMessage(`{"sessionID":"ses_sb","assistantMessageID":"msg_a","ordinal":0}`))
	for _, chunk := range []string{"Think ", "step ", "1."} {
		b, _ := json.Marshal(map[string]any{
			"sessionID":          "ses_sb",
			"assistantMessageID": "msg_a",
			"ordinal":            0,
			"delta":              chunk,
		})
		synth.Handle("session.reasoning.delta", b)
	}
	synth.Handle("session.reasoning.ended", json.RawMessage(`{"sessionID":"ses_sb","assistantMessageID":"msg_a","ordinal":0,"text":"Think step 1. Done"}`))

	synth.Handle("session.text.started", json.RawMessage(`{"sessionID":"ses_sb","assistantMessageID":"msg_a","ordinal":0}`))
	for _, chunk := range []string{"Hel", "lo, ", "wor", "ld!"} {
		b, _ := json.Marshal(map[string]any{
			"sessionID":          "ses_sb",
			"assistantMessageID": "msg_a",
			"delta":              chunk,
		})
		synth.Handle("session.text.delta", b)
	}
	synth.Handle("session.text.ended", json.RawMessage(`{"sessionID":"ses_sb","assistantMessageID":"msg_a","text":"Hello, world! Final."}`))
	synth.Handle("session.execution.succeeded", json.RawMessage(`{"sessionID":"ses_sb"}`))

	var reasoningDeltas, textDeltas, reasoningSummary, finalMsg string
	for _, ev := range collector.snapshot() {
		switch ev.method {
		case "item/reasoning/summaryTextDelta":
			var p struct {
				Delta string `json:"delta"`
			}
			_ = json.Unmarshal(ev.params, &p)
			reasoningDeltas += p.Delta
		case "item/agentMessage/delta":
			var p struct {
				Delta string `json:"delta"`
			}
			_ = json.Unmarshal(ev.params, &p)
			textDeltas += p.Delta
		case "item/completed":
			var p struct {
				Item struct {
					Type    string   `json:"type"`
					Text    string   `json:"text"`
					Summary []string `json:"summary"`
				} `json:"item"`
			}
			_ = json.Unmarshal(ev.params, &p)
			if p.Item.Type == "reasoning" && len(p.Item.Summary) == 1 {
				reasoningSummary = p.Item.Summary[0]
			}
			if p.Item.Type == "agentMessage" {
				finalMsg = p.Item.Text
			}
		}
	}
	if reasoningDeltas != "Think step 1. Done" || reasoningSummary != "Think step 1. Done" {
		t.Fatalf("unexpected reasoning: deltas=%q summary=%q", reasoningDeltas, reasoningSummary)
	}
	if textDeltas != "Hello, world! Final." || finalMsg != "Hello, world! Final." {
		t.Fatalf("unexpected text: deltas=%q final=%q", textDeltas, finalMsg)
	}
}
