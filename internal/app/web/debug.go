package web

import (
	"bytes"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/tools/skillfile"
	"gorm.io/gorm"
)

type configChoice struct {
	Source      string `json:"source"`
	DraftID     string `json:"draft_id"`
	LockVersion uint64 `json:"lock_version"`
	Revision    uint64 `json:"revision"`
	RunID       string `json:"run_id"`
}
type entryChoice struct {
	Source     string          `json:"source"`
	Value      json.RawMessage `json:"value"`
	RunID      string          `json:"run_id"`
	TraceRunID string          `json:"trace_run_id"`
	NodeUID    string          `json:"node_uid"`
	VisitNo    int             `json:"visit_no"`
	CaseID     string          `json:"case_id"`
}
type debugSubmission struct {
	Config          configChoice               `json:"config"`
	Input           entryChoice                `json:"input"`
	Scope           string                     `json:"scope"`
	NodeUID         string                     `json:"node_uid"`
	PrepareEntryFor string                     `json:"prepare_entry_for"`
	CaseIDs         []string                   `json:"case_ids"`
	RequestID       string                     `json:"request_id"`
	PlanToken       string                     `json:"plan_token"`
	Mocks           map[string]json.RawMessage `json:"mocks"`
	Override        *store.SkillBinding        `json:"skill_override"`
}

func (p *Platform) mountDebug(api *gin.RouterGroup) {
	a := api.Group("/agents/:id")
	a.POST("/debug/plan", p.debugRun)
	a.POST("/debug/tasks", p.debugRun)
	a.GET("/debug/checkpoints", p.checkpoints)
	a.GET("/runs/:run/checkpoints", p.checkpoints)
	a.GET("/runs/:run/snapshot", p.runSnapshot)
	a.POST("/runs/:run/stop", p.stopTask)
	a.POST("/runs/:run/actions/:action/decision", p.decide)
	s := api.Group("/skills/:id")
	s.POST("/debug/tasks", p.trySkill)
	s.GET("/runs/:run/result", p.trialResult)
	s.GET("/runs/:run/progress", p.taskProgress)
	s.POST("/runs/:run/stop", p.stopTask)
	s.POST("/runs/:run/supplement", p.supplementTask)
	s.GET("/runs/:run", p.trialTrace)
}
func (p *Platform) resolveConfig(db *gorm.DB, actor store.Member, id uint64, sel configChoice) (store.Detail, *runPlan, error) {
	k, _ := store.Kind("agents")
	var item store.Detail
	var prev *runPlan
	var err error
	switch sel.Source {
	case "draft":
		draft, e := store.ReadDraft(db, k, actor, id)
		if e != nil {
			return item, nil, e
		}
		if draft.DraftID != sel.DraftID || draft.LockVersion != sel.LockVersion {
			return item, nil, store.Conflict
		}
		item = draft.Detail
		item.Revision = 0
	case "revision":
		if sel.Revision == 0 {
			return item, nil, store.Invalid("请选择正式版本")
		}
		item, err = store.Get(db, k, actor, id, sel.Revision)
	case "snapshot":
		item.Resource, err = checkParent(db, actor, id, 0)
		if err == nil {
			prev, err = p.thaw(db, actor, id, 0, sel.RunID)
		}
		if err == nil {
			item.Definition = prev.Config.Definition
			item.Revision = prev.Config.Revision
		}
	default:
		return item, nil, store.Invalid("请指定配置来源")
	}
	if err != nil {
		return item, nil, err
	}
	if !item.Enabled || item.Deleted {
		return item, nil, store.Invalid("智能体已停用或删除")
	}
	return item, prev, nil
}

func attachFileReader(db *gorm.DB, n *store.FlowStep) error {
	var id uint64
	if err := db.Table("tblLubanTool").Where("kind='system' AND tool_key=? AND enabled=1", skillfile.Name).Select("id").Scan(&id).Error; err != nil {
		return err
	}
	if id == 0 {
		return store.Invalid("附件读取工具未启用")
	}
	for _, t := range n.Tools {
		if id == t {
			return nil
		}
	}
	n.Tools = append(n.Tools, id)
	return nil
}
func overrideSkill(db *gorm.DB, a store.Member, item *store.Detail, s debugSubmission) error {
	if s.Override == nil {
		return nil
	}
	if s.Config.Source == "snapshot" || s.Override.ID == 0 || s.Override.DraftID == "" {
		return store.Invalid("请选择可试用的 Skill 草稿")
	}
	k, _ := store.Kind("skills")
	draft, err := store.ReadDraft(db, k, a, s.Override.ID)
	if err != nil {
		return err
	}
	if draft.DraftID != s.Override.DraftID {
		return store.Conflict
	}
	found := false
	for i := range item.Definition.Flow {
		n := &item.Definition.Flow[i]
		bound := false
		for j, b := range n.Skills {
			if b.ID == s.Override.ID {
				n.Skills[j] = *s.Override
				bound = true
			}
		}
		if (bound || n.NodeUID == s.NodeUID) && n.Type == "model" && len(draft.Attachments) > 0 {
			if err := attachFileReader(db, n); err != nil {
				return err
			}
		}
		if n.Type == "model" && n.NodeUID == s.NodeUID {
			if !bound {
				n.Skills = append(n.Skills, *s.Override)
			}
			found = true
		}
	}
	if !found {
		return store.Invalid("请选择联调的模型节点")
	}
	return nil
}
func (p *Platform) debugRun(c *gin.Context) {
	id, ok := number(c, "id")
	if !ok {
		return
	}
	var s debugSubmission
	if !body(c, &s) {
		return
	}
	submit := strings.HasSuffix(c.FullPath(), "/tasks")
	token := s.PlanToken
	s.PlanToken = ""
	if submit {
		if _, e := uuid.Parse(s.RequestID); e != nil || len(s.RequestID) != 36 {
			fail(c, store.Invalid("缺少有效的请求 UUID"))
			return
		}
	}
	if len(s.CaseIDs) > 32 {
		fail(c, store.Invalid("每批最多 32 份用例"))
		return
	}
	a, db := member(c), p.db(c)
	hash, err := p.signature([]any{a.ID, id, s})
	if err != nil {
		fail(c, err)
		return
	}
	// A retry after the draft has already been edited must return the original IDs.
	if submit {
		if _, err := checkParent(db, a, id, 0); err != nil {
			fail(c, err)
			return
		}
		if p.repeatDebug(c, id, s, hash) {
			return
		}
	}
	var response gin.H
	err = db.Transaction(func(tx *gorm.DB) error {
		item, prev, err := p.resolveConfig(tx, a, id, s.Config)
		if err != nil {
			return err
		}
		if err = overrideSkill(tx, a, &item, s); err != nil {
			return err
		}
		plan, w, err := newPlan(tx, a, item, s, "debug", prev)
		if err != nil {
			return err
		}
		steps, warnings := []string{}, []string{}
		for _, n := range w.Definition.Flow {
			steps = append(steps, n.Name)
			if len(n.Tools)+len(n.MCPConnections) > 0 || n.Type == "function" {
				warnings = append(warnings, n.Name+" 将检查外部写入权限")
			}
		}
		var queue []queuedRun
		var fingerprint []any
		entries := []entryChoice{s.Input}
		if len(s.CaseIDs) > 0 {
			entries = nil
			for _, key := range s.CaseIDs {
				entries = append(entries, entryChoice{Source: "case", CaseID: key})
			}
		}
		for i, en := range entries {
			copyPlan := *plan
			row := &copyPlan.Row
			var mat taskMaterial
			mat, err = p.debugMaterial(c, tx, item, en, &copyPlan, &warnings)
			if err != nil {
				return err
			}
			row.RequestHash = hash
			if submit {
				rid := s.RequestID
				if len(s.CaseIDs) > 0 {
					row.BatchID = &s.RequestID
					rid = batchRequestID(s.RequestID, i)
				}
				row.RequestID = &rid
			}
			q, err := p.newTask(copyPlan, mat)
			if err != nil {
				return err
			}
			queue = append(queue, q)
			fingerprint = append(fingerprint, []any{q.snapshot.InputHash, row.CaseID, row.CaseVersion})
		}
		// A new request id may be minted between preview and submit.
		planData := s
		planData.RequestID = ""
		sign := func(until int64) (string, error) {
			sig, err := p.signature([]any{"plan", until, a.ID, id, planData, plan.Row.ConfigHash, fingerprint})
			return strconv.FormatInt(until, 10) + "." + hex.EncodeToString(sig), err
		}
		if !submit {
			signed, err := sign(time.Now().Add(5 * time.Minute).Unix())
			if err != nil {
				return err
			}
			response = gin.H{"steps": steps, "warnings": warnings, "plan_token": signed, "config_hash": hex.EncodeToString(plan.Row.ConfigHash)}
			return nil
		}
		sec, _, _ := strings.Cut(token, ".")
		expires, e := strconv.ParseInt(sec, 10, 64)
		signed, err := sign(expires)
		if err != nil {
			return err
		}
		if e != nil || expires <= time.Now().Unix() || !hmac.Equal([]byte(token), []byte(signed)) {
			return store.Problem{Status: 409, Message: "配置、依赖或输入已发生变化，请重新预检"}
		}
		ids := []string{}
		for _, q := range queue {
			if err := q.save(tx); err != nil {
				return err
			}
			ids = append(ids, q.task.RunID)
		}
		response = gin.H{"run_id": ids[0], "run_ids": ids, "batch_id": queue[0].snapshot.BatchID, "status": queue[0].task.Status}
		return nil
	})
	if err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) && p.repeatDebug(c, id, s, hash) {
			return
		}
		fail(c, err)
		return
	}
	if submit {
		c.JSON(202, response)
	} else {
		c.JSON(200, response)
	}
}
func batchRequestID(req string, index int) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("%s/%d", req, index))).String()
}
func (p *Platform) repeatDebug(c *gin.Context, id uint64, s debugSubmission, hash []byte) bool {
	keys := []string{s.RequestID}
	if len(s.CaseIDs) > 0 {
		keys = nil
		for i := range s.CaseIDs {
			keys = append(keys, batchRequestID(s.RequestID, i))
		}
	}
	var rows []snapshotRow
	err := p.db(c).Table(snapshotTable).Select("run_id,agent_id,request_id,request_hash,batch_id").Where("member_id=? AND request_id IN ?", member(c).ID, keys).Find(&rows).Error
	if err != nil {
		fail(c, err)
		return true
	}
	if len(rows) == 0 {
		return false
	}
	ids := make([]string, len(keys))
	for _, r := range rows {
		if r.AgentID != id || !bytes.Equal(hash, r.RequestHash) || len(rows) != len(keys) {
			fail(c, store.Conflict)
			return true
		}
		for i, k := range keys {
			if *r.RequestID == k {
				ids[i] = r.RunID
			}
		}
	}
	var status string
	if e := p.db(c).Table(taskTable).Where("run_id=?", ids[0]).Select("status").Scan(&status).Error; e != nil {
		fail(c, e)
		return true
	}
	c.JSON(202, gin.H{"run_id": ids[0], "run_ids": ids, "batch_id": rows[0].BatchID, "status": status})
	return true
}

type queuedRun struct {
	task     taskRun
	snapshot snapshotRow
}

func (q queuedRun) save(tx *gorm.DB) error {
	if err := tx.Table(snapshotTable).Create(&q.snapshot).Error; err != nil {
		return err
	}
	return tx.Table(taskTable).Create(&q.task).Error
}
func nodeScope(scope string) bool { return scope == "single" || scope == "suffix" }
func (p *Platform) newTask(plan runPlan, material taskMaterial) (queuedRun, error) {
	r, d := &plan.Row, plan.Config.Definition
	var missing []store.MissingField
	var err error
	if !nodeScope(r.Scope) {
		missing, err = taskRequirements(d, material.Input)
		if err != nil {
			return queuedRun{}, err
		}
	}
	if len(material.Input) == 0 || len(material.Input) > 1<<20 {
		return queuedRun{}, store.Invalid("缺少输入或输入超过上限")
	}
	r.RunID = "run_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if r.Channel == "skill" {
		r.AgentID = 0
	}
	if err = plan.freeze(p, material, false); err != nil {
		return queuedRun{}, err
	}
	sealed, err := p.sealTaskInput(r.RunID, material, nodeScope(r.Scope))
	if err != nil {
		return queuedRun{}, err
	}
	t := taskRun{RunID: r.RunID, AgentID: r.AgentID, MemberID: r.MemberID, RevisionNo: plan.Config.Revision, Channel: r.Channel, HasSnapshot: true, Status: "queued", TurnNo: 1, InputCipher: sealed, InputPreview: taskPreview(material.Input), ProgressJSON: encode(initialTaskProgress(d, 1))}
	if len(missing) > 0 {
		t.Status = "waiting"
		t.RequestJSON = encode(materialRequest{Fields: missing})
	}
	return queuedRun{t, *r}, nil
}

func (p *Platform) trySkill(c *gin.Context) {
	id, ok := number(c, "id")
	if !ok {
		return
	}
	var b struct {
		DraftID     string `json:"draft_id"`
		LockVersion uint64 `json:"lock_version"`
		Model       string `json:"modelName"`
		BaseURL     string `json:"baseUrl"`
		Key         string `json:"modelKey"`
		Input       string `json:"input"`
	}
	if !body(c, &b) {
		return
	}
	db, a := p.db(c), member(c)
	k, _ := store.Kind("skills")
	draft, err := store.ReadDraft(db, k, a, id)
	if err != nil {
		fail(c, err)
		return
	}
	if b.DraftID != draft.DraftID || b.LockVersion != draft.LockVersion {
		fail(c, store.Conflict)
		return
	}
	d := store.Definition{Mode: "loop", Key: "skill_trial", Name: draft.Definition.Name, BaseURL: b.BaseURL, InputSchema: json.RawMessage(`{"type":"string"}`),
		Flow: []store.FlowStep{{NodeUID: uuid.NewString(), Name: "试用 Skill", Type: "model", Model: b.Model, Prompt: "使用提供的 Skill 处理本次请求。", Skills: []store.SkillBinding{{ID: id, DraftID: b.DraftID}}}}}
	if len(draft.Attachments) > 0 {
		if err = attachFileReader(db, &d.Flow[0]); err != nil {
			fail(c, err)
			return
		}
	}
	if err = p.prepareGateway(&d, b.Key); err != nil {
		fail(c, err)
		return
	}
	d.HasModelKey = d.ModelKeyCipher != ""
	item := store.Detail{Definition: d, Resource: store.Resource{ResourceKey: d.Key, Name: d.Name, Enabled: true}}
	plan, _, err := newPlan(db, a, item, debugSubmission{Config: configChoice{Source: "draft", DraftID: b.DraftID, LockVersion: b.LockVersion}}, "skill", nil)
	if err != nil {
		fail(c, err)
		return
	}
	plan.Row.SkillID = id
	q, err := p.newTask(*plan, taskMaterial{Input: encode(b.Input)})
	if err == nil {
		err = db.Transaction(q.save)
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(202, gin.H{"run_id": q.task.RunID, "run_ids": []string{q.task.RunID}, "status": q.task.Status})
}
