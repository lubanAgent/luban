package mysql

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	driver "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// Set LUBAN_TEST_MYSQL_DSN to a migrated management test database.
// The fixtures and nested Save transactions roll back at the end of each run.
func managementDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("LUBAN_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("requires migrated test MySQL")
	}
	db, err := gorm.Open(driver.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return db
}

func managementTx(t *testing.T) *gorm.DB {
	t.Helper()
	tx := managementDB(t).Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	t.Cleanup(func() { tx.Rollback() })
	return tx
}

func TestManagementRevisions(t *testing.T) {
	tx := managementTx(t)
	newMember := func(role string) Member {
		name := uuid.NewString()
		secret, err := token()
		if err != nil {
			t.Fatal(err)
		}
		if err := addMember(tx, name, role, secret); err != nil {
			t.Fatal(err)
		}
		m, err := Authenticate(tx, secret)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	owner := newMember("admin")
	testModel, err := SaveModel(tx, owner, 0, Model{Name: uuid.NewString(), Type: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	other := newMember("member")
	objects := &memoryObjects{}
	payload := []byte("first")
	rule := Definition{Key: uuid.NewString(), Name: "规范", Description: "整理规则", Instructions: "原版", Files: []FileInput{{Path: "guide.md", Content: &payload}}}
	save := func(kind string, m Member, id uint64, d Definition) uint64 {
		t.Helper()
		rid, err := Save(tx, objects, catalog[kind], m, id, d)
		if err != nil {
			t.Fatal(err)
		}
		return rid
	}
	sid := save("skills", other, 0, rule)
	tool := Definition{Key: uuid.NewString(), Name: "文本计数", Description: "统计文本长度", Kind: "go", ImplRef: "count_text", AccessMode: "read", InputSchema: []byte("{}"), OutputSchema: []byte("{}")}
	tid := save("tools", other, 0, tool)
	agent := Definition{Key: uuid.NewString(), Name: "会议纪要", Model: testModel.Name, Prompt: "请核对", Skills: []SkillBinding{{ID: sid, Revision: 1}}, Tools: []uint64{tid}}
	aid := save("agents", other, 0, agent)
	if _, err := GetExecutionAgent(tx, other, aid); err == nil {
		t.Fatal("a new Agent must not implicitly use its latest revision")
	}
	if err := SetExecutionRevision(tx, other, aid, 1); err != nil {
		t.Fatal(err)
	}
	if err := SetExecutionRevision(tx, newMember("member"), aid, 1); !errors.Is(err, Forbidden) {
		t.Fatalf("unauthorized execution revision selection: %v", err)
	}
	payload2 := []byte("second")
	rule.Base = 1
	rule.Name = "新版规范"
	rule.Description = "新版整理规则"
	rule.Instructions = "新版"
	rule.Files[0].Content = &payload2
	save("skills", owner, sid, rule)
	get := func(k string, id, n uint64) Detail {
		t.Helper()
		d, err := Get(tx, catalog[k], other, id, n)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	first := get("skills", sid, 1)
	second := get("skills", sid, 2)
	if first.Attachments[0].ObjectKey == second.Attachments[0].ObjectKey || first.Definition.Instructions != "原版" || len(first.References) != 1 {
		t.Fatal("immutable Skill revision lost")
	}
	versions, err := ListRevisions(tx, catalog["skills"], other, sid)
	if err != nil || len(versions) != 2 || versions[0].RevisionNo != 2 || versions[0].Author != owner.LoginName || first.References[0].Name != agent.Name {
		t.Fatalf("Skill revision history or Agent name missing: versions=%v, err=%v", versions, err)
	}
	if get("agents", aid, 0).Definition.Skills[0].Revision != 1 {
		t.Fatal("saved binding drifted")
	}
	pinned := get("agents", aid, 1)
	bindings, err := ListAgentBindings(tx, other, pinned.Definition)
	if err != nil || len(bindings.Skills) != 1 || bindings.Skills[0].Revision != 1 ||
		bindings.Skills[0].Description != "整理规则" || len(bindings.Tools) != 1 || bindings.Tools[0].Description != "统计文本长度" {
		t.Fatalf("binding summaries must show the pinned Skill and current Tool: %+v, %v", bindings, err)
	}
	hidden, err := ListAgentBindings(tx, newMember("member"), pinned.Definition)
	if err != nil || len(hidden.Skills) != 0 || len(hidden.Tools) != 0 {
		t.Fatalf("binding summaries expose private resources: %+v, %v", hidden, err)
	}

	documents, err := TrialSkills(tx, other, pinned)
	if err != nil || len(documents) != 1 || documents[0].Key != rule.Key || documents[0].Instructions != "原版" || !documents[0].HasAttachments {
		t.Fatalf("trial should use the bound revision after Skill is updated: got %+v, err=%v", documents, err)
	}
	if _, err := TrialSkills(tx, newMember("member"), pinned); !errors.Is(err, Forbidden) {
		t.Fatalf("trial should block a caller without access to the Skill: %v", err)
	}
	if err := SetEnabled(tx, catalog["skills"], other, sid, false); err != nil {
		t.Fatal(err)
	}
	if _, err := TrialSkills(tx, other, pinned); err == nil {
		t.Fatal("trial should block a disabled Skill")
	}
	if err := SetEnabled(tx, catalog["skills"], other, sid, true); err != nil {
		t.Fatal(err)
	}
	listedAgents, err := ListAgentCatalog(tx, other)
	if err != nil || len(listedAgents) != 1 || len(listedAgents[0].Skills) != 1 ||
		listedAgents[0].Skills[0].Name != first.Name || listedAgents[0].Skills[0].Revision != 1 {
		t.Fatalf("list should show the pinned Skill revision and name: %+v, err=%v", listedAgents, err)
	}
	agent.Base = 1
	agent.Skills[0].Revision = 2
	agent.ReasoningEffort = "off"
	agent.Description = "根据会议记录生成摘要"
	save("agents", owner, aid, agent)
	executing, err := GetExecutionAgent(tx, other, aid)
	if err != nil || executing.Revision != 1 || executing.HeadNo != 2 {
		t.Fatalf("saving a draft moved the execution revision: %+v, %v", executing.Resource, err)
	}
	if err := SetExecutionRevision(tx, owner, aid, 99); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("selecting a nonexistent revision: %v", err)
	}
	privateAgent := agent
	privateAgent.Base, privateAgent.Key = 0, uuid.NewString()
	save("agents", owner, 0, privateAgent)
	refs, err := ListSkillReferences(tx, other, sid)
	if err != nil || len(refs) != 2 || refs[0].ID != aid || refs[1].ID != aid ||
		refs[0].Revision != 2 || refs[0].SkillRevision != 2 || !refs[0].Latest ||
		refs[1].Revision != 1 || refs[1].SkillRevision != 1 || refs[1].Latest {
		t.Fatalf("cross-revision refs or visibility mismatch: refs=%+v, err=%v", refs, err)
	}
	adminRefs, err := ListSkillReferences(tx, owner, sid)
	if err != nil || len(adminRefs) != 3 {
		t.Fatalf("admin refs: %+v, err=%v", adminRefs, err)
	}
	listedAgents, err = ListAgentCatalog(tx, other)
	if err != nil || len(listedAgents) != 1 {
		t.Fatalf("Agent list visibility: %+v, err=%v", listedAgents, err)
	}
	listed := listedAgents[0]
	if listed.ID != aid || listed.HeadNo != 2 || listed.CreatedBy != other.LoginName || listed.CreatedAt.IsZero() ||
		listed.Description != agent.Description || !listed.Enabled ||
		len(listed.Skills) != 1 || listed.Skills[0].Name != rule.Name || listed.Skills[0].Revision != 2 ||
		len(listed.Tools) != 1 || listed.Tools[0].Name != tool.Name {
		t.Fatalf("Agent list revision, creator or dependencies: %+v", listed)
	}
	listedSkills, err := ListSkillCatalog(tx, other)
	if err != nil || len(listedSkills) != 1 || listedSkills[0].HeadNo != 2 || listedSkills[0].Description != rule.Description ||
		len(listedSkills[0].References) != 1 || listedSkills[0].References[0].ID != aid ||
		listedSkills[0].References[0].Revision != 2 || !listedSkills[0].References[0].Latest {
		t.Fatalf("Skill list should group visible refs per Agent: %+v, err=%v", listedSkills, err)
	}
	if get("agents", aid, 1).Definition.ReasoningEffort != "" || get("agents", aid, 2).Definition.ReasoningEffort != "off" {
		t.Fatal("loop reasoning effort did not round-trip by revision")
	}
	if _, err := Save(tx, objects, catalog["agents"], other, aid, agent); !errors.Is(err, Conflict) {
		t.Fatalf("stale save: %v", err)
	}
	privateTool := tool
	privateTool.Key = uuid.NewString()
	privateToolID := save("tools", owner, 0, privateTool)
	if _, err := Get(tx, catalog["tools"], other, privateToolID, 0); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("another owner's tool is visible: %v", err)
	}
	agent.Base = 2
	agent.Tools = []uint64{privateToolID}
	if _, err := Save(tx, objects, catalog["agents"], other, aid, agent); !errors.Is(err, Forbidden) {
		t.Fatalf("foreign binding: %v", err)
	}
	if get("agents", aid, 0).HeadNo != 2 {
		t.Fatal("failed revision was committed")
	}
	agent.Skills = nil
	save("agents", owner, aid, agent)
	listedAgents, err = ListAgentCatalog(tx, other)
	if err != nil || len(listedAgents) != 1 || len(listedAgents[0].Skills) != 0 ||
		len(listedAgents[0].Tools) != 1 || listedAgents[0].Tools[0].Name != "" {
		t.Fatalf("list should reflect the new bindings without exposing private names: %+v, err=%v", listedAgents, err)
	}
	listedSkills, err = ListSkillCatalog(tx, other)
	if err != nil || len(listedSkills) != 1 || len(listedSkills[0].References) != 1 ||
		listedSkills[0].References[0].Revision != 2 || listedSkills[0].References[0].Latest {
		t.Fatalf("list should retain the most recent historical reference: %+v, err=%v", listedSkills, err)
	}
	workflow := Definition{Key: uuid.NewString(), Name: "摘要", Mode: "workflow", ProjectKey: "example",
		Flow: []FlowStep{{Name: "准备输入", Type: "function", Func: "PrepareInput"},
			{Name: "生成报告", Type: "model", Model: testModel.Name, Prompt: "按规则整理", Skills: []SkillBinding{{ID: sid, Revision: 1}}}}}
	fn, err := SaveWorkflowFunction(tx, other, 0, WorkflowFunction{
		Name: "准备输入", FunctionKey: "PrepareInput", Signature: "RunInput → Request",
	})
	if err != nil || fn.ID == 0 || !fn.Enabled || fn.ImplRef != "PrepareInput" {
		t.Fatalf("function registration: %+v, %v", fn, err)
	}
	workflow.InputSchema = []byte(`{"type":"object"}`)
	workflow.SourceAppKey = "fixture-reading"
	workflow.Flow[0].FunctionID = fn.ID
	if _, err := Save(tx, objects, catalog["agents"], other, 0, workflow); err != Invalid("请在输入表单中添加至少一个字段") {
		t.Fatalf("empty workflow input: %v", err)
	}
	workflow.InputSchema = []byte(`{"type":"object","properties":{"text":{"type":"string"},"file":{"type":"string","format":"binary"}},"required":["text"]}`)
	wid := save("agents", other, 0, workflow)
	if !sameJSON(`{"type":"object","properties":{"text":{"type":"string"},"file":{"type":"string","format":"binary"}},"required":["file","text"]}`, get("agents", wid, 1).Definition.InputSchema) {
		t.Fatal("all workflow input fields must be required")
	}
	workflow.Base = 1
	workflow.Flow[0], workflow.Flow[1] = workflow.Flow[1], workflow.Flow[0]
	temperature := 0.37
	workflow.Flow[0].ReasoningEffort = "off"
	workflow.Flow[0].Temperature = &temperature
	save("agents", other, wid, workflow)
	old, current := get("agents", wid, 1).Definition, get("agents", wid, 0).Definition
	if old.Flow[0].Func != "PrepareInput" || current.Flow[0].Type != "model" || current.ProjectKey != "example" || len(current.Skills) != 1 {
		t.Fatal("workflow order, project or pinned references were lost")
	}
	if old.Flow[1].ReasoningEffort != "" || current.Flow[0].ReasoningEffort != "off" {
		t.Fatal("workflow reasoning effort did not round-trip by revision")
	}
	if current.Flow[0].Temperature == nil || *current.Flow[0].Temperature != temperature {
		t.Fatal("workflow temperature lost its fractional value")
	}
	functionRefs, err := ListFunctionReferences(tx, other, fn.ID)
	if err != nil || len(functionRefs) != 2 || functionRefs[0].ID != wid ||
		functionRefs[0].Revision != 2 || functionRefs[0].StepNo != 2 || functionRefs[1].StepNo != 1 ||
		old.Flow[0].FunctionID != fn.ID || current.Flow[1].FunctionID != fn.ID || current.SourceAppKey != workflow.SourceAppKey {
		t.Fatalf("function reference lost or moved incorrectly: %+v, %v", functionRefs, err)
	}
	if _, err := SaveWorkflowFunction(tx, owner, 0, WorkflowFunction{Name: "准备输入", FunctionKey: fn.FunctionKey}); err == nil {
		t.Fatal("duplicate global function key was accepted")
	}
	privateFn, err := SaveWorkflowFunction(tx, owner, 0, WorkflowFunction{Name: "准备输入", FunctionKey: "PreparePrivateRun"})
	if err != nil {
		t.Fatal(err)
	}
	workflow.Base = 2
	workflow.Flow[1].FunctionID, workflow.Flow[1].Func = privateFn.ID, privateFn.FunctionKey
	if _, err := Save(tx, objects, catalog["agents"], other, wid, workflow); err == nil {
		t.Fatal("another member's function was bound")
	}
	workflow.Flow[1].FunctionID, workflow.Flow[1].Func = fn.ID, fn.FunctionKey
	workflow.Base = 2
	workflow.Flow[0].Tools = []uint64{privateToolID}
	if _, err := Save(tx, objects, catalog["agents"], other, wid, workflow); !errors.Is(err, Forbidden) {
		t.Fatal("node-level binding omitted permission check", err)
	}
	// Simulate a revision written before input fields were limited to text/file.
	legacy := `{"type":"object","properties":{"count":{"type":"integer"}}}`
	if err := tx.Table("tblLubanAgentRevision").Where("agent_id=? AND revision_no=2", wid).Update("input_schema", legacy).Error; err != nil {
		t.Fatal(err)
	}
	current.InputSchema = []byte(legacy)
	save("agents", other, wid, current)
	current.Base = 3
	current.InputSchema = []byte(`{"type":"object","properties":{"count":{"type":"boolean"}}}`)
	if _, err := Save(tx, objects, catalog["agents"], other, wid, current); err == nil {
		t.Fatal("changed legacy schema accepted")
	}
	current.InputSchema = []byte(`{"type":"object","properties":{"count":{"type":"string"}}}`)
	save("agents", other, wid, current)
	if !sameJSON(legacy, get("agents", wid, 2).Definition.InputSchema) {
		t.Fatal("old input contract was rewritten")
	}
	connection, err := SaveMCPConnection(tx, owner, 0, MCPConnection{
		ConnectionKey: "ops-" + uuid.NewString(),
		Endpoint:      "https://example.invalid/mcp", RequestConfig: []byte("fixture"),
	})
	if err != nil || connection.ID == 0 || !connection.Enabled || !connection.HasCredential {
		t.Fatalf("MCP registration: %v", err)
	}
	// A metadata-only update retains the encrypted request configuration.
	_, err = SaveMCPConnection(tx, owner, connection.ID, MCPConnection{
		ConnectionKey: connection.ConnectionKey, Endpoint: connection.Endpoint,
	})
	loaded, errRead := GetMCPConnection(tx, owner, connection.ID)
	if err != nil || errRead != nil || string(loaded.RequestConfig) != "fixture" {
		t.Fatalf("MCP config lost: %v / %v", err, errRead)
	}
	if _, err := GetMCPConnection(tx, other, connection.ID); !errors.Is(err, Forbidden) {
		t.Fatalf("MCP connection available to ordinary member: %v", err)
	}
	mcpAgent := Definition{Key: uuid.NewString(), Name: "MCP", Model: testModel.Name, Prompt: "Read", Mode: "loop",
		MCPConnections: []uint64{connection.ID}}
	mcpAgentID := save("agents", owner, 0, mcpAgent)
	written, err := Get(tx, catalog["agents"], owner, mcpAgentID, 1)
	if err != nil || len(written.Definition.MCPConnections) != 1 || written.Definition.MCPConnections[0] != connection.ID {
		t.Fatalf("revision loses MCP binding: %v", err)
	}
	mcpRefs, err := ListMCPReferences(tx, owner, connection.ID)
	if err != nil || len(mcpRefs) != 1 || mcpRefs[0].ID != mcpAgentID || mcpRefs[0].Revision != 1 {
		t.Fatalf("MCP references: %+v, %v", mcpRefs, err)
	}
	if err := DeleteMCPConnection(tx, owner, connection.ID); err == nil {
		t.Fatal("referenced MCP connection was deleted")
	}
	// A node keeps its model settings and bindings as the flow grows or shrinks.
	temp := 0.42
	analysisNode := FlowStep{Type: "model", Name: "分析", Model: testModel.Name, Prompt: "A", Temperature: &temp, MCPConnections: []uint64{connection.ID}}
	summaryNode := FlowStep{Type: "model", Name: "总结", Model: testModel.Name, Prompt: "B"}
	nodes := Definition{Key: uuid.NewString(), Name: "节点编排", Flow: []FlowStep{analysisNode}, InputSchema: []byte(`{"type":"object","properties":{"uid":{"type":"string"}}}`)}
	nid := save("agents", owner, 0, nodes)
	nodes.Base = 1
	nodes.Flow = []FlowStep{analysisNode, summaryNode}
	save("agents", owner, nid, nodes)
	readNodes := func(rev uint64) Definition {
		a, e := Get(tx, catalog["agents"], owner, nid, rev)
		if e != nil {
			t.Fatal(e)
		}
		return a.Definition
	}
	single := readNodes(1)
	multi := readNodes(2)
	if single.Mode != "loop" || single.TextLoop() || single.Flow[0].Temperature == nil || *single.Flow[0].Temperature != temp || single.Model != testModel.Name || single.Prompt != "A" {
		t.Fatal("single model did not round-trip")
	}
	if multi.Mode != "workflow" || len(multi.MCPConnections) != 1 || len(multi.Flow[0].MCPConnections) != 1 || len(multi.Flow[1].MCPConnections) != 0 {
		t.Fatal("node MCP binding changed")
	}
	nodes.Base = 2
	nodes.Flow = []FlowStep{summaryNode}
	save("agents", owner, nid, nodes)
	back := readNodes(3)
	if back.Mode != "loop" || back.Prompt != "B" || len(back.MCPConnections) != 0 || string(back.InputSchema) != string(single.InputSchema) {
		t.Fatal("node removal changed schema or retained bindings")
	}
	nodes.Base = 0
	nodes.Key = uuid.NewString()
	nodes.Flow = []FlowStep{analysisNode, summaryNode}
	if _, err := Save(tx, objects, catalog["agents"], other, 0, nodes); !errors.Is(err, Forbidden) {
		t.Fatalf("member received MCP access: %v", err)
	}
	archivedRule := Definition{Key: uuid.NewString(), Name: "待清理的规则", Instructions: "保留给历史运行核对"}
	archivedID := save("skills", other, 0, archivedRule)
	refAgent := Definition{Key: uuid.NewString(), Name: "待删除的智能体", Model: testModel.Name, Prompt: "按规则执行",
		Skills: []SkillBinding{{ID: archivedID, Revision: 1}}}
	refID := save("agents", other, 0, refAgent)
	refAgent.Base, refAgent.Skills = 1, nil
	save("agents", other, refID, refAgent)
	if e := DeleteSkill(tx, other, archivedID); e == nil {
		t.Fatal("an undeleted Agent's historical revision must protect its Skill")
	}
	if e := DeleteAgent(tx, other, refID); e != nil {
		t.Fatal(e)
	}
	if e := DeleteSkill(tx, other, archivedID); e != nil {
		t.Fatal(e)
	}
	preserved := get("skills", archivedID, 1)
	if !preserved.Deleted || preserved.Enabled || preserved.Definition.Instructions != archivedRule.Instructions {
		t.Fatalf("archived revision was not retained: %+v", preserved)
	}
	retained := get("agents", refID, 1)
	if !retained.Deleted || len(retained.Definition.Skills) != 1 || retained.Definition.Skills[0].ID != archivedID {
		t.Fatalf("the deleted Agent's original binding was lost: %+v", retained.Definition.Skills)
	}
	if e := SetEnabled(tx, catalog["skills"], other, archivedID, true); !errors.Is(e, gorm.ErrRecordNotFound) {
		t.Fatalf("archived Skill must not be re-enabled: %v", e)
	}
	refAgent.Base, refAgent.Key, refAgent.Skills = 0, uuid.NewString(), []SkillBinding{{ID: archivedID, Revision: 1}}
	if _, e := Save(tx, objects, catalog["agents"], other, 0, refAgent); e == nil {
		t.Fatal("new run definitions must not bind an archived Skill")
	}

}

type memoryObjects struct{}

func (*memoryObjects) Read(context.Context, string, string) ([]byte, error) {
	return nil, errors.New("not used")
}

func (*memoryObjects) Put(_ context.Context, b []byte) (string, string, string, []byte, error) {
	sum := sha256.Sum256(b)
	return "test", uuid.NewString(), "text/plain", sum[:], nil
}
func (*memoryObjects) Download(context.Context, string, string) (string, error) {
	return "", errors.New("not used")
}
func TestValidateLocalSchemas(t *testing.T) {
	for _, raw := range []string{`{"type":"object","properties":{"n":{"type":"integer"}}}`, `{"$defs":{"s":{"type":"string"}},"$ref":"#/$defs/s"}`} {
		if err := validateSchema([]byte(raw), "输入"); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{`{"type":"typo"}`, `{"$ref":"https://schema.invalid/example"}`, `[]`} {
		if err := validateSchema([]byte(raw), "输入"); err == nil {
			t.Errorf("accepted invalid or external schema %s", raw)
		}
	}
}
