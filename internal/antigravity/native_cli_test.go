package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
)

func TestNativeCLIReservesChatAndDisconnectRefreshesHistory(t *testing.T) {
	root, binary, state := stage3RouterFixture(t)
	router := New(context.Background(), binary, root, state)
	defer router.Close()
	value, _, err := router.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := value.(map[string]any)["thread"].(map[string]any)["id"].(string)
	descriptor, err := router.NativeCLI(context.Background(), root, id)
	if err != nil || descriptor["session_id"] != "native" {
		t.Fatalf("native descriptor: %v %v", descriptor, err)
	}
	if _, err := router.NativeCLI(context.Background(), root, id); err == nil {
		t.Fatal("duplicate native handoff accepted")
	}
	params, _ := json.Marshal(map[string]string{"thread_id": id, "workspace": root, "text": "should not run"})
	_, _, err = router.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: params}, nil)
	if err == nil || !strings.Contains(err.Error(), "native terminal") {
		t.Fatalf("concurrent ACP write: %v", err)
	}
	router.ReleaseNativeCLIs()
	params, _ = json.Marshal(map[string]string{"thread_id": id, "workspace": root})
	if _, _, err := router.Handle(context.Background(), bridge.Command{Method: "threads/resume", Params: params}, nil); err != nil {
		t.Fatalf("disconnect left stale session: %v", err)
	}
	if !router.chats[id].loaded {
		t.Fatal("history not reloaded after native exit")
	}
}

func TestNativeCLIInvalidatesModeBeforeHandoff(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, binary, state := stage3RouterFixture(t)
	r := New(context.Background(), binary, root, state)
	defer r.Close()
	created, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := created.(map[string]any)["thread"].(map[string]any)["id"].(string)
	p, _ := json.Marshal(map[string]string{"thread_id": id, "id": "mode", "value": "plan"})
	if _, _, err = r.Handle(context.Background(), bridge.Command{Method: "threads/options/set", Params: p}, nil); err != nil {
		t.Fatal(err)
	}
	descriptor, err := r.NativeCLI(context.Background(), root, id)
	if err != nil || descriptor["mode"] != "plan" {
		t.Fatalf("descriptor %v %v", descriptor, err)
	}
	data, err := os.ReadFile(filepath.Join(state, "antigravity-threads.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"mode":"plan"`) {
		t.Fatalf("mode still stored: %s", data)
	}
}

func TestNativeCLIRejectsUnrestorableStoredMode(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, binary, state := stage3RouterFixture(t)
	data := `[{"id":"agy:123","native_id":"native","workspace":` + quote(root) + `,"mode":"removed"}]`
	if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), binary, root, state)
	defer r.Close()
	if _, err := r.NativeCLI(context.Background(), root, "agy:123"); err == nil {
		t.Fatal("handoff allowed with unrestorable mode")
	}
}

func TestNativeCLIModeInvalidationSaveFailureDoesNotGrantLease(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, binary, state := stage3RouterFixture(t)
	r := New(context.Background(), binary, root, state)
	defer func() { r.Close() }()
	created, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := created.(map[string]any)["thread"].(map[string]any)["id"].(string)
	params, _ := json.Marshal(map[string]string{"thread_id": id, "id": "mode", "value": "plan"})
	if _, _, err = r.Handle(context.Background(), bridge.Command{Method: "threads/options/set", Params: params}, nil); err != nil {
		t.Fatal(err)
	}
	away := state + "-away"
	if err = os.Rename(state, away); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := os.Stat(away); err == nil {
			_ = os.Rename(away, state)
		}
	}()
	for i := 0; i < 2; i++ {
		descriptor, err := r.NativeCLI(context.Background(), root, id)
		if err == nil || descriptor != nil {
			t.Fatalf("handoff %d: %v %v", i, descriptor, err)
		}
		if r.chats[id].nativeTerminal || r.chats[id].Mode != "plan" {
			t.Fatal("failed save changed lease or stored preference")
		}
	}
	if err = os.Rename(away, state); err != nil {
		t.Fatal(err)
	}
	r.Close()
	r = New(context.Background(), binary, root, state)
	descriptor, err := r.NativeCLI(context.Background(), root, id)
	if err != nil || descriptor["mode"] != "plan" {
		t.Fatalf("retry after restart: %v %v", descriptor, err)
	}
	data, err := os.ReadFile(filepath.Join(state, "antigravity-threads.json"))
	if err != nil || strings.Contains(string(data), `"mode":"plan"`) {
		t.Fatalf("invalidation not durable: %s %v", data, err)
	}
}
