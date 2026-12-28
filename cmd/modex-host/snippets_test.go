package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/clientconfig"
)

func TestSnippetsDecodeDrainAndHandlers(t *testing.T) {
	for _, raw := range []string{
		`{"id":1,"method":"snippets/list","params":{}}`,
		`{"id":2,"method":"snippets/upsert","params":{"name":"review","body":"Check diff"}}`,
		`{"id":3,"method":"snippets/delete","params":{"name":"review"}}`,
	} {
		if _, err := bridge.DecodeCommand([]byte(raw)); err != nil {
			t.Fatalf("DecodeCommand(%s): %v", raw, err)
		}
	}
	for _, m := range []string{"snippets/list", "snippets/upsert", "snippets/delete"} {
		if !bridge.IsSnippetsMethod(m) {
			t.Fatalf("expected IsSnippetsMethod(%q) = true", m)
		}
	}
	if bridge.IsSnippetsMethod("extensions/list") {
		t.Fatal("expected IsSnippetsMethod(extensions/list) = false")
	}

	// Drain admission: snippets/list stays admitted while draining; upsert/delete are tracked & blocked.
	if tracksAdmitMethod("snippets/list") || isBlockedWhileDraining("snippets/list", nil) {
		t.Fatal("expected snippets/list to remain read-only during drain")
	}
	for _, m := range []string{"snippets/upsert", "snippets/delete"} {
		if !tracksAdmitMethod(m) || !isBlockedWhileDraining(m, nil) {
			t.Fatalf("expected %s tracked and blocked while draining", m)
		}
	}
	dc := newDrainController(15*time.Millisecond, func() (int, []string) { return 0, nil }, nil)
	defer dc.Close()
	dc.SetDraining(true)
	if rel, err := dc.Admit("snippets/list", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("expected snippets/list admitted while draining: %v", err)
	} else {
		rel()
	}
	for _, m := range []string{"snippets/upsert", "snippets/delete"} {
		if _, err := dc.Admit(m, json.RawMessage(`{"name":"review","body":"x"}`)); err == nil || !strings.Contains(err.Error(), "host_draining") {
			t.Fatalf("expected %s blocked while draining, got %v", m, err)
		}
	}

	configDir := t.TempDir()
	deps := snippetsDeps{ConfigDir: configDir}

	// Empty list returns version + non-nil empty slice (accepting empty and {} params).
	for _, params := range []json.RawMessage{nil, json.RawMessage(`{}`)} {
		listedAny, err := handleSnippetsCommand(bridge.Command{Method: "snippets/list", Params: params}, deps)
		if err != nil {
			t.Fatalf("snippets/list(%s): %v", params, err)
		}
		listed := listedAny.(map[string]any)
		if listed["version"] != 1 {
			t.Fatalf("expected version 1, got %+v", listed)
		}
		snips, ok := listed["snippets"].([]clientconfig.Snippet)
		if !ok || snips == nil || len(snips) != 0 {
			t.Fatalf("expected non-nil empty snippet slice, got %#v", listed["snippets"])
		}
	}

	// Strict JSON rejection.
	badCmds := []bridge.Command{
		{Method: "snippets/list", Params: json.RawMessage(`{"unknown":true}`)},
		{Method: "snippets/upsert", Params: json.RawMessage(`{"name":"a","body":"b","extra":1}`)},
		{Method: "snippets/upsert", Params: json.RawMessage(`["not","object"]`)},
		{Method: "snippets/upsert", Params: json.RawMessage(`{"name":"a","body":"b"} {}`)},
		{Method: "snippets/upsert", Params: json.RawMessage(`{"name":"bad name","body":"b"}`)},
		{Method: "snippets/upsert", Params: json.RawMessage(`{"name":"empty","body":"   "}`)},
		{Method: "snippets/delete", Params: json.RawMessage(`{"name":"a","extra":1}`)},
		{Method: "snippets/delete", Params: json.RawMessage(`{}`)},
	}
	for _, cmd := range badCmds {
		if _, err := handleSnippetsCommand(cmd, deps); err == nil {
			t.Fatalf("expected error for %s params=%s", cmd.Method, cmd.Params)
		}
	}

	// Upsert + update + list persistence + delete round-trip.
	upAny, err := handleSnippetsCommand(bridge.Command{
		Method: "snippets/upsert",
		Params: json.RawMessage(`{"name":"/Review-PR","title":"Review PR","description":"Inspect diff","body":"Review {{input}}","tags":["Code","Review"]}`),
	}, deps)
	if err != nil {
		t.Fatalf("snippets/upsert failed: %v", err)
	}
	upMap := upAny.(map[string]any)
	saved := upMap["snippet"].(clientconfig.Snippet)
	if saved.Name != "review-pr" || saved.Title != "Review PR" || saved.UpdatedAt == "" {
		t.Fatalf("unexpected saved snippet: %+v", saved)
	}
	afterUp := upMap["snippets"].([]clientconfig.Snippet)
	if len(afterUp) != 1 || afterUp[0].Name != "review-pr" {
		t.Fatalf("unexpected snippets after upsert: %+v", afterUp)
	}

	// Confirm default config dir fallback honors MODEX_CONFIG_DIR when ConfigDir is empty.
	t.Setenv("MODEX_CONFIG_DIR", configDir)
	reloadedAny, err := handleSnippetsCommand(bridge.Command{
		Method: "snippets/list",
		Params: json.RawMessage(`{}`),
	}, snippetsDeps{})
	if err != nil {
		t.Fatalf("snippets/list via MODEX_CONFIG_DIR failed: %v", err)
	}
	reloaded := reloadedAny.(map[string]any)["snippets"].([]clientconfig.Snippet)
	if len(reloaded) != 1 || reloaded[0].Body != "Review {{input}}" {
		t.Fatalf("expected persisted snippet across default store lookup, got %+v", reloaded)
	}

	// Delete missing returns deleted=false and preserves existing entries.
	missAny, err := handleSnippetsCommand(bridge.Command{
		Method: "snippets/delete",
		Params: json.RawMessage(`{"name":"does-not-exist"}`),
	}, deps)
	if err != nil {
		t.Fatalf("snippets/delete missing failed: %v", err)
	}
	if missAny.(map[string]any)["deleted"] != false {
		t.Fatalf("expected deleted=false, got %+v", missAny)
	}

	// Delete existing returns deleted=true and non-nil empty slice.
	delAny, err := handleSnippetsCommand(bridge.Command{
		Method: "snippets/delete",
		Params: json.RawMessage(`{"name":"review-pr"}`),
	}, deps)
	if err != nil {
		t.Fatalf("snippets/delete existing failed: %v", err)
	}
	delMap := delAny.(map[string]any)
	if delMap["deleted"] != true {
		t.Fatalf("expected deleted=true, got %+v", delMap)
	}
	rem, ok := delMap["snippets"].([]clientconfig.Snippet)
	if !ok || rem == nil || len(rem) != 0 {
		t.Fatalf("expected non-nil empty snippets slice after delete, got %#v", delMap["snippets"])
	}

	// snippets/list fails closed when config directory cannot be resolved.
	t.Setenv("MODEX_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("AppData", "")
	t.Setenv("APPDATA", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")
	if _, err := handleSnippetsCommand(bridge.Command{
		Method: "snippets/list",
		Params: json.RawMessage(`{}`),
	}, snippetsDeps{}); err == nil || !strings.Contains(err.Error(), "config directory is unavailable") {
		t.Fatalf("expected snippets/list to fail closed when config dir is unavailable, got %v", err)
	}
}
