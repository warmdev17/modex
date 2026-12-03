package preview

import "testing"

func TestMemoryRegistryLoopbackValidationAndLifecycle(t *testing.T) {
	reg := NewMemoryRegistry()
	for _, bad := range []string{
		"http://192.168.1.5:3000",
		"https://127.0.0.1:3000",
		"http://127.0.0.1:3000/admin",
		"http://127.0.0.1:3000//evil.example",
		"http://127.0.0.1:3000?",
		"http://127.0.0.1:3000#",
		"http://user:pass@127.0.0.1:3000",
	} {
		if err := reg.Register(Target{ID: "bad", Workspace: "/work", URL: bad}); err == nil {
			t.Fatalf("expected invalid URL %q rejected", bad)
		}
	}
	if err := reg.Register(Target{ID: "web1", Workspace: "/work", URL: "http://127.0.0.1:5173", Label: "Vite"}); err != nil {
		t.Fatalf("expected valid loopback target accepted, got %v", err)
	}
	got, ok := reg.Resolve("web1")
	if !ok || got.URL != "http://127.0.0.1:5173" {
		t.Fatalf("unexpected resolved target: ok=%v got=%+v", ok, got)
	}
	if list := reg.List("/work"); len(list) != 1 {
		t.Fatalf("expected 1 target for /work, got %d", len(list))
	}
	reg.Unregister("web1")
	if _, ok := reg.Resolve("web1"); ok {
		t.Fatalf("expected unregistered target removed")
	}
}
