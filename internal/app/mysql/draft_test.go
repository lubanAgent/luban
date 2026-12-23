package mysql

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestDraftDependenciesAndFiles(t *testing.T) {
	tx := managementTx(t)
	actor := Member{}
	if err := tx.Table("tblLubanMember").Where("role_code='admin'").Take(&actor).Error; err != nil {
		t.Fatal(err)
	}
	model, err := SaveModel(tx, actor, 0, Model{Name: uuid.NewString(), Type: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	sk, ak := catalog["skills"], catalog["agents"]
	data := []byte("附件正文")
	obj := &memoryObjects{}
	s, err := SaveDraft(tx, obj, sk, actor, 0, Definition{Key: uuid.NewString(), Name: "summary", Instructions: "draft", Files: []FileInput{{Path: "references/old.txt", Content: &data}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	version := func(d Draft) *DraftVersion { return &DraftVersion{d.DraftID, d.LockVersion} }
	raw, _ := json.Marshal(s)
	if strings.Contains(string(raw), s.Attachments[0].ObjectKey) {
		t.Fatal("private object key exposed")
	}
	original := s.Attachments[0]
	update := s.Definition
	update.Files = []FileInput{{Path: "references/new.txt", SourcePath: original.RelativePath}}
	s, err = SaveDraft(tx, obj, sk, actor, s.ID, update, version(s))
	if err != nil || s.Attachments[0].ObjectKey != original.ObjectKey {
		t.Fatalf("manifest rename %v", err)
	}
	agent, err := SaveDraft(tx, nil, ak, actor, 0, Definition{Name: "draft", Prompt: "summary", Model: model.Name, Skills: []SkillBinding{{ID: s.ID, DraftID: s.DraftID}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = DeleteModel(tx, actor, model.ID); err == nil {
		t.Fatal("removed a referenced model")
	}
	if err = DiscardDraft(tx, sk, actor, s.ID, *version(s)); err == nil {
		t.Fatal("discarded a referenced Skill")
	}
	docs, err := ResolveSkills(tx, actor, agent.Definition)
	if err != nil || len(docs) != 1 || docs[0].Files[0].ObjectKey != original.ObjectKey {
		t.Fatalf("snapshot %v", err)
	}
	other := Member{RoleCode: "member", ID: actor.ID + 203}
	if _, err = ReadDraft(tx, sk, other, s.ID); err == nil {
		t.Fatal("cross-member read")
	}
	plan, err := PreviewVersion(tx, ak, actor, agent.ID, *version(agent))
	if err != nil {
		t.Fatal(err)
	}
	s.Definition.Instructions = "changed"
	s, err = SaveDraft(tx, obj, sk, actor, s.ID, s.Definition, version(s))
	if err != nil {
		t.Fatal(err)
	}
	if err = CommitVersion(tx, ak, actor, plan, "", false); !errors.Is(err, Conflict) {
		t.Fatalf("stale plan %v", err)
	}
	skillPlan, err := PreviewVersion(tx, sk, actor, s.ID, *version(s))
	if err != nil {
		t.Fatal(err)
	}
	if err = CommitVersion(tx, sk, actor, skillPlan, "", false); err != nil {
		t.Fatal(err)
	}
	refreshed, err := ReadDraft(tx, ak, actor, agent.ID)
	if err != nil || refreshed.LockVersion != agent.LockVersion+1 || refreshed.Definition.Skills[0].DraftID != "" || refreshed.Definition.Flow[0].Skills[0].Revision != 1 {
		t.Fatalf("unpinned reference %v", err)
	}
	unchanged, err := SaveDraft(tx, obj, sk, actor, s.ID, Definition{Base: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	existing, err := PreviewVersion(tx, sk, actor, s.ID, *version(unchanged))
	if err != nil || !existing.Unchanged || existing.Revision != 1 {
		t.Fatalf("same content should reuse v1: %+v, %v", existing, err)
	}
	if err = DiscardDraft(tx, sk, actor, s.ID, *version(unchanged)); err != nil {
		t.Fatal(err)
	}
	// Reopen an older revision after a later edit and inherit the explicitly selected files.
	edits, err := SaveDraft(tx, obj, sk, actor, s.ID, Definition{Base: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	edits.Definition.Files = []FileInput{}
	edits, err = SaveDraft(tx, obj, sk, actor, s.ID, edits.Definition, version(edits))
	if err != nil {
		t.Fatal(err)
	}
	next, err := PreviewVersion(tx, sk, actor, s.ID, *version(edits))
	if err != nil || next.Revision != 2 {
		t.Fatalf("delete attachment %v %v", next, err)
	}
	if err = CommitVersion(tx, sk, actor, next, "", false); err != nil {
		t.Fatal(err)
	}
	old, err := SaveDraft(tx, obj, sk, actor, s.ID, Definition{Base: 1}, nil)
	if err != nil || old.HeadNo != 2 || len(old.Attachments) != 1 || old.Attachments[0].ObjectKey != original.ObjectKey {
		t.Fatalf("lost historical file %v", err)
	}
}

func TestDraftIncompleteModel(t *testing.T) {
	tx := managementTx(t)
	actor := Member{}
	if err := tx.Table("tblLubanMember").Where("role_code='admin'").Take(&actor).Error; err != nil {
		t.Fatal(err)
	}
	a, err := SaveDraft(tx, nil, catalog["agents"], actor, 0, Definition{Name: "导入", Model: uuid.NewString(), Prompt: "未登记"}, nil)
	if err != nil {
		t.Fatalf("保存一个待修复的导入不应生成版本或阻止草稿保存: %v", err)
	}
	if _, err = PreviewVersion(tx, catalog["agents"], actor, a.ID, DraftVersion{a.DraftID, a.LockVersion}); err == nil {
		t.Fatal("正式版本必须先检查模型可用")
	}
}

func TestDraftDuplicateNode(t *testing.T) {
	id := uuid.NewString()
	node := FlowStep{NodeUID: id, Name: "重复节点", Type: "model", Prompt: "指令", Model: "m"}
	d := Definition{Key: "test", Name: "test", Flow: []FlowStep{node, node}}
	if err := d.validate("agents"); err == nil {
		t.Fatal("导入不得将两个步骤的检查点合并到同一标识")
	}
}

func TestDraftSecretIsolation(t *testing.T) {
	tx := managementTx(t)
	actor := Member{}
	if err := tx.Table("tblLubanMember").Where("role_code='admin'").Take(&actor).Error; err != nil {
		t.Fatal(err)
	}
	k := catalog["agents"]
	a, err := SaveDraft(tx, nil, k, actor, 0, Definition{Name: "草稿", BaseURL: "https://example.com", ModelKeyCipher: "sensitive"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(a)
	if strings.Contains(string(data), "sensitive") {
		t.Fatal("浏览器不应获取加密凭证")
	}
	a.Definition.ModelKeyCipher = ""
	a.Definition.BaseURL = "https://example.org"
	b, err := SaveDraft(tx, nil, k, actor, a.ID, a.Definition, &DraftVersion{a.DraftID, a.LockVersion})
	if err != nil || b.Definition.HasModelKey || b.Definition.ModelKeyCipher != "" {
		t.Fatalf("不应将旧凭证发往新地址 %v", err)
	}
}

func TestLinkedPublishRollsBackChildOnFailure(t *testing.T) {
	tx := managementTx(t)
	var actor Member
	if err := tx.Table("tblLubanMember").Where("role_code='admin'").Take(&actor).Error; err != nil {
		t.Fatal(err)
	}
	model, err := SaveModel(tx, actor, 0, Model{Name: uuid.NewString(), Type: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	sk, ak := catalog["skills"], catalog["agents"]
	skill, err := SaveDraft(tx, nil, sk, actor, 0, Definition{Key: uuid.NewString(), Name: "notes", Instructions: "summarize"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := SaveDraft(tx, nil, ak, actor, 0, Definition{Name: "work", Prompt: "summarize", Model: model.Name, Skills: []SkillBinding{{ID: skill.ID, DraftID: skill.DraftID}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PreviewVersion(tx, ak, actor, agent.ID, DraftVersion{agent.DraftID, agent.LockVersion})
	if err != nil {
		t.Fatal(err)
	}
	// The test owns this connection pool. Fail after inserting the child and
	// before writing its parent, then retry the original preview.
	injected := errors.New("test parent insert failure")
	child, fail := false, true
	if err = tx.Callback().Create().Before("gorm:create").Register("test:publish_failure", func(db *gorm.DB) {
		switch db.Statement.Table {
		case "tblLubanSkillRevision":
			child = true
		case "tblLubanAgentRevision":
			if fail {
				db.AddError(injected)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err = CommitVersion(tx, ak, actor, plan, "", false); !child || !errors.Is(err, injected) {
		t.Fatalf("expected parent failure after child insert: %v", err)
	}
	if _, err = ReadDraft(tx, sk, actor, skill.ID); err != nil {
		t.Fatal("child draft lost", err)
	}
	var count int64
	if err = tx.Table("tblLubanSkillRevision").Where("skill_id=?", skill.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("partial revision left behind", err)
	}
	fail = false
	for i := 0; i < 2; i++ {
		if err = CommitVersion(tx, ak, actor, plan, "", false); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Table("tblLubanSkillRevision").Where("skill_id=?", skill.ID).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("retry must freeze exactly one child", err)
	}
}
