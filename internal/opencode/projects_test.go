package opencode

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/warmdev/modex/internal/hoststate"
)

func TestRouterListProjectsExternalWithoutSpawningManaged(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	validDir := filepath.Join(home, "Workspace", "oc-app")
	standaloneDir := filepath.Join(home, "Documents", "Modex")
	missingDir := filepath.Join(home, "Workspace", "deleted-worktree")
	for _, d := range []string{validDir, standaloneDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/project" {
			http.NotFound(w, r)
			return
		}
		_, pass, ok := r.BasicAuth()
		if !ok || pass != "secret-pass" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"id": "global", "name": "Global", "canonical": ""},
			{"id": "p-valid", "name": "OC App", "canonical": validDir},
			{"id": "p-standalone", "name": "Standalone", "canonical": standaloneDir},
			{"id": "p-missing", "name": "Deleted", "canonical": missingDir},
		})
	}))
	defer srv.Close()

	stateDir := t.TempDir()
	serviceFile := filepath.Join(stateDir, "service.json")
	payload, _ := json.Marshal(map[string]any{
		"id":       "ext-1",
		"version":  "2.4.3",
		"url":      srv.URL,
		"password": "secret-pass",
	})
	if err := os.WriteFile(serviceFile, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(serviceFile, 0600)
	}

	// Point binary to a non-existent path so if ListProjects ever tries to cold-spawn managed opencode, we notice immediately.
	router := NewRouter(context.Background(), "/nonexistent/opencode-binary", home, t.TempDir())
	defer router.Close()
	router.SetExternalServicePath(serviceFile)

	got, err := router.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected exactly 1 filtered project, got %+v", got)
	}
	wantValid, err := hoststate.CanonicalPath(validDir)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].ID != "p-valid" || got[0].Name != "OC App" || len(got[0].Roots) != 1 || got[0].Roots[0] != wantValid {
		t.Fatalf("unexpected project: %+v want root %q", got[0], wantValid)
	}
	if router.process != nil {
		t.Fatalf("ListProjects must never cold-spawn managed opencode process")
	}
}

func TestRouterListProjectsMissingServiceReturnsEmpty(t *testing.T) {
	router := NewRouter(context.Background(), "/nonexistent/opencode-binary", t.TempDir(), t.TempDir())
	defer router.Close()
	router.SetExternalServicePath(filepath.Join(t.TempDir(), "missing-service.json"))

	got, err := router.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("expected nil error when service.json missing, got %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty list, got %+v", got)
	}
}

func TestClientListProjectsIncludesGlobalSessionWorkspaces(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	nativeDir := filepath.Join(home, "Workspace", "oc-native")
	globalDir := filepath.Join(home, "Workspace", "oc-plain")
	standaloneDir := filepath.Join(home, "Documents", "Modex")
	missingDir := filepath.Join(home, "Workspace", "gone")
	for _, d := range []string{nativeDir, globalDir, standaloneDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/project":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "global", "name": "Global", "canonical": "/"},
				{"id": "p-native", "name": "OC Native", "canonical": nativeDir},
			})
		case "/api/session":
			if r.URL.Query().Get("project") != "global" {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "s1", "projectID": "global", "location": map[string]string{"directory": globalDir}},
					{"id": "s2", "projectID": "global", "location": map[string]string{"directory": nativeDir}},
					{"id": "s3", "projectID": "global", "parentID": "s1", "location": map[string]string{"directory": filepath.Join(home, "Workspace", "child")}},
					{"id": "s4", "projectID": "global", "location": map[string]string{"directory": standaloneDir}},
					{"id": "s5", "projectID": "global", "location": map[string]string{"directory": missingDir}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, srv.Client(), home)
	got, err := client.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 projects (native + global non-git), got %+v", got)
	}
	if got[0].ID != "p-native" {
		t.Fatalf("expected native project first, got %+v", got[0])
	}
	wantGlobal, err := hoststate.CanonicalPath(globalDir)
	if err != nil {
		t.Fatal(err)
	}
	if got[1].Name != "oc-plain" || len(got[1].Roots) != 1 || got[1].Roots[0] != wantGlobal {
		t.Fatalf("unexpected global session project: %+v", got[1])
	}
	if len(got[1].ID) <= len("opencode-ws:") || got[1].ID[:len("opencode-ws:")] != "opencode-ws:" {
		t.Fatalf("expected opencode-ws: id prefix, got %q", got[1].ID)
	}
}
