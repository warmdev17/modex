package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNativeQuestionSchemaPreservesChoiceAndOther(t *testing.T) {
	raw := json.RawMessage(`{"type":"object","properties":{"q1_other":{"type":"string","title":"Other"},"q1":{"type":"string","title":"Color","oneOf":[{"const":"1","title":"Amber"},{"const":"2","title":"Celadon"}]},"q2":{"type":"string","title":"Tree","enum":["Larch","Cedar"]}}}`)
	qs, err := parseQuestions(raw)
	if err != nil || len(qs) != 2 {
		t.Fatalf("questions=%+v error=%v", qs, err)
	}
	if qs[0].ID != "q1" || qs[0].OtherID != "q1_other" || qs[0].Options[0].Value != "1" || qs[0].Options[0].Label != "Amber" || qs[1].ID != "q2" {
		t.Fatalf("unexpected questions: %+v", qs)
	}
}

func TestNativeQuestionSchemaRejectsAmbiguityAndConstraints(t *testing.T) {
	for _, raw := range []string{
		`{"type":"object","properties":{"q1":{"type":"string","title":"A"},"q1":{"type":"string","title":"B"}}}`,
		`{"type":"object","properties":{"q1":{"type":"string","title":"A","pattern":"secret"}}}`,
		`{"type":"object","properties":{"q1_other":{"type":"string","title":"Other"}}}`,
		`{"type":"object","properties":{"q1":{"type":"string","title":"A","oneOf":[{"title":"Standard","const":"daily"},{"title":"Standard","const":"weekly"}]}}}`,
		`{"type":"object","properties":{"q1":{"type":"string","title":"A","oneOf":[]}}}`,
		`{"type":"object","properties":{"q1":{"type":"string","title":"A","enum":null}}}`,
		`{"type":"object","properties":{"q1":{"type":"string","title":"A","enum":["one"],"oneOf":[]}}}`,
		`{"type":"object","properties":{"q1":{"type":"integer","Type":"string","title":"A"}}}`,
		`{"type":"object","properties":{"q1":{"type":"string","title":"A","oneOf":[{"const":"daily","Title":"Standard"}]}}}`,
		`{"type":"object","properties":{"q1":{"type":"string","title":"` + strings.Repeat("x", 1025) + `"}}}`,
		`{"type":"object","properties":{"q1":{"type":"string","title":"A","enum":["` + strings.Repeat("x", 257) + `"]}}}`,
		`{"type":"object","properties":{"q1":{"type":"string","title":"A","enum":["a","b","c","d","e","f","g","h","i","j","k","l","m","n","o","p","q"]}}}`,
		strings.Repeat(" ", 65537) + `{"type":"object","properties":{"q1":{"type":"string","title":"A"}}}`,
	} {
		if _, err := parseQuestions(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestNativeQuestionTransport(t *testing.T) {
	for _, tc := range []struct {
		mode, result, upstream string
		handler                bool
	}{
		{"probe", "", "", false},
		{"runtime", "", "", true},
		{"question-selected", `{"answers":{"q1":{"answers":["1"]},"q2":{"answers":["seed"]}}}`, `{"action":"accept","content":{"q1":"1","q2":"seed"}}`, true},
		{"question-writein", `{"answers":{"q1_other":{"answers":["Amber"]},"q2":{"answers":["seed"]}}}`, `{"action":"accept","content":{"q1_other":"Amber","q2":"seed"}}`, true},
		{"question-cancel", `{"decision":"cancel"}`, `{"action":"cancel"}`, true},
		{"question-foreign", "", "", true},
		{"question-url", "", "", true},
		{"question-duplicate-label", "", "", true},
		{"question-stop", "", "", true},
		{"question-finish", "", "", true},
		{"question-duplicate", "", "", true},
		{"question-duplicate-unknown-method", "", "", true},
		{"question-uncertain", `{"decision":"cancel"}`, "", true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			requests := make(chan QuestionRequest, 4)
			var handler func(QuestionRequest) bool
			if tc.handler {
				handler = func(request QuestionRequest) bool { requests <- request; return true }
			}
			env := append(os.Environ(), "MODEX_ACP_QUESTION_FIXTURE="+tc.mode, "MODEX_ACP_QUESTION_UPSTREAM="+tc.upstream)
			c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPQuestionChild$"}, t.TempDir(), env, nil, nil, handler)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if tc.mode == "probe" || tc.mode == "runtime" {
				return
			}
			session, err := c.NewSession(ctx)
			if err != nil {
				t.Fatal(err)
			}
			finished := make(chan error, 1)
			go func() { _, e := c.Prompt(ctx, session, "turn", "fixture"); finished <- e }()
			if tc.result != "" || tc.mode == "question-stop" {
				var request QuestionRequest
				select {
				case request = <-requests:
				case <-ctx.Done():
					t.Fatal("missing question")
				}
				if request.ID == "" || request.SessionID != session || request.TurnID != "turn" || request.ToolCallID != "call-1" || len(request.Questions) != 2 {
					t.Fatalf("unexpected question: %+v", request)
				}
				if tc.mode == "question-stop" {
					if err := c.Cancel(ctx, session, "turn"); err != nil {
						t.Fatal(err)
					}
				} else {
					answer, err := request.ParseAnswer(json.RawMessage(tc.result))
					if err != nil {
						t.Fatal(err)
					}
					err = c.ReplyQuestion(ctx, request.ID, answer)
					if tc.mode == "question-uncertain" {
						if err == nil || err.Error() != "Antigravity question delivery could not be confirmed" {
							t.Fatalf("uncertain reply: %v", err)
						}
					} else if err != nil {
						t.Fatalf("reply: %v", err)
					}
				}
				answer, _ := request.ParseAnswer(json.RawMessage(`{"decision":"cancel"}`))
				if err := c.ReplyQuestion(ctx, request.ID, answer); err == nil {
					t.Fatal("duplicate or stopped request was delivered")
				}
			}
			err = <-finished
			if (err != nil) != (strings.HasPrefix(tc.mode, "question-duplicate") && tc.mode != "question-duplicate-label" || tc.mode == "question-uncertain") {
				t.Fatalf("prompt result: %v", err)
			}
			for len(requests) > 0 {
				p := <-requests
				if tc.mode == "question-finish" || tc.mode == "question-duplicate" || tc.mode == "question-duplicate-unknown-method" {
					if c.QuestionPending(p.ID) {
						t.Fatal("finished question remained pending")
					}
				} else {
					t.Fatalf("unexpected question: %+v", p)
				}
			}
		})
	}
}

const fixtureFormSchema = `{"type":"object","properties":{"q1":{"type":"string","title":"Color","oneOf":[{"title":"Amber","const":"1"},{"title":"Cedar","const":"2"}]},"q1_other":{"type":"string","title":"Other"},"q2":{"type":"string","title":"Name"}}}`

func TestACPQuestionChild(t *testing.T) {
	mode := os.Getenv("MODEX_ACP_QUESTION_FIXTURE")
	if mode == "" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	send := json.NewEncoder(os.Stdout)
	var promptID json.RawMessage
	questionID := json.RawMessage(`"quoted-1"`)
	if mode == "question-cancel" {
		questionID = json.RawMessage(`901`)
	}
	idleRejected := false
	uncertainPending := false
	question := func(id json.RawMessage, session, mode string) {
		schema := fixtureFormSchema
		if os.Getenv("MODEX_ACP_QUESTION_FIXTURE") == "question-duplicate-label" {
			schema = strings.Replace(schema, `"title":"Cedar"`, `"title":"Amber"`, 1)
		}
		_ = send.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": "elicitation/create", "params": map[string]any{
			"sessionId": session, "toolCallId": "call-1", "mode": mode, "message": "Choose", "requestedSchema": json.RawMessage(schema),
		}})
	}
	triggerUncertain := func() {
		_ = os.Stdin.Close()
		question(questionID, "fresh", "form")
		time.Sleep(30 * time.Second)
		os.Exit(9)
	}
	reply := func(id json.RawMessage, result string) {
		_ = send.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": json.RawMessage(result)})
	}
	for scanner.Scan() {
		var msg struct {
			ID, Result, Error json.RawMessage
			Method            string
			Params            struct {
				Caps json.RawMessage `json:"clientCapabilities"`
			}
		}
		if json.Unmarshal(scanner.Bytes(), &msg) != nil {
			os.Exit(2)
		}
		switch msg.Method {
		case "initialize":
			// Idle form is sent ahead of the initialize response.
			question(json.RawMessage(`"idle"`), "fresh", "form")
			want := `{"elicitation":{"form":{}}}`
			if mode == "probe" {
				want = `{}`
			}
			if string(msg.Params.Caps) != want {
				os.Exit(3)
			}
			reply(msg.ID, `{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.17"}}`)
		case "session/new":
			reply(msg.ID, `{"sessionId":"fresh"}`)
		case "session/prompt":
			promptID = msg.ID
			session, formMode := "fresh", "form"
			if mode == "question-foreign" {
				session = "foreign"
			}
			if mode == "question-url" {
				formMode = "url"
			}
			if mode == "question-uncertain" {
				// Wait for the async "idle" rejection before closing stdin so that
				// rejecting "idle" cannot hit EPIPE and tear down the client early.
				if idleRejected {
					triggerUncertain()
				}
				uncertainPending = true
				continue
			}
			question(questionID, session, formMode)
			if mode == "question-duplicate" {
				question(json.RawMessage(`"quoted-\u0031"`), "fresh", "form")
			}
			if mode == "question-duplicate-unknown-method" {
				_ = send.Encode(map[string]any{"jsonrpc": "2.0", "id": questionID, "method": "unsupported/method"})
			}
			if mode == "question-finish" {
				reply(promptID, `{"stopReason":"end_turn"}`)
			}
		case "session/cancel":
			question(json.RawMessage(`"after-stop"`), "fresh", "form")
			reply(promptID, `{"stopReason":"cancelled"}`)
		case "":
			if string(msg.ID) == `"idle"` || string(msg.ID) == `"after-stop"` {
				if len(msg.Error) == 0 {
					os.Exit(4)
				}
				if string(msg.ID) == `"idle"` {
					idleRejected = true
					if uncertainPending {
						triggerUncertain()
					}
				}
				continue
			}
			if string(msg.ID) != string(questionID) {
				os.Exit(5)
			}
			if mode == "question-duplicate-unknown-method" {
				reply(promptID, `{"stopReason":"end_turn"}`)
				continue
			}
			if mode == "question-foreign" || mode == "question-url" || mode == "question-duplicate-label" {
				if len(msg.Error) == 0 {
					os.Exit(6)
				}
			} else if string(msg.Result) != os.Getenv("MODEX_ACP_QUESTION_UPSTREAM") {
				os.Exit(7)
			}
			reply(promptID, `{"stopReason":"end_turn"}`)
		default:
			os.Exit(8)
		}
	}
	os.Exit(0)
}

func TestNativeQuestionAnswerRejectsAmbiguity(t *testing.T) {
	qs, err := parseQuestions(json.RawMessage(fixtureFormSchema))
	if err != nil {
		t.Fatal(err)
	}
	request := QuestionRequest{Questions: qs}
	for _, raw := range []string{
		`{"answers":{"q1":{"answers":["Amber"]},"q2":{"answers":["name"]}}}`,
		`{"answers":{"q1":{"answers":["1"]},"q1_other":{"answers":["1"]}}}`,
		`{"answers":{"q1":{"answers":["1","2"]},"q2":{"answers":["name"]}}}`,
		`{"answers":{"q1":{"answers":["1"]},"q2":{"answers":[" "]}}}`,
		`{"answers":{"q1":{"answers":["1"]},"q2":{"answers":["name"]},"extra":{"answers":["name"]}}}`,
		`{"answers":{"q1":{"answers":["1"]},"q2":{"answers":["name"]}},"decision":"cancel"}`,
		`{"answers":null,"decision":"cancel"}`,
		`{"decision":"cancel","decision":"cancel"}`,
		`{"Decision":"cancel"}`,
		`{"answers":{"q1":{"Answers":["1"]},"q2":{"answers":["name"]}}}`,
		`{"answers":{"q1":{"answers":["1"]},"q2":{"answers":["` + strings.Repeat("x", 4097) + `"]}}}`,
	} {
		if _, err := request.ParseAnswer(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted invalid answer: %.120s", raw)
		}
	}
}
