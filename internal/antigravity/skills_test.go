package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/acp"
)

func TestParseSkillsAndMergeWithACPCommands(t *testing.T) {
	raw := []byte(`{
		"status": "SUCCESS",
		"command": {
			"name": "skills",
			"data": {
				"skills": [
					{"name": "brainstorming", "description": "Design first", "builtin": false},
					{"name": "agy-customizations", "description": "Built-in guide", "builtin": true},
					{"name": "/invalid", "description": "Leading slash rejected"},
					{"name": "bad name", "description": "Whitespace rejected"},
					{"name": "brainstorming", "description": "Duplicate skipped"}
				]
			}
		}
	}`)
	skills := parseSkillsOutput(raw)
	if len(skills) != 2 || skills[0].Name != "brainstorming" || skills[1].Name != "agy-customizations" || !skills[1].Builtin {
		t.Fatalf("unexpected parsed skills: %+v", skills)
	}

	// Empty skills preserves exact omitempty ACP catalog shape.
	acpOnly, avail := mergeCommandsAndSkills([]acp.Command{{Name: "plan", Description: "Plan first"}}, true, nil)
	if !avail || len(acpOnly) != 1 {
		t.Fatalf("unexpected acpOnly: %+v avail=%v", acpOnly, avail)
	}
	encoded, _ := json.Marshal(acpOnly)
	if string(encoded) != `[{"name":"plan","description":"Plan first"}]` {
		t.Fatalf("expected exact omitempty JSON, got %s", encoded)
	}

	// Merging tags commands vs skills and falls back to available=true even if ACP hasn't arrived yet.
	merged, avail := mergeCommandsAndSkills(
		[]acp.Command{{Name: "plan", Description: "Plan first"}, {Name: "brainstorming", Description: "ACP brainstorming"}},
		true,
		skills,
	)
	if !avail || len(merged) != 3 {
		t.Fatalf("unexpected merged: %+v avail=%v", merged, avail)
	}
	if merged[0].Name != "plan" || merged[0].Kind != "command" {
		t.Fatalf("expected plan as command: %+v", merged[0])
	}
	if merged[1].Name != "brainstorming" || merged[1].Kind != "skill" || merged[1].Builtin {
		t.Fatalf("expected brainstorming as user skill: %+v", merged[1])
	}
	if merged[2].Name != "agy-customizations" || merged[2].Kind != "skill" || !merged[2].Builtin {
		t.Fatalf("expected agy-customizations as builtin skill: %+v", merged[2])
	}

	// Fallback when ACP commands unavailable (e.g. async after session/load).
	fallback, avail := mergeCommandsAndSkills(nil, false, skills)
	if !avail || len(fallback) != 2 {
		t.Fatalf("expected fallback skills available, got %+v avail=%v", fallback, avail)
	}
}

func TestReadInstalledSkillsCachesAndFailsSoft(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	counter := filepath.Join(dir, "count")
	script := filepath.Join(dir, "fake-agy")
	body := `#!/bin/sh
echo x >> ` + counter + `
cat << 'EOF'
{"status":"SUCCESS","command":{"name":"skills","data":{"skills":[{"name":"ponytail","description":"Minimal code","builtin":false}]}}}
EOF
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), script, dir, dir)
	defer r.Close()
	r.SetSkillsCacheTTL(time.Minute)

	first := r.readInstalledSkills(context.Background(), dir)
	second := r.readInstalledSkills(context.Background(), dir)
	if len(first) != 1 || len(second) != 1 || first[0].Name != "ponytail" {
		t.Fatalf("unexpected skills: first=%+v second=%+v", first, second)
	}
	data, err := os.ReadFile(counter)
	if err != nil || len(data) != 2 {
		t.Fatalf("expected 1 cached invocation, got %q err=%v", string(data), err)
	}
}
