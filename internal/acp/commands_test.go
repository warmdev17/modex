package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func commandUpdate(c *Client, id, catalog string) {
	encodedID, _ := json.Marshal(id)
	c.handleUpdate(json.RawMessage(`{"sessionId":`+string(encodedID)+`,"update":{"sessionUpdate":"available_commands_update","availableCommands":`+catalog+`}}`), nil)
}

func TestCommandsReplaceAndIsolateSessionCatalog(t *testing.T) {
	c := &Client{sessions: map[string]*sessionState{"one": {loaded: true}, "two": {loaded: true}}}
	commandUpdate(c, "one", `[{"name":"plan","description":"Plan first"},{"name":"skill:review","description":"Review"}]`)
	got, ok := c.Commands("one")
	if !ok || len(got) != 2 || got[0].Name != "plan" {
		t.Fatalf("catalog: %#v %v", got, ok)
	}
	got[0].Name = "mutated"
	again, _ := c.Commands("one")
	if again[0].Name != "plan" {
		t.Fatal("snapshot aliases live state")
	}
	if _, ok = c.Commands("two"); ok {
		t.Fatal("catalog leaked between sessions")
	}
	commandUpdate(c, "foreign", `[{"name":"evil","description":"No"}]`)
	if _, ok = c.Commands("foreign"); ok {
		t.Fatal("unknown session adopted")
	}
	commandUpdate(c, "one", `[]`)
	if got, ok = c.Commands("one"); !ok || len(got) != 0 {
		t.Fatal("empty update was not authoritative")
	}
	c.closed = true
	if _, ok = c.Commands("one"); ok {
		t.Fatal("closed client exposed stale commands")
	}
}

func TestCommandsInvalidateMalformedAndOversizedCatalog(t *testing.T) {
	cases := []string{`null`, `{}`, `[{"name":"/plan","description":"x"}]`, `[{"name":"a b","description":"x"}]`, `[{"name":"a\u0000b","description":"x"}]`, `[{"name":"plan"}]`, `[{"name":"plan","description":"x"},{"name":"plan","description":"y"}]`, `[{"name":"plan","description":7}]`, `[{"name":"plan","description":"\u0000"}]`}
	for _, v := range []any{[]map[string]string{{"name": strings.Repeat("x", 129), "description": "x"}}, []map[string]string{{"name": "x", "description": strings.Repeat("界", 1366)}}, make([]any, 513)} {
		b, _ := json.Marshal(v)
		cases = append(cases, string(b))
	}
	cases = append(cases, `[`+strings.Repeat(" ", 128*1024)+`]`)
	for i, raw := range cases {
		c := &Client{sessions: map[string]*sessionState{"one": {loaded: true}}}
		commandUpdate(c, "one", `[{"name":"plan","description":"x"}]`)
		commandUpdate(c, "one", raw)
		if got, ok := c.Commands("one"); ok || len(got) != 0 {
			t.Errorf("case%d retained unsafe/stale catalog", i)
		}
	}
}

func TestCommandsArriveBeforeNewSessionResponse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_COMMANDS=1"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := c.Commands(id)
	if !ok || len(got) != 1 || got[0].Name != "plan" {
		t.Fatalf("lost pre-response catalog: %#v %v", got, ok)
	}
	if _, ok := c.Commands("foreign"); ok {
		t.Fatal("foreign staged catalog adopted")
	}
}

func TestCommandsCreationStagingIsBoundedAndInvalidationReplaces(t *testing.T) {
	c := &Client{sessions: map[string]*sessionState{}, creating: 1}
	for i := 0; i < 32; i++ {
		commandUpdate(c, fmt.Sprintf("pending-%d", i), `[{"name":"plan","description":"Plan"}]`)
	}
	if len(c.stagedCommands) != 16 {
		t.Fatalf("staged count: %d", len(c.stagedCommands))
	}
	commandUpdate(c, "pending-0", `null`)
	if c.stagedCommands["pending-0"].available {
		t.Fatal("invalid pre-result update retained prior catalog")
	}
	c.creating = 0
	c.stagedCommands = nil
	commandUpdate(c, "outside", `[{"name":"plan","description":"Plan"}]`)
	if len(c.stagedCommands) != 0 {
		t.Fatal("unsolicited notification was staged")
	}
}

func TestRejectedNewSessionDiscardsStagedCommands(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_COMMANDS=reject"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = c.NewSession(ctx); err == nil {
		t.Fatal("expected native rejection")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.creating != 0 || len(c.stagedCommands) != 0 || len(c.sessions) != 0 {
		t.Fatal("failed creation retained catalog/identity")
	}
}
