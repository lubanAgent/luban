package run

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lubanAgent/luban/internal/app/mcpclient"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/app/skill"
	sdk "github.com/lubanAgent/luban/sdk"
	"github.com/lubanAgent/luban/tools/skillfile"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type testSkillObjects struct {
	skill.Objects
	data map[string][]byte
}

func (o testSkillObjects) Put(_ context.Context, data []byte) (string, string, string, []byte, error) {
	key := uuid.NewString()
	o.data[key] = data
	sum := sha256.Sum256(data)
	return "test", key, "text/plain", sum[:], nil
}
func (o testSkillObjects) Read(_ context.Context, bucket, key string) ([]byte, error) {
	if bucket != "test" {
		return nil, fmt.Errorf("wrong bucket")
	}
	return o.data[key], nil
}

func TestSkillFileUsesPinnedObject(t *testing.T) {
	dsn := os.Getenv("LUBAN_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("requires isolated test MySQL")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx := db.Begin()
	defer tx.Rollback()
	var actor store.Member
	if err := tx.Table("tblLubanMember").Where("role_code='admin'").Take(&actor).Error; err != nil {
		t.Fatal(err)
	}
	var toolID uint64
	if err := tx.Table("tblLubanTool").Select("id").Where("tool_key=?", skillfile.Name).Take(&toolID).Error; err != nil {
		t.Fatal(err)
	}
	objects := testSkillObjects{data: map[string][]byte{}}
	catalog, _ := store.Kind("skills")
	const path = "references/format.md"
	data := []byte("pinned-format")
	rule := store.Definition{Key: uuid.NewString(), Name: "Format", Instructions: "Read format.md", Files: []store.FileInput{{Path: path, Content: &data}}}
	id, err := store.Save(tx, objects, catalog, actor, 0, rule)
	if err != nil {
		t.Fatal(err)
	}
	rule.Base = 1
	data = []byte("latest-format")
	if _, err := store.Save(tx, objects, catalog, actor, id, rule); err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			Tools []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		count := 0
		for _, tool := range body.Tools {
			if tool.Function.Name == skillfile.Name {
				count++
			}
		}
		if count != 1 {
			t.Errorf("got %d readers", count)
		}
		for _, msg := range body.Messages {
			if msg.Role == "tool" {
				if !strings.Contains(string(msg.Content), "pinned-format") {
					t.Errorf("unexpected attachment %s", msg.Content)
				}
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`)
				return
			}
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"read","type":"function","function":{"name":"read_skill_file","arguments":"{\"skill_key\":\"%s\",\"path\":\"references/format.md\"}"}}]},"finish_reason":"tool_calls"}]}`, rule.Key)
	}))
	defer gateway.Close()
	d := store.Definition{Key: "sample", Mode: "loop", Name: "test", Prompt: "test", Model: "fixture", BaseURL: gateway.URL, Skills: []store.SkillBinding{{ID: id, Revision: 1}}, Tools: []uint64{toolID}}
	tools, err := TrialTools(tx, actor, d, objects, mcpclient.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	docs := []store.TrialSkill{{SkillID: id, Revision: 1, Key: rule.Key, Name: rule.Name, Instructions: rule.Instructions}}
	rt, err := Build(d, []store.Model{{Name: "fixture", Type: "openai"}}, "test", docs, nil, tools, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := rt.Run(&gin.Context{}, d.Key, request("sample"))
	if err != nil || got != "done" {
		t.Fatalf("run %v, %v", got, err)
	}
}

// All three nodes share a runtime. Only the first has both a bound reader
// and a Skill revision with an attachment.
func TestAttachmentPromptFollowsNodeBindings(t *testing.T) {
	var calls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		n := calls.Add(1)
		if len(body.Messages) == 0 || body.Messages[0].Role != "system" {
			t.Errorf("missing system prompt for node %d", n)
		} else if prompt := string(body.Messages[0].Content); strings.Count(prompt, "【Skill 使用】") != 1 || strings.Contains(prompt, skillfile.Name) != (n == 1) {
			t.Errorf("node %d: %s", n, prompt)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`)
	}))
	defer gateway.Close()
	withFile := store.SkillBinding{ID: 1, Revision: 1}
	plain := store.SkillBinding{ID: 2, Revision: 1}
	docs := []store.TrialSkill{
		{SkillID: 1, Revision: 1, Key: "guide", Name: "Guide", Instructions: "Read the reference.", HasAttachments: true},
		{SkillID: 2, Revision: 1, Key: "plain", Name: "Plain", Instructions: "Summarize."},
	}
	tools := TrialToolSet{boundLocalTools: 1, localTools: map[uint64]string{7: skillfile.Name}, runnable: []sdk.Tool{skillfile.Tool{}}}
	d := store.Definition{Key: "sample", Mode: "workflow", BaseURL: gateway.URL, Tools: []uint64{7}, Skills: []store.SkillBinding{withFile, plain},
		Flow: []store.FlowStep{
			{Type: "model", Name: "one", Model: "fixture", Prompt: "one", Skills: []store.SkillBinding{withFile}, Tools: []uint64{7}},
			{Type: "model", Name: "two", Model: "fixture", Prompt: "two", Skills: []store.SkillBinding{plain}, Tools: []uint64{7}},
			{Type: "model", Name: "three", Model: "fixture", Prompt: "three", Skills: []store.SkillBinding{withFile}},
		}}
	rt, err := Build(d, []store.Model{{Name: "fixture", Type: "openai"}}, "test", docs, nil, tools, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Run(&gin.Context{}, d.Key, request("sample")); err != nil {
		t.Fatal(err)
	}
	if n := calls.Load(); n != 3 {
		t.Fatalf("got %d model requests, want 3", n)
	}
}
