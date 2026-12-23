package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/app/run"
	"gorm.io/gorm"
)

const snapshotTable = "tblLubanRunSnapshot"
const checkpointTable = "tblLubanNodeCheckpoint"
const materialTTL = 14 * 24 * time.Hour

var expiredMaterial = store.Problem{Status: http.StatusGone, Message: "调试材料已过期，请重新提供输入或重建上游"}

type snapshotRow struct {
	RunID, Channel, ConfigSource, DraftID, Scope, NodeUID                   string
	AgentID, SkillID, MemberID, RevisionID, DraftVersion                    uint64
	SourceRunID, SourceTraceID, SourceNodeUID, CaseID                       string
	CaseVersion                                                             uint64
	BatchID, RequestID                                                      *string
	ConfigHash, InputHash, RequestHash, Manifest, ConfigCipher, InputCipher []byte
	ExpiresAt                                                               time.Time
}

// The encrypted envelope is never sent as a response. Definition suppresses
// credential and storage fields on the public wire, so preserve them separately.
type frozenConfig struct {
	Definition      store.Definition
	Credential      string
	Revision        uint64
	Skills          []store.TrialSkill
	Files           map[uint64][]store.FrozenFile
	Dependencies    map[string]string
	PrepareEntryFor string
	Mocks           map[string]json.RawMessage
	Expected        string
}
type runPlan struct {
	Row    snapshotRow
	Config frozenConfig
}

func encode(v any) []byte { b, _ := json.Marshal(v); return b }
func digest(v any) []byte { s := sha256.Sum256(encode(v)); return s[:] }
func (p *Platform) signature(v any) ([]byte, error) {
	key := p.ModelMasterKey
	if len(key) == 0 {
		var err error
		key, err = p.readModelKeyFile(true)
		if err != nil {
			return nil, err
		}
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("luban-workbench-v1\x00"))
	mac.Write(encode(v))
	return mac.Sum(nil), nil
}
func (r snapshotRow) aad() string {
	return fmt.Sprintf("snapshot:%d:%d:%d:%s:%s:%s:%s:%x", r.MemberID, r.AgentID, r.SkillID, r.RunID, r.Channel, r.Scope, r.NodeUID, r.ConfigHash)
}
func (plan *runPlan) freeze(p *Platform, m taskMaterial, sync bool) error {
	r := &plan.Row
	r.ExpiresAt = time.Now().UTC().Add(materialTTL)
	policy := "execute"
	if r.Channel != "execute" {
		policy = "simulate_or_ask"
		if r.BatchID != nil || r.Channel == "skill" {
			policy = "simulate_only"
		}
	}
	r.Manifest = encode(gin.H{"format": 1, "write_policy": policy, "prepare_entry_for": plan.Config.PrepareEntryFor})
	r.SourceRunID = m.ReplayRunID
	var err error
	r.InputHash, err = p.signature(m)
	if err != nil {
		return err
	}
	if r.RequestHash == nil {
		r.RequestHash = digest([]any{r.ConfigHash, r.InputHash})
	}
	payload, err := json.Marshal(plan.Config)
	if err != nil || len(payload) > 4<<20 {
		return store.Invalid("运行配置超过 4 MiB 或内容无效")
	}
	r.ConfigCipher, err = p.sealMaterial(r.aad(), payload, true)
	if err == nil && sync {
		r.InputCipher, err = p.sealMaterial("input:"+r.aad(), encode(m), false)
	}
	return err
}
func (p *Platform) thaw(db *gorm.DB, actor store.Member, agent, skill uint64, id string) (*runPlan, error) {
	plan := new(runPlan)
	err := db.Table(snapshotTable).Where("run_id=? AND member_id=? AND agent_id=? AND skill_id=?", id, actor.ID, agent, skill).Take(&plan.Row).Error
	if err != nil {
		return nil, err
	}
	r := plan.Row
	if time.Now().After(r.ExpiresAt) {
		var active int64
		if err = db.Table(taskTable).Where("run_id=? AND status IN ('queued','running','waiting')", id).Count(&active).Error; err != nil {
			return nil, err
		}
		if active == 0 {
			return nil, expiredMaterial
		}
	}
	if len(r.ConfigCipher) == 0 {
		return nil, expiredMaterial
	}
	if err = p.openMaterial(r.aad(), r.ConfigCipher, &plan.Config); err != nil {
		return nil, store.Invalid("运行快照不可读，请核对实例密钥")
	}
	cfg := &plan.Config
	cfg.Definition.ModelKeyCipher = cfg.Credential
	for i, doc := range cfg.Skills {
		cfg.Skills[i].Files = store.ThawFiles(cfg.Files[doc.SkillID])
	}
	return plan, nil
}
func checkParent(db *gorm.DB, a store.Member, id, skill uint64) (store.Resource, error) {
	if skill != 0 {
		var res store.Resource
		q := db.Table("tblLubanSkill").Select("id,skill_key AS resource_key,owner_id,enabled,is_deleted AS deleted").Where("id=? AND is_deleted=0", skill)
		if !a.Admin() {
			q = q.Where("owner_id=?", a.ID)
		}
		err := q.Take(&res).Error
		return res, err
	}
	r, err := store.GetAgentResource(db, a, id)
	if err == nil && r.Deleted {
		return r, store.Missing
	}
	return r, err
}
func (p *Platform) loadTaskConfig(db *gorm.DB, a store.Member, t taskRun) (store.Detail, *runPlan, error) {
	k, _ := store.Kind("agents")
	if !t.HasSnapshot {
		if t.RevisionNo == 0 || t.Channel != "execute" {
			return store.Detail{}, nil, store.Missing
		}
		d, err := store.Get(db, k, a, t.AgentID, t.RevisionNo)
		return d, nil, err
	}
	res, err := checkParent(db, a, t.AgentID, t.SkillID)
	if err != nil {
		return store.Detail{}, nil, err
	}
	plan, err := p.thaw(db, a, t.AgentID, t.SkillID, t.RunID)
	if err != nil {
		return store.Detail{}, nil, err
	}
	if plan.Row.Channel != t.Channel {
		return store.Detail{}, nil, store.Missing
	}
	if t.SkillID != 0 {
		res.ID = 0
		res.ResourceKey = "skill_trial"
	}
	res.Name = plan.Config.Definition.Name
	return store.Detail{Resource: res, Definition: plan.Config.Definition, Revision: t.RevisionNo}, plan, nil
}

// Hash only the selected dependencies. An unrelated unfinished node must not
// require network discovery or prevent a single step from running.
func dependencies(db *gorm.DB, a store.Member, d store.Definition) (map[string]string, error) {
	refs := map[string]string{}
	add := func(name string, v any) { refs[name] = hex.EncodeToString(digest(v)) }
	models, err := store.ListModels(db)
	if err != nil {
		return nil, err
	}
	for _, s := range d.Steps() {
		if s.Type == "model" {
			found := false
			for _, m := range models {
				if m.Name == s.Model {
					add("model:"+m.Name, m)
					found = true
					break
				}
			}
			if !found {
				return nil, store.Invalid("模型未登记：" + s.Model)
			}
		} else {
			v, e := store.GetWorkflowFunction(db, a, s.FunctionID)
			if e != nil || !v.Enabled || v.FunctionKey != s.Func {
				return nil, store.Invalid("函数不可用：" + s.Func)
			}
			add("function:"+s.Func, []any{v.ID, v.ImplRef, v.Signature})
		}
	}
	k, _ := store.Kind("tools")
	for _, id := range d.Tools {
		v, e := store.Get(db, k, a, id, 0)
		if e != nil || !v.Enabled {
			return nil, store.Invalid("工具已停用或无权使用")
		}
		add(fmt.Sprintf("tool:%d", id), v.Definition)
	}
	for _, id := range d.MCPConnections {
		v, e := store.GetMCPConnection(db, a, id)
		if e != nil || !v.Enabled {
			return nil, store.Invalid("MCP 连接已停用或无权使用")
		}
		add(fmt.Sprintf("mcp:%d", id), []any{v.Endpoint, v.ConnectionKey, v.RequestConfig})
	}
	for _, b := range d.Skills {
		if _, e := checkParent(db, a, 0, b.ID); e != nil {
			return nil, e
		}
		var count int64
		if e := db.Table("tblLubanSkill").Where("id=? AND enabled=1 AND is_deleted=0", b.ID).Count(&count).Error; e != nil || count != 1 {
			return nil, store.Invalid("技能已停用或删除")
		}
	}
	return refs, nil
}
func (plan *runPlan) window(db *gorm.DB, a store.Member, d store.Definition) (*run.Window, error) {
	w, err := run.PlanWindow(d, plan.Row.Scope, plan.Row.NodeUID, plan.Config.PrepareEntryFor)
	if err != nil {
		return nil, err
	}
	deps, err := dependencies(db, a, w.Definition)
	if err != nil {
		return nil, err
	}
	for name, h := range deps {
		if plan.Config.Dependencies[name] != h {
			return nil, store.Problem{Status: 409, Message: "依赖已发生变化，请重新预检"}
		}
	}
	return w, nil
}
func newPlan(db *gorm.DB, actor store.Member, item store.Detail, s debugSubmission, channel string, prev *runPlan) (*runPlan, *run.Window, error) {
	d := item.Definition
	if s.Scope == "" {
		s.Scope = "full"
	}
	w, err := run.PlanWindow(d, s.Scope, s.NodeUID, s.PrepareEntryFor)
	if err != nil {
		return nil, nil, err
	}
	cfg := frozenConfig{Definition: d, Credential: d.ModelKeyCipher, Revision: item.Revision, PrepareEntryFor: s.PrepareEntryFor, Files: map[uint64][]store.FrozenFile{}, Mocks: s.Mocks}
	if w.Definition.NeedsModel() && cfg.Credential == "" {
		return nil, nil, store.Invalid("请先配置模型连接")
	}
	cfg.Dependencies, err = dependencies(db, actor, w.Definition)
	if err != nil {
		return nil, nil, err
	}
	if prev == nil {
		if len(w.Definition.Skills) > 0 {
			cfg.Skills, err = store.ResolveSkills(db, actor, w.Definition)
			if err != nil {
				return nil, nil, err
			}
		}
	} else {
		if _, e := prev.window(db, actor, d); e != nil {
			return nil, nil, e
		}
		for key, v := range cfg.Dependencies {
			if prev.Config.Dependencies[key] != v {
				return nil, nil, store.Invalid("快照缺少此范围的固定依赖，请从草稿调试")
			}
		}
		cfg.Skills = w.Skills(prev.Config.Skills)
		if len(cfg.Skills) != len(w.Definition.Skills) {
			return nil, nil, store.Invalid("该快照未包含此节点的 Skill")
		}
	}
	for _, doc := range cfg.Skills {
		cfg.Files[doc.SkillID] = store.FreezeFiles(doc.Files)
	}
	def := d
	def.Base = 0
	r := snapshotRow{AgentID: item.ID, MemberID: actor.ID, Channel: channel, ConfigSource: s.Config.Source, DraftID: s.Config.DraftID, DraftVersion: s.Config.LockVersion, Scope: s.Scope, NodeUID: s.NodeUID,
		ConfigHash: digest([]any{def, cfg.Skills, cfg.Files, cfg.Dependencies, "hosted-v1"})}
	if d.Base > 0 && item.ID != 0 {
		if e := db.Table("tblLubanAgentRevision").Select("id").Where("agent_id=? AND revision_no=?", item.ID, d.Base).Scan(&r.RevisionID).Error; e != nil {
			return nil, nil, e
		}
	}
	return &runPlan{r, cfg}, w, nil
}
func (p *Platform) runSnapshot(c *gin.Context) {
	id, ok := number(c, "id")
	if !ok {
		return
	}
	db, a := p.db(c), member(c)
	if _, err := checkParent(db, a, id, 0); err != nil {
		fail(c, err)
		return
	}
	plan, err := p.thaw(db, a, id, 0, c.Param("run"))
	if err != nil {
		fail(c, err)
		return
	}
	r, cfg := plan.Row, plan.Config
	docs := []gin.H{}
	for _, v := range cfg.Skills {
		if _, err := checkParent(db, a, 0, v.SkillID); err != nil {
			fail(c, err)
			return
		}
		docs = append(docs, gin.H{"id": v.SkillID, "key": v.Key, "name": v.Name, "instructions": v.Instructions, "description": v.Description, "revision": v.Revision, "draft_id": v.DraftID, "lock_version": v.DraftVersion, "files": v.Files})
	}
	c.JSON(200, gin.H{"definition": cfg.Definition, "scope": r.Scope, "node_uid": r.NodeUID, "config_hash": hex.EncodeToString(r.ConfigHash), "draft_id": r.DraftID, "lock_version": r.DraftVersion, "revision": cfg.Revision, "skills": docs, "source_run_id": r.SourceRunID, "source_trace_id": r.SourceTraceID, "source_node_uid": r.SourceNodeUID, "case_id": r.CaseID, "case_version": r.CaseVersion, "batch_id": r.BatchID})
}

func (p *Platform) purgeMaterials(db *gorm.DB) error {
	// Skip active and waiting tasks. Expiry is also moved forward at completion.
	stable := "NOT EXISTS (SELECT 1 FROM tblLubanTaskRun t WHERE t.run_id=" + snapshotTable + ".run_id AND t.status IN ('running','queued','waiting'))"
	var ids []string
	if err := db.Table(snapshotTable).Where("expires_at<UTC_TIMESTAMP(6) AND config_cipher IS NOT NULL AND "+stable).Order("expires_at").Limit(100).Pluck("run_id", &ids).Error; err != nil || len(ids) == 0 {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// Async debug inputs may contain a second encrypted copy of a node entry.
		// Historical execution inputs and results keep their existing retention.
		if err := tx.Table(taskTable).Where("run_id IN ? AND channel IN ('debug','skill') AND has_snapshot=1", ids).Updates(map[string]any{"input_cipher": nil, "input_preview": ""}).Error; err != nil {
			return err
		}
		if err := tx.Table(checkpointTable).Where("run_id IN ?", ids).Updates(map[string]any{"payload_cipher": nil, "output_cipher": nil, "replay_state": "expired"}).Error; err != nil {
			return err
		}
		return tx.Table(snapshotTable).Where("run_id IN ?", ids).Updates(map[string]any{"config_cipher": nil, "input_cipher": nil}).Error
	})
}
