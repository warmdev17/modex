package clientconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSnippetValidationNormalizationAndExpansion(t *testing.T) {
	for _, bad := range []string{"", "/", "Bad Space", "-leading", ".dot", strings.Repeat("a", 65), "slash/sub"} {
		if _, err := NormalizeSnippetName(bad); err == nil {
			t.Fatalf("expected invalid snippet name error for %q", bad)
		}
	}
	name, err := NormalizeSnippetName(" /Review_PR-1.0 ")
	if err != nil || name != "review_pr-1.0" {
		t.Fatalf("NormalizeSnippetName unexpected result: %q err=%v", name, err)
	}

	if _, err := NormalizeSnippet(Snippet{Name: "empty", Body: "  \n\t "}); err == nil {
		t.Fatal("expected error for whitespace-only snippet body")
	}
	if _, err := NormalizeSnippet(Snippet{Name: "huge", Body: strings.Repeat("x", MaxSnippetBodyBytes+1)}); err == nil {
		t.Fatal("expected error for oversized snippet body")
	}

	norm, err := NormalizeSnippet(Snippet{
		Name:        "/Audit-Auth",
		Title:       "Security\nReview\x00",
		Description: "Line1\r\nLine2",
		Body:        "Check auth\r\nflow\x00 carefully",
		Tags:        []string{"Security", "security", "", "Go\nLang"},
	})
	if err != nil {
		t.Fatalf("NormalizeSnippet failed: %v", err)
	}
	if norm.Name != "audit-auth" || norm.Title != "Security Review" || norm.Description != "Line1  Line2" {
		t.Fatalf("unexpected normalized metadata: %+v", norm)
	}
	if norm.Body != "Check auth\nflow carefully" {
		t.Fatalf("unexpected normalized body: %q", norm.Body)
	}
	if len(norm.Tags) != 2 || norm.Tags[0] != "security" || norm.Tags[1] != "go lang" {
		t.Fatalf("unexpected normalized tags: %v", norm.Tags)
	}

	if got := ExpandSnippet("Review {{input}} using {{args}}", "  diff HEAD~1  "); got != "Review diff HEAD~1 using diff HEAD~1" {
		t.Fatalf("ExpandSnippet placeholder mismatch: %q", got)
	}
	if got := ExpandSnippet("Review changes", "focus tests"); got != "Review changes\n\nfocus tests" {
		t.Fatalf("ExpandSnippet append mismatch: %q", got)
	}
	if got := ExpandSnippet("Review changes", "   "); got != "Review changes" {
		t.Fatalf("ExpandSnippet empty arg mismatch: %q", got)
	}
}

func TestSnippetsStoreAtomicCRUDLimitsCorruptionAndReset(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	// Missing file returns empty non-nil slice.
	initial := store.LoadSnippets()
	if initial.Version != 1 || len(initial.Snippets) != 0 || initial.Snippets == nil {
		t.Fatalf("expected initialized empty SnippetsFile, got %+v", initial)
	}

	// Corrupt JSON fails closed in strict/write operations while preserving file bytes.
	snipPath := filepath.Join(dir, SnippetsFileName)
	corruptBytes := []byte("{corrupt json")
	if err := os.WriteFile(snipPath, corruptBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if recovered := store.LoadSnippets(); recovered.Version != 1 || len(recovered.Snippets) != 0 {
		t.Fatalf("expected empty fallback on corrupt file via LoadSnippets, got %+v", recovered)
	}
	if _, err := store.LoadSnippetsStrict(); err == nil {
		t.Fatal("expected LoadSnippetsStrict to fail closed on corrupt JSON")
	}
	if _, _, err := store.UpsertSnippet(Snippet{Name: "alpha", Body: "should fail"}); err == nil {
		t.Fatal("expected UpsertSnippet to fail closed on corrupt JSON")
	}
	if _, _, err := store.DeleteSnippet("alpha"); err == nil {
		t.Fatal("expected DeleteSnippet to fail closed on corrupt JSON")
	}
	if got, err := os.ReadFile(snipPath); err != nil || string(got) != string(corruptBytes) {
		t.Fatalf("corrupt file was modified: got=%q err=%v", got, err)
	}

	// Oversized file (> 2 MiB) fails closed without modifying bytes.
	oversized := make([]byte, MaxSnippetsFileBytes+16)
	for i := range oversized {
		oversized[i] = ' '
	}
	if err := os.WriteFile(snipPath, oversized, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadSnippetsStrict(); err == nil {
		t.Fatal("expected LoadSnippetsStrict to reject oversized snippets.json")
	}
	if _, _, err := store.UpsertSnippet(Snippet{Name: "alpha", Body: "should fail"}); err == nil {
		t.Fatal("expected UpsertSnippet to reject oversized snippets.json")
	}
	if _, _, err := store.DeleteSnippet("alpha"); err == nil {
		t.Fatal("expected DeleteSnippet to reject oversized snippets.json")
	}
	if fi, err := os.Stat(snipPath); err != nil || fi.Size() != int64(len(oversized)) {
		t.Fatalf("oversized file changed: size=%v err=%v", fi, err)
	}
	if err := os.Remove(snipPath); err != nil {
		t.Fatal(err)
	}

	// Upsert + update + sort order.
	savedB, _, err := store.UpsertSnippet(Snippet{Name: "zeta", Body: "Last alphabetically"})
	if err != nil || savedB.UpdatedAt == "" {
		t.Fatalf("UpsertSnippet zeta failed: %+v err=%v", savedB, err)
	}
	_, fileAfterA, err := store.UpsertSnippet(Snippet{Name: "alpha", Title: "Alpha", Body: "First alphabetically"})
	if err != nil {
		t.Fatalf("UpsertSnippet alpha failed: %v", err)
	}
	if len(fileAfterA.Snippets) != 2 || fileAfterA.Snippets[0].Name != "alpha" || fileAfterA.Snippets[1].Name != "zeta" {
		t.Fatalf("expected sorted snippets [alpha, zeta], got %+v", fileAfterA.Snippets)
	}

	// Reset("all") MUST preserve snippets.json!
	if _, err := store.SaveShared(DefaultSharedConfig()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reset("all"); err != nil {
		t.Fatalf("Reset(all) failed: %v", err)
	}
	afterReset := store.LoadSnippets()
	if len(afterReset.Snippets) != 2 {
		t.Fatalf("expected Reset(all) to preserve snippets.json, got %+v", afterReset)
	}

	// Delete non-existent returns deleted=false without error.
	if deleted, _, err := store.DeleteSnippet("missing"); err != nil || deleted {
		t.Fatalf("expected missing delete false,nil got %v,%v", deleted, err)
	}
	if deleted, afterDel, err := store.DeleteSnippet("/ALPHA"); err != nil || !deleted || len(afterDel.Snippets) != 1 || afterDel.Snippets[0].Name != "zeta" {
		t.Fatalf("expected alpha deletion leaving zeta, got deleted=%v err=%v list=%+v", deleted, err, afterDel)
	}

	// Enforce MaxSnippets limit for new snippets while still allowing updates to existing names.
	seed := make([]Snippet, MaxSnippets)
	for i := range seed {
		seed[i] = Snippet{Name: fmt.Sprintf("s-%03d", i), Body: "body"}
	}
	if _, err := store.SaveSnippets(SnippetsFile{Version: 1, Snippets: seed}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.UpsertSnippet(Snippet{Name: "overflow", Body: "too many"}); err == nil {
		t.Fatal("expected MaxSnippets limit error")
	}
	if _, _, err := store.UpsertSnippet(Snippet{Name: "s-000", Body: "updated at cap"}); err != nil {
		t.Fatalf("expected updating existing snippet at cap to succeed, got %v", err)
	}

	// Concurrent upserts across distinct Store instances pointing to the same dir remain atomic and valid.
	concDir := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			localStore := NewStore(concDir)
			_, _, uerr := localStore.UpsertSnippet(Snippet{
				Name: fmt.Sprintf("conc-%02d", idx),
				Body: fmt.Sprintf("body %d", idx),
			})
			if uerr != nil {
				t.Errorf("concurrent UpsertSnippet %d failed: %v", idx, uerr)
			}
		}(i)
	}
	wg.Wait()
	if final := NewStore(concDir).LoadSnippets(); len(final.Snippets) != 16 {
		t.Fatalf("expected all 16 concurrent snippets persisted, got %d", len(final.Snippets))
	}
}
