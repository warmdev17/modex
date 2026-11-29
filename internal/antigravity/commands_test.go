package antigravity

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
)

func TestNativeCommandsAreReadOnlyAndWorkspaceScoped(t *testing.T) {
	t.Setenv("MODEX_ROUTER_COMMANDS", "1")
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	call := func(method string, p map[string]any) (any, error) {
		b, _ := json.Marshal(p)
		v, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: b}, nil)
		if !handled {
			t.Fatalf("not handled: %s", method)
		}
		return v, err
	}
	v, err := call("threads/start", map[string]any{"agent": "antigravity"})
	if err != nil {
		t.Fatal(err)
	}
	id := v.(map[string]any)["thread"].(map[string]any)["id"].(string)
	v, err = call("threads/commands", map[string]any{"thread_id": id})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(v)
	var catalog struct {
		Thread    string                  `json:"thread_id"`
		Available bool                    `json:"available"`
		Commands  []struct{ Name string } `json:"commands"`
	}
	if json.Unmarshal(raw, &catalog) != nil || catalog.Thread != id || !catalog.Available || len(catalog.Commands) != 1 || catalog.Commands[0].Name != "plan" {
		t.Fatalf("catalog: %s", raw)
	}
	for _, params := range []map[string]any{{"thread_id": id, "workspace": t.TempDir()}, {"thread_id": id, "force_reload": true}} {
		if _, err := call("threads/commands", params); err == nil {
			t.Fatal("invalid scope/parameter accepted")
		}
	}
	r.mu.Lock()
	r.chats[id].nativeTerminal = true
	r.mu.Unlock()
	if _, err := call("threads/commands", map[string]any{"thread_id": id}); err == nil {
		t.Fatal("terminal lease ignored")
	}
}
