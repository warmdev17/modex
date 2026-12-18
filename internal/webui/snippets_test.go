package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestWebUISnippetsEndpointsAuthCRUDValidationAndDiskSync(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfgDir := t.TempDir()
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fakeHub := newFakeHubConn("inst-snip")
	defer fakeHub.Close()

	srv, err := NewServer(ctx, Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		ConfigDir:  cfgDir,
		AssetsDir:  t.TempDir(),
		Workspace:  t.TempDir(),
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return fakeHub, supervisor.Endpoint{Instance: "inst-snip"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	st := srv.Startup()
	client := &http.Client{}

	// 1. Auth required (401) across GET/POST/DELETE.
	resp, err := client.Get(st.URL + "/api/snippets")
	if err != nil {
		t.Fatalf("unauthed GET /api/snippets: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthed GET /api/snippets, got %d", resp.StatusCode)
	}
	rUnauthPost, err := client.Post(st.URL+"/api/snippets", "application/json", bytes.NewReader([]byte(`{"name":"a","body":"b"}`)))
	if err != nil {
		t.Fatalf("unauthed POST /api/snippets: %v", err)
	}
	rUnauthPost.Body.Close()
	if rUnauthPost.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthed POST /api/snippets, got %d", rUnauthPost.StatusCode)
	}
	reqUnauthDel, _ := http.NewRequest(http.MethodDelete, st.URL+"/api/snippets/a", nil)
	rUnauthDel, err := client.Do(reqUnauthDel)
	if err != nil {
		t.Fatalf("unauthed DELETE /api/snippets/a: %v", err)
	}
	rUnauthDel.Body.Close()
	if rUnauthDel.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthed DELETE /api/snippets/a, got %d", rUnauthDel.StatusCode)
	}

	authedReq := func(method, path string, body []byte) *http.Response {
		t.Helper()
		req, rerr := http.NewRequest(method, st.URL+path, bytes.NewReader(body))
		if rerr != nil {
			t.Fatalf("NewRequest: %v", rerr)
		}
		req.Header.Set("Authorization", "Bearer "+st.Token)
		if len(body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		out, derr := client.Do(req)
		if derr != nil {
			t.Fatalf("%s %s: %v", method, path, derr)
		}
		return out
	}

	// 2. Empty list initially.
	rGet0 := authedReq(http.MethodGet, "/api/snippets", nil)
	defer rGet0.Body.Close()
	if rGet0.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/snippets status=%d", rGet0.StatusCode)
	}
	var list0 struct {
		Version   int                    `json:"version"`
		Snippets  []clientconfig.Snippet `json:"snippets"`
		ConfigDir string                 `json:"config_dir"`
	}
	if err := json.NewDecoder(rGet0.Body).Decode(&list0); err != nil {
		t.Fatal(err)
	}
	if list0.Version != 1 || len(list0.Snippets) != 0 || list0.ConfigDir != cfgDir {
		t.Fatalf("unexpected initial list: %+v", list0)
	}

	// 3. Upsert + update round-trip & persistence on disk.
	rPost1 := authedReq(http.MethodPost, "/api/snippets", []byte(`{"name":"/Review_PR","title":"PR Review","description":"Check tests","body":"Review {{input}}","tags":["Code","code"]}`))
	defer rPost1.Body.Close()
	if rPost1.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/snippets status=%d", rPost1.StatusCode)
	}
	var postRes struct {
		Snippet  clientconfig.Snippet   `json:"snippet"`
		Snippets []clientconfig.Snippet `json:"snippets"`
	}
	if err := json.NewDecoder(rPost1.Body).Decode(&postRes); err != nil {
		t.Fatal(err)
	}
	if postRes.Snippet.Name != "review_pr" || len(postRes.Snippets) != 1 || postRes.Snippets[0].Body != "Review {{input}}" {
		t.Fatalf("unexpected POST response: %+v", postRes)
	}

	// Direct Store read (simulating TUI) sees Desktop-created snippet immediately.
	onDisk := clientconfig.NewStore(cfgDir).LoadSnippets()
	if len(onDisk.Snippets) != 1 || onDisk.Snippets[0].Name != "review_pr" {
		t.Fatalf("expected snippets.json synced on disk, got %+v", onDisk)
	}

	// Update existing snippet via second POST & verify 405 on unsupported method.
	rPost2 := authedReq(http.MethodPost, "/api/snippets", []byte(`{"name":"review_pr","title":"PR Audit v2","body":"Updated {{args}}"}`))
	rPost2.Body.Close()
	if rPost2.StatusCode != http.StatusOK {
		t.Fatalf("POST update /api/snippets status=%d", rPost2.StatusCode)
	}
	if updated := clientconfig.NewStore(cfgDir).LoadSnippets().Snippets; len(updated) != 1 || updated[0].Body != "Updated {{args}}" {
		t.Fatalf("expected updated body on disk, got %+v", updated)
	}
	rBadMethod := authedReq(http.MethodPut, "/api/snippets", nil)
	rBadMethod.Body.Close()
	if rBadMethod.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on PUT /api/snippets, got %d", rBadMethod.StatusCode)
	}

	// 4. Validation errors (400 empty/bad JSON/bad name, 413 oversized, 404 missing delete).
	rEmpty := authedReq(http.MethodPost, "/api/snippets", []byte(" "))
	rEmpty.Body.Close()
	if rEmpty.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty body, got %d", rEmpty.StatusCode)
	}
	rBadName := authedReq(http.MethodPost, "/api/snippets", []byte(`{"name":"bad name","body":"hi"}`))
	rBadName.Body.Close()
	if rBadName.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad name, got %d", rBadName.StatusCode)
	}
	rHuge := authedReq(http.MethodPost, "/api/snippets", []byte(`{"name":"big","body":"`+strings.Repeat("x", maxSnippetBodyBytes+100)+`"}`))
	rHuge.Body.Close()
	if rHuge.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on oversized body, got %d", rHuge.StatusCode)
	}
	rDelBad := authedReq(http.MethodDelete, "/api/snippets/bad%20name", nil)
	rDelBad.Body.Close()
	if rDelBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid delete name, got %d", rDelBad.StatusCode)
	}
	rDelMissing := authedReq(http.MethodDelete, "/api/snippets/nonexistent", nil)
	rDelMissing.Body.Close()
	if rDelMissing.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on missing snippet delete, got %d", rDelMissing.StatusCode)
	}

	// 5. Delete existing snippet & confirm disk update.
	rDelOK := authedReq(http.MethodDelete, "/api/snippets/review_pr", nil)
	defer rDelOK.Body.Close()
	if rDelOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on DELETE, got %d", rDelOK.StatusCode)
	}
	if afterDel := clientconfig.NewStore(cfgDir).LoadSnippets(); len(afterDel.Snippets) != 0 {
		t.Fatalf("expected snippets.json empty after delete, got %+v", afterDel)
	}
}
