package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func referenceFixtureJSON() string {
	work := testJSONString(testAbsPath("work"))
	other := testJSONString(testAbsPath("other"))
	reviewSkill := testJSONString(testAbsPath("skills", "review", "SKILL.md"))
	disabledSkill := testJSONString(testAbsPath("skills", "disabled", "SKILL.md"))
	otherSkill := testJSONString(testAbsPath("other", "SKILL.md"))
	return `{"data":[{"cwd":` + work + `,"skills":[{"name":"review","description":"Detailed review","enabled":true,"path":` + reviewSkill + `,"scope":"user","pluginId":"bundle","interface":{"displayName":"Review changes","shortDescription":"Inspect changes"}},{"name":"disabled","description":"Hidden","enabled":false,"path":` + disabledSkill + `,"scope":"repo"}],"errors":[{"message":"secret://token","path":"private"}]},{"cwd":` + other + `,"skills":[{"name":"other","enabled":true,"path":` + otherSkill + `}]}]}`
}

func TestReferenceCatalogueProjection(t *testing.T) {
	if _, err := DecodeCommand([]byte(`{"id":1,"method":"references/list"}`)); err != nil {
		t.Fatal(err)
	}
	work := testAbsPath("work")
	workJSON := testJSONString(work)
	result, err := Handle(context.Background(), testAbsPath("unused"), Command{Method: "references/list", Params: json.RawMessage(`{"workspace":` + workJSON + `,"force_reload":true}`)}, func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method == "plugin/installed" {
			return nil, errors.New("method not found")
		}
		p := params.(map[string]any)
		if method != "skills/list" || p["forceReload"] != true {
			t.Fatalf("%s %v", method, p)
		}
		cwds, _ := json.Marshal(p["cwds"])
		if string(cwds) != `[`+workJSON+`]` {
			t.Fatal(string(cwds))
		}
		return json.RawMessage(referenceFixtureJSON()), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result)
	for _, bad := range []string{"secret", "private", `"name":"other"`} {
		if strings.Contains(string(raw), bad) {
			t.Fatal(string(raw))
		}
	}
	for _, want := range []string{`"kind":"skill"`, `"title":"Review changes"`, `"enabled":false`, `"issues":2`, `"supported_kinds":["skill"]`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("missing %s: %s", want, raw)
		}
	}
}

func TestTurnReferenceNativeInputAndWorkspace(t *testing.T) {
	work := testAbsPath("work")
	workJSON := testJSONString(work)
	skillPath := testAbsPath("skills", "review", "SKILL.md")
	skillJSON := testJSONString(skillPath)
	dispatched := 0
	_, err := Handle(context.Background(), work, Command{Method: "turn/start", Params: json.RawMessage(`{"thread_id":"one","text":"$review inspect this","references":[{"kind":"skill","name":"review","path":` + skillJSON + `}]}`)}, func(_ context.Context, method string, params any) (json.RawMessage, error) {
		switch method {
		case "thread/read":
			return json.RawMessage(`{"thread":{"id":"one","cwd":` + workJSON + `}}`), nil
		case "skills/list":
			if params.(map[string]any)["forceReload"] != true {
				t.Fatal("stale validation")
			}
			return json.RawMessage(referenceFixtureJSON()), nil
		case "turn/start":
			dispatched++
			raw, _ := json.Marshal(params.(map[string]any)["input"])
			if !strings.Contains(string(raw), `{"name":"review","path":`+skillJSON+`,"type":"skill"}`) {
				t.Fatal(string(raw))
			}
			return json.RawMessage(`{}`), nil
		}
		return nil, errors.New("unexpected method")
	})
	if err != nil || dispatched != 1 {
		t.Fatalf("dispatch=%d err=%v", dispatched, err)
	}
}

func TestTurnReferenceFailsClosedBeforeDispatch(t *testing.T) {
	work := testAbsPath("work")
	workJSON := testJSONString(work)
	reviewSkillJSON := testJSONString(testAbsPath("skills", "review", "SKILL.md"))
	forgedSkillJSON := testJSONString(testAbsPath("forged", "SKILL.md"))
	disabledSkillJSON := testJSONString(testAbsPath("skills", "disabled", "SKILL.md"))
	for _, refs := range []string{`null`, `{}`, `[{"kind":"mcp","name":"review","path":` + reviewSkillJSON + `}]`, `[{"kind":"skill","name":"review","path":` + forgedSkillJSON + `}]`, `[{"kind":"skill","name":"disabled","path":` + disabledSkillJSON + `}]`, `[{"kind":"skill","name":"review","path":` + reviewSkillJSON + `,"extra":true}]`} {
		t.Run(refs, func(t *testing.T) {
			_, err := Handle(context.Background(), work, Command{Method: "turn/start", Params: json.RawMessage(`{"thread_id":"one","text":"inspect","references":` + refs + `}`)}, func(_ context.Context, method string, _ any) (json.RawMessage, error) {
				if method == "turn/start" {
					t.Fatal("invalid reference dispatched")
				}
				if method == "skills/list" {
					return json.RawMessage(referenceFixtureJSON()), nil
				}
				return json.RawMessage(`{"thread":{"id":"one","cwd":` + workJSON + `}}`), nil
			})
			if err == nil {
				t.Fatal("invalid reference accepted")
			}
		})
	}
}

func TestReferenceValidationBoundaries(t *testing.T) {
	work := testAbsPath("work")
	workJSON := testJSONString(work)
	reviewSkill := testAbsPath("skills", "review", "SKILL.md")
	otherSkill := testAbsPath("skills", "other", "SKILL.md")
	ref := promptReference{Kind: "skill", Name: "review", Path: reviewSkill}
	fetch := func(_ string, _ any) (json.RawMessage, error) { return json.RawMessage(referenceFixtureJSON()), nil }
	t.Run("duplicate selection is dispatched once", func(t *testing.T) {
		raw, _ := json.Marshal([]promptReference{ref, ref})
		input, err := appendReferences(fetch, work, nil, raw)
		if err != nil || len(input) != 1 {
			t.Fatalf("input=%v err=%v", input, err)
		}
	})
	t.Run("too many selections fail before discovery", func(t *testing.T) {
		raw, _ := json.Marshal([]promptReference{ref, ref, ref, ref, ref, ref, ref, ref, ref})
		_, err := appendReferences(func(string, any) (json.RawMessage, error) { t.Fatal("discovery for invalid request"); return nil, nil }, work, nil, raw)
		if err == nil {
			t.Fatal("over-limit selection accepted")
		}
	})
	t.Run("duplicate name with different path is ambiguous", func(t *testing.T) {
		other := ref
		other.Path = otherSkill
		raw, _ := json.Marshal([]promptReference{ref, other})
		catalog := `{"data":[{"cwd":` + workJSON + `,"skills":[{"name":"review","path":` + testJSONString(reviewSkill) + `,"enabled":true},{"name":"review","path":` + testJSONString(otherSkill) + `,"enabled":true}]}]}`
		_, err := appendReferences(func(string, any) (json.RawMessage, error) { return json.RawMessage(catalog), nil }, work, nil, raw)
		if err == nil {
			t.Fatal("ambiguous skill name accepted")
		}
	})
	t.Run("missing workspace cannot reuse another catalogue", func(t *testing.T) {
		if _, err := listReferences(fetch, testAbsPath("missing"), false); err == nil {
			t.Fatal("missing workspace accepted")
		}
	})
	for _, force := range []string{`null`, `"true"`, `1`} {
		t.Run("invalid force_reload "+force, func(t *testing.T) {
			_, err := Handle(context.Background(), work, Command{Method: "references/list", Params: json.RawMessage(`{"force_reload":` + force + `}`)}, func(context.Context, string, any) (json.RawMessage, error) {
				t.Fatal("invalid reload reached discovery")
				return nil, nil
			})
			if err == nil {
				t.Fatal("invalid reload accepted")
			}
		})
	}
}
