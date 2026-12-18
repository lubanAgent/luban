package luban

import (
	"testing"
	"testing/fstest"

	internaleino "github.com/lubanAgent/luban/sdk/internal/eino"
	"github.com/lubanAgent/luban/tools/skillfile"
)

func TestSkillFileReaderIsScopedToModelAndSubAgent(t *testing.T) {
	rt, err := NewIsolated(Options{Models: map[string]ModelInvoker{"demo": &scriptedInvoker{}}})
	if err != nil {
		t.Fatal(err)
	}
	var skills []Skill
	for _, key := range []string{"parent", "child"} {
		files, err := skillfile.NewLocal(fstest.MapFS{"references/a.md": {Data: []byte(key)}}, ".")
		if err != nil {
			t.Fatal(err)
		}
		skills = append(skills, Skill{Name: key, Description: key, Content: key, Files: files})
	}
	if err := rt.Register(nil, nil, skills); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"parent", "child"} {
		cfg, _, err := rt.makeEinoAgentConfig("", "test", "", "demo", "test", nil, nil, nil, []string{key}, nil, internaleino.AgentScope{IsSubAgent: key == "child"}, false, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Tools) != 1 || cfg.Tools[0].Name != skillfile.Name {
			t.Fatalf("unexpected tools %v", cfg.Tools)
		}
		for _, skill := range skills {
			got, err := cfg.Tools[0].Invoke(newGinContextForAgentTest(t), skillfile.Request{Skill: skill.Name, Path: "references/a.md"})
			if key == skill.Name && (got != key || err != nil) {
				t.Fatalf("read %s: %v, %v", key, got, err)
			}
			if key != skill.Name && err == nil {
				t.Errorf("%s read %s", key, skill.Name)
			}
		}
	}
}
