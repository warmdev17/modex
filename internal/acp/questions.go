package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type QuestionOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}
type Question struct {
	ID         string           `json:"id"`
	Question   string           `json:"question"`
	Options    []QuestionOption `json:"options,omitempty"`
	OtherID    string           `json:"otherId,omitempty"`
	AllowOther *bool            `json:"allowOther,omitempty"`
}
type QuestionRequest struct {
	ID, SessionID, TurnID, ToolCallID, Message string
	Questions                                  []Question
}

// uniqueJSON rejects duplicate keys at every depth before ordinary unmarshalling.
func uniqueJSON(d *json.Decoder, depth int) error {
	if depth > 8 {
		return errors.New("too many nested fields")
	}
	t, err := d.Token()
	if err != nil {
		return err
	}
	switch t {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return e
			}
			s, ok := k.(string)
			if !ok || seen[s] {
				return errors.New("duplicate key")
			}
			seen[s] = true
			if e = uniqueJSON(d, depth+1); e != nil {
				return e
			}
		}
		_, err = d.Token()
		return err
	case json.Delim('['):
		for d.More() {
			if err = uniqueJSON(d, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	}
	return nil
}

// questionObject checks the exact wire field names. Plain struct decoding also
// accepts case aliases, which can override a conflicting schema constraint.
func questionObject(raw []byte, v any, names ...string) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return errors.New("expected an object")
	}
	for name, value := range fields {
		if !slices.Contains(names, name) || string(value) == "null" {
			return errors.New("unsupported field")
		}
	}
	return json.Unmarshal(raw, v)
}
func bounded(s string, n int) bool {
	return len(s) <= n && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}
func parseQuestions(raw json.RawMessage) ([]Question, error) {
	bad := func() ([]Question, error) { return nil, errors.New("unsupported question schema") }
	if len(raw) > 65536 || !utf8.Valid(raw) || uniqueJSON(json.NewDecoder(bytes.NewReader(raw)), 0) != nil {
		return bad()
	}
	var schema struct {
		Type       string          `json:"type"`
		Properties json.RawMessage `json:"properties"`
	}
	if questionObject(raw, &schema, "type", "properties") != nil || schema.Type != "object" {
		return bad()
	}
	var props map[string]json.RawMessage
	if json.Unmarshal(schema.Properties, &props) != nil || len(props) == 0 || len(props) > 16 {
		return bad()
	}
	// Preserve the wire order of properties for presentation.
	d := json.NewDecoder(bytes.NewReader(schema.Properties))
	if _, err := d.Token(); err != nil {
		return bad()
	}
	keys := make([]string, 0, len(props))
	for d.More() {
		tok, err := d.Token()
		if err != nil {
			return bad()
		}
		k, ok := tok.(string)
		if !ok {
			return bad()
		}
		keys = append(keys, k)
		var ignored json.RawMessage
		if d.Decode(&ignored) != nil {
			return bad()
		}
	}
	type property struct {
		Type        string            `json:"type"`
		Title       string            `json:"title"`
		Description string            `json:"description"`
		OneOf       []json.RawMessage `json:"oneOf"`
		Enum        []string          `json:"enum"`
	}
	parsed := map[string]property{}
	for _, k := range keys {
		var p property
		if !validID(k) || strings.TrimSpace(k) != k || questionObject(props[k], &p, "type", "title", "description", "oneOf", "enum") != nil || p.Type != "string" || !bounded(p.Title, 1024) || !bounded(p.Description, 1024) {
			return bad()
		}
		if (p.OneOf != nil && (p.Enum != nil || len(p.OneOf) == 0 || len(p.OneOf) > 16)) || (p.Enum != nil && (len(p.Enum) == 0 || len(p.Enum) > 16)) {
			return bad()
		}
		parsed[k] = p
	}
	qs := []Question{}
	for _, k := range keys {
		if strings.HasSuffix(k, "_other") {
			base := strings.TrimSuffix(k, "_other")
			p := parsed[k]
			if _, ok := parsed[base]; !ok || strings.HasSuffix(base, "_other") || len(p.OneOf) > 0 || len(p.Enum) > 0 {
				return bad()
			}
			continue
		}
		p := parsed[k]
		if strings.TrimSpace(p.Title) == "" {
			return bad()
		}
		q := Question{ID: k, Question: p.Title}
		values, labels := map[string]bool{}, map[string]bool{}
		addOption := func(value, label string) bool {
			visible := strings.Join(strings.Fields(label), " ")
			if strings.TrimSpace(value) == "" || !bounded(value, 4096) || visible == "" || !bounded(label, 256) ||
				strings.ContainsFunc(label, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) || values[value] || labels[visible] {
				return false
			}
			values[value], labels[visible] = true, true
			q.Options = append(q.Options, QuestionOption{Value: value, Label: label})
			return true
		}
		for _, rawOption := range p.OneOf {
			var option struct {
				Const string `json:"const"`
				Title string `json:"title"`
			}
			if questionObject(rawOption, &option, "const", "title") != nil || !addOption(option.Const, option.Title) {
				return bad()
			}
		}
		for _, v := range p.Enum {
			if !addOption(v, v) {
				return bad()
			}
		}
		if _, ok := parsed[k+"_other"]; ok {
			if len(q.Options) == 0 {
				return bad()
			}
			q.OtherID = k + "_other"
		} else if len(q.Options) > 0 {
			f := false
			q.AllowOther = &f
		}
		qs = append(qs, q)
	}
	if len(qs) == 0 || len(qs) > 8 {
		return bad()
	}
	return qs, nil
}

// QuestionAnswer is an ACP result validated against a particular question request.
type QuestionAnswer struct {
	requestID string
	result    json.RawMessage
}

func (q QuestionRequest) ParseAnswer(raw json.RawMessage) (QuestionAnswer, error) {
	if len(raw) <= 256<<10 && utf8.Valid(raw) && uniqueJSON(json.NewDecoder(bytes.NewReader(raw)), 0) == nil {
		var fields struct {
			Decision json.RawMessage `json:"decision"`
			Answers  json.RawMessage `json:"answers"`
		}
		if questionObject(raw, &fields, "decision", "answers") == nil {
			var decision string
			if fields.Answers == nil && json.Unmarshal(fields.Decision, &decision) == nil && decision == "cancel" {
				return QuestionAnswer{q.ID, json.RawMessage(`{"action":"cancel"}`)}, nil
			}
			if fields.Decision == nil {
				if content := q.parseAnswers(fields.Answers); content != nil {
					result, _ := json.Marshal(struct {
						Action  string            `json:"action"`
						Content map[string]string `json:"content"`
					}{"accept", content})
					return QuestionAnswer{q.ID, result}, nil
				}
			}
		}
	}
	return QuestionAnswer{}, errors.New("invalid Antigravity question response")
}

func (q QuestionRequest) parseAnswers(raw json.RawMessage) map[string]string {
	var answers map[string]json.RawMessage
	if json.Unmarshal(raw, &answers) != nil || len(answers) != len(q.Questions) {
		return nil
	}
	content := make(map[string]string, len(answers))
	for _, question := range q.Questions {
		key := question.ID
		entry, selected := answers[key]
		if other, hasOther := answers[question.OtherID]; question.OtherID != "" && hasOther {
			if selected {
				return nil
			}
			key, entry, selected = question.OtherID, other, true
		}
		var field struct {
			Answers []string `json:"answers"`
		}
		if !selected || questionObject(entry, &field, "answers") != nil || len(field.Answers) != 1 || strings.TrimSpace(field.Answers[0]) == "" || !bounded(field.Answers[0], 4096) {
			return nil
		}
		value := field.Answers[0]
		if key == question.ID && len(question.Options) > 0 && !slices.ContainsFunc(question.Options, func(option QuestionOption) bool { return option.Value == value }) {
			return nil
		}
		content[key] = value
	}
	return content
}

type pendingQuestion struct {
	nativeID json.RawMessage
	turn     *promptTurn
}

// nativeQuestionID normalizes JSON string escapes while distinguishing string and integer IDs.
func nativeQuestionID(raw json.RawMessage) string {
	if len(raw) == 0 || len(raw) > 6*256+2 {
		return ""
	}
	if raw[0] == '"' {
		var id string
		if json.Unmarshal(raw, &id) == nil && validID(id) {
			return "s:" + id
		}
		return ""
	}
	if id, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
		return "i:" + strconv.FormatInt(id, 10)
	}
	return ""
}

func (c *Client) QuestionPending(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.questions[id]
	return !c.closed && ok
}

// clearPendingQuestions requires c.mu. Stop preserves native ID reservations.
func (c *Client) clearPendingQuestions(turn *promptTurn) {
	for id, question := range c.questions {
		if question.turn == turn {
			delete(c.questions, id)
		}
	}
}

// clearTurnQuestions requires c.mu.
func (c *Client) clearTurnQuestions(turn *promptTurn) {
	c.clearPendingQuestions(turn)
	for id, request := range c.nativeRequests {
		if request.turn != turn {
			continue
		}
		if request.writing {
			// A different session could reuse the ID while this write is blocked.
			request.turn = nil
			c.nativeRequests[id] = request
		} else {
			delete(c.nativeRequests, id)
		}
	}
}

type nativeRequest struct {
	turn    *promptTurn
	writing bool
}

func (c *Client) reserveNativeRequest(nativeID json.RawMessage) bool {
	id := nativeQuestionID(nativeID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	if _, duplicate := c.nativeRequests[id]; id == "" || duplicate || len(c.nativeRequests) >= 1024 {
		// A reply to a colliding ID could settle a different server request.
		c.closed = true
		go func() {
			c.process.Close()
			c.Close()
		}()
		return false
	}
	c.nativeRequests[id] = nativeRequest{writing: true}
	return true
}

func (c *Client) bindNativeRequestLocked(id string, turn *promptTurn) {
	if _, ok := c.nativeRequests[id]; ok {
		c.nativeRequests[id] = nativeRequest{turn: turn}
	}
}

func (c *Client) beginNativeResponseLocked(id string) {
	if request, ok := c.nativeRequests[id]; ok {
		request.writing = true
		c.nativeRequests[id] = request
	}
}

func (c *Client) finishNativeResponse(nativeID json.RawMessage, err error) {
	id := nativeQuestionID(nativeID)
	c.mu.Lock()
	request, ok := c.nativeRequests[id]
	if ok {
		if err != nil {
			c.closed = true
		} else if request.turn == nil {
			delete(c.nativeRequests, id)
		} else {
			request.writing = false
			c.nativeRequests[id] = request
		}
	}
	c.mu.Unlock()
	if ok && err != nil {
		c.process.Close()
		c.Close()
	}
}

func (c *Client) rejectNativeRequest(nativeID json.RawMessage) {
	if c.closedForResponses() {
		return
	}
	c.finishNativeResponse(nativeID, c.process.Reject(nativeID))
}

func (c *Client) closedForResponses() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *Client) handleQuestion(nativeID, raw json.RawMessage, callback func(QuestionRequest) bool) {
	id := nativeQuestionID(nativeID)
	var input struct {
		SessionID       string          `json:"sessionId"`
		ToolCallID      string          `json:"toolCallId"`
		Mode            string          `json:"mode"`
		Message         string          `json:"message"`
		RequestedSchema json.RawMessage `json:"requestedSchema"`
	}
	var questions []Question
	if callback != nil && id != "" && len(raw) <= 72<<10 && utf8.Valid(raw) &&
		uniqueJSON(json.NewDecoder(bytes.NewReader(raw)), 0) == nil && questionObject(raw, &input, "sessionId", "toolCallId", "mode", "message", "requestedSchema") == nil &&
		input.Mode == "form" && validID(input.SessionID) &&
		(input.ToolCallID == "" || validID(input.ToolCallID)) && strings.TrimSpace(input.Message) != "" && bounded(input.Message, 1024) {
		questions, _ = parseQuestions(input.RequestedSchema)
	}
	c.mu.Lock()
	session := c.sessions[input.SessionID]
	if c.closed || len(questions) == 0 || session == nil || !session.loaded || session.turn == nil || session.turn.stopRequested || len(c.questions) >= 128 {
		c.mu.Unlock()
		c.queueReply(func() { c.rejectNativeRequest(nativeID) })
		return
	}
	turn := session.turn
	c.nextQuestion++
	request := QuestionRequest{
		ID: strconv.FormatUint(c.nextQuestion, 10), SessionID: input.SessionID, TurnID: turn.id,
		ToolCallID: input.ToolCallID, Message: input.Message, Questions: questions,
	}
	c.questions[request.ID] = pendingQuestion{nativeID: nativeID, turn: turn}
	c.bindNativeRequestLocked(id, turn)
	c.mu.Unlock()

	c.queueReply(func() {
		if !c.QuestionPending(request.ID) || callback(request) {
			return
		}
		c.mu.Lock()
		_, pending := c.questions[request.ID]
		delete(c.questions, request.ID)
		if pending {
			c.beginNativeResponseLocked(id)
		}
		c.mu.Unlock()
		if pending {
			c.rejectNativeRequest(nativeID)
		}
	})
}

// ReplyQuestion consumes an active request before writing its one validated response.
func (c *Client) ReplyQuestion(ctx context.Context, requestID string, answer QuestionAnswer) error {
	c.questionWrites.Lock()
	defer c.questionWrites.Unlock()

	c.mu.Lock()
	pending, ok := c.questions[requestID]
	if c.closed || !ok || pending.turn.stopRequested || answer.requestID != requestID || len(answer.result) == 0 {
		c.mu.Unlock()
		return errors.New("Antigravity question is unavailable")
	}
	delete(c.questions, requestID)
	c.beginNativeResponseLocked(nativeQuestionID(pending.nativeID))
	c.mu.Unlock()
	stop := context.AfterFunc(ctx, c.process.Close)
	defer stop()
	err := c.process.Respond(ctx, pending.nativeID, answer.result)
	c.finishNativeResponse(pending.nativeID, err)
	if err != nil {
		return errors.New("Antigravity question delivery could not be confirmed")
	}
	return nil
}
